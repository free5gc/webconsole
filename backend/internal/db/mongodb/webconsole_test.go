package mongodb_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/dbtest"
	"github.com/free5gc/webconsole/backend/internal/db/mongodb"
)

// testDbName is the only database these tests write to and drop.
const testDbName = "cndi_contract_test"

const (
	collAuthSubs     = "subscriptionData.authenticationData.authenticationSubscription"
	collChargingData = "policyData.ues.chargingData"
	collTenantData   = "tenantData"

	testPlmn = "20893"
	snssai   = "01010203"
)

var (
	connectOnce sync.Once
	connectErr  error
	store       db.WebconsoleDbOperation
	cleaner     *mongo.Client
)

func TestMain(m *testing.M) {
	code := m.Run()
	if err := closeAll(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

// closeAll closes the store (exercising Close) and the cleanup client.
func closeAll() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if cleaner != nil {
		if err := cleaner.Disconnect(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "disconnect cleanup client: %v\n", err)
		}
	}
	if store != nil {
		if err := store.Close(ctx); err != nil {
			return fmt.Errorf("Close: %w", err)
		}
	}
	return nil
}

// connect returns the store under test and a direct handle on the test
// database. It skips the test when MONGODB_URL is not set.
func connect(t *testing.T) (db.WebconsoleDbOperation, *mongo.Database) {
	t.Helper()
	url := os.Getenv("MONGODB_URL")
	if url == "" {
		t.Skip("MONGODB_URL is not set; skipping MongoDB tests")
	}
	connectOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cleaner, connectErr = mongo.Connect(ctx, options.Client().ApplyURI(url))
		if connectErr != nil {
			return
		}
		if connectErr = cleaner.Ping(ctx, nil); connectErr != nil {
			return
		}
		store, connectErr = mongodb.NewWebconsole(ctx, &mongodb.Config{Name: testDbName, Url: url})
		if connectErr != nil {
			return
		}
		connectErr = checkTargetDb(ctx, store, cleaner.Database(testDbName))
	})
	require.NoError(t, connectErr, "connect MongoDB %s", url)
	return store, cleaner.Database(testDbName)
}

// checkTargetDb makes sure the store writes to testDbName: mongoapi keeps a
// process-wide client, and a client set up earlier with another database
// name would be reused silently.
func checkTargetDb(ctx context.Context, s db.WebconsoleDbOperation, testDb *mongo.Database) error {
	const probe = "__cndi_contract_probe__"
	if err := testDb.Drop(ctx); err != nil {
		return err
	}
	if err := s.PutTenant(ctx, probe, db.Document{"tenantId": probe, "tenantName": probe}); err != nil {
		return err
	}
	n, err := testDb.Collection(collTenantData).CountDocuments(ctx, bson.M{"tenantId": probe})
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("store does not write to database %q (mongoapi already connected elsewhere?)", testDb.Name())
	}
	return testDb.Drop(ctx)
}

// newStore returns the store with an empty test database.
func newStore(t *testing.T) (db.WebconsoleDbOperation, *mongo.Database) {
	t.Helper()
	s, testDb := connect(t)
	require.NoError(t, testDb.Drop(t.Context()), "drop %s", testDbName)
	return s, testDb
}

func TestWebconsoleContract(t *testing.T) {
	dbtest.RunSuite(t, dbtest.Harness{
		New: func(t *testing.T) db.WebconsoleDbOperation {
			s, _ := newStore(t)
			return s
		},
		// PCF on MongoDB sets ratingGroup on the record webconsole wrote.
		AssignRatingGroup: func(t *testing.T, ctx context.Context, ueId, quota string, ratingGroup int32) {
			t.Helper()
			_, testDb := connect(t)
			res, err := testDb.Collection(collChargingData).UpdateOne(ctx,
				bson.M{"ueId": ueId, "quota": quota},
				bson.M{"$set": bson.M{"ratingGroup": ratingGroup}})
			require.NoError(t, err)
			require.EqualValues(t, 1, res.MatchedCount, "charging record of %s with quota %s", ueId, quota)
		},
	})
}

// TestCloseThenReconnect: after Close, a new store in the same process must
// connect again instead of reusing the disconnected mongoapi client.
func TestCloseThenReconnect(t *testing.T) {
	s, _ := newStore(t)
	ctx := t.Context()
	require.NoError(t, s.Close(ctx))

	reopened, err := mongodb.NewWebconsole(ctx,
		&mongodb.Config{Name: testDbName, Url: os.Getenv("MONGODB_URL")})
	require.NoError(t, err)
	// Later tests and TestMain use the package-level store; it has no state of
	// its own, so it uses the reopened connection too.
	store = reopened

	require.NoError(t, reopened.PutTenant(ctx, "t1", db.Document{"tenantId": "t1", "tenantName": "alpha"}))
	got, err := reopened.GetTenant(ctx, "t1")
	require.NoError(t, err)
	assert.Equal(t, "alpha", got["tenantName"])
}

// chargingEntry is a slice-level charging record of snssai.
func chargingEntry(quota string) db.ChargingDataEntry {
	return db.ChargingDataEntry{
		Doc: db.Document{
			"snssai": snssai, "dnn": "", "filter": "", "qosRef": 1,
			"chargingMethod": "Online", "quota": quota, "unitCost": "1",
		},
		Snssai: snssai,
		QosRef: 1,
		Quota:  quota,
	}
}

func subscriberWith(ueId string, charging ...db.ChargingDataEntry) *db.SubscriberWrite {
	return &db.SubscriberWrite{
		SubscriberKey:                 db.SubscriberKey{UeId: ueId, ServingPlmnId: testPlmn},
		WebAuthenticationSubscription: db.Document{},
		AuthenticationSubscription:    db.Document{},
		AmData:                        db.Document{},
		SmfSelectionData:              db.Document{},
		AmPolicyData:                  db.Document{},
		SmPolicyData:                  db.Document{},
		ChargingData:                  charging,
	}
}

// startSession stores the copy PCF makes of the subscriber's charging template
// when a session starts: the same record with an int32 ratingGroup.
func startSession(t *testing.T, testDb *mongo.Database, ueId string, ratingGroup int32) {
	t.Helper()
	coll := testDb.Collection(collChargingData)
	var doc bson.M
	require.NoError(t, coll.FindOne(t.Context(), bson.M{"ueId": ueId, "ratingGroup": nil}).Decode(&doc))
	delete(doc, "_id")
	doc["ratingGroup"] = ratingGroup
	_, err := coll.InsertOne(t.Context(), doc)
	require.NoError(t, err)
}

func TestRechargeEvent(t *testing.T) {
	const ue = "imsi-208930000000001"
	writers := []struct {
		name  string
		write func(db.WebconsoleDbOperation, context.Context, *db.SubscriberWrite) ([]db.RechargeEvent, error)
	}{
		{"CreateSubscriber", db.WebconsoleDbOperation.CreateSubscriber},
		{"ReplaceSubscriber", db.WebconsoleDbOperation.ReplaceSubscriber},
	}
	for _, w := range writers {
		// write stores quota, checks the events and that one template remains.
		write := func(t *testing.T, s db.WebconsoleDbOperation, quota string, want []db.RechargeEvent) {
			t.Helper()
			events, err := w.write(s, t.Context(), subscriberWith(ue, chargingEntry(quota)))
			require.NoError(t, err)
			assert.Equal(t, want, events)
			sub, err := s.GetSubscriber(t.Context(), db.SubscriberKey{UeId: ue, ServingPlmnId: testPlmn})
			require.NoError(t, err)
			require.Len(t, sub.ChargingData, 1, "the template, not the session copy")
			assert.Equal(t, quota, sub.ChargingData[0]["quota"])
			assert.Nil(t, sub.ChargingData[0]["ratingGroup"])
		}
		t.Run(w.name+"/QuotaChanged", func(t *testing.T) {
			s, testDb := newStore(t)
			write(t, s, "1000", nil)
			startSession(t, testDb, ue, 42)
			write(t, s, "2000", []db.RechargeEvent{{UeId: ue, RatingGroup: 42}})

			got, err := s.GetChargingDataByRatingGroup(t.Context(), ue, 42)
			require.NoError(t, err, "session copy kept")
			assert.Equal(t, "2000", got["quota"], "session copy recharged")
			assert.Equal(t, int32(42), got["ratingGroup"], "ratingGroup kept as int32")
		})
		t.Run(w.name+"/QuotaUnchanged", func(t *testing.T) {
			s, testDb := newStore(t)
			write(t, s, "1000", nil)
			startSession(t, testDb, ue, 42)
			_, err := testDb.Collection(collChargingData).UpdateOne(t.Context(),
				bson.M{"ratingGroup": 42}, bson.M{"$set": bson.M{"quota": "400"}}) // debited by CHF
			require.NoError(t, err)
			write(t, s, "1000", nil)

			got, err := s.GetChargingDataByRatingGroup(t.Context(), ue, 42)
			require.NoError(t, err)
			assert.Equal(t, "400", got["quota"], "balance left alone")
		})
		t.Run(w.name+"/NoSession", func(t *testing.T) {
			s, _ := newStore(t)
			write(t, s, "1000", nil)
			write(t, s, "2000", nil)
		})
	}
}

// TestDeleteKeepsSessionCopies: deleting a subscriber right after deregistration
// must not remove the records SMF and CHF still need for final charging.
func TestDeleteKeepsSessionCopies(t *testing.T) {
	const ue = "imsi-208930000000001"
	key := db.SubscriberKey{UeId: ue, ServingPlmnId: testPlmn}
	for name, del := range map[string]func(db.WebconsoleDbOperation, context.Context) error{
		"DeleteSubscriber": func(s db.WebconsoleDbOperation, ctx context.Context) error {
			return s.DeleteSubscriber(ctx, key, db.TenantScope{})
		},
		"DeleteSubscribers": func(s db.WebconsoleDbOperation, ctx context.Context) error {
			return s.DeleteSubscribers(ctx, []db.SubscriberKey{key}, db.TenantScope{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, testDb := newStore(t)
			_, err := s.CreateSubscriber(t.Context(), subscriberWith(ue, chargingEntry("1000")))
			require.NoError(t, err)
			startSession(t, testDb, ue, 42)
			require.NoError(t, del(s, t.Context()))

			templates, err := s.ListChargingData(t.Context(), "Online")
			require.NoError(t, err)
			assert.Empty(t, templates, "template deleted")
			_, err = s.GetChargingDataByRatingGroup(t.Context(), ue, 42)
			assert.NoError(t, err, "session copy left to PCF")
		})
	}
}

// TestTenantScopeKeepsAuthenticationSubscription checks the collection the
// interface cannot read back.
func TestTenantScopeKeepsAuthenticationSubscription(t *testing.T) {
	const ue = "imsi-208930000000001"
	s, testDb := newStore(t)
	sub := subscriberWith(ue)
	sub.TenantId = "t1"
	_, err := s.CreateSubscriber(t.Context(), sub)
	require.NoError(t, err)
	authSubs := testDb.Collection(collAuthSubs)
	count := func() int64 {
		n, cErr := authSubs.CountDocuments(t.Context(), bson.M{"ueId": ue})
		require.NoError(t, cErr)
		return n
	}
	require.EqualValues(t, 1, count())

	key := db.SubscriberKey{UeId: ue, ServingPlmnId: testPlmn}
	require.NoError(t, s.DeleteSubscriber(t.Context(), key, db.TenantScope{TenantId: "t2"}))
	assert.EqualValues(t, 1, count(), "DeleteSubscriber scoped to t2")
	require.NoError(t, s.DeleteSubscribers(t.Context(), []db.SubscriberKey{key}, db.TenantScope{TenantId: "t2"}))
	assert.EqualValues(t, 1, count(), "DeleteSubscribers scoped to t2")
	require.NoError(t, s.DeleteSubscriber(t.Context(), key, db.TenantScope{TenantId: "t1"}))
	assert.EqualValues(t, 0, count(), "DeleteSubscriber scoped to t1")
}
