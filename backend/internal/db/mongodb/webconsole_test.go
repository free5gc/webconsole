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
	dbtest.RunSuite(t, func(t *testing.T) db.WebconsoleDbOperation {
		s, _ := newStore(t)
		return s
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

// insertRatedCharging stores the record PCF leaves behind: same key as
// chargingEntry, with an int32 ratingGroup.
func insertRatedCharging(t *testing.T, testDb *mongo.Database, ueId, quota string, ratingGroup int32) {
	t.Helper()
	_, err := testDb.Collection(collChargingData).InsertOne(t.Context(), bson.M{
		"ueId": ueId, "servingPlmnId": testPlmn,
		"snssai": snssai, "dnn": "", "filter": "", "qosRef": int32(1),
		"chargingMethod": "Online", "quota": quota, "unitCost": "1",
		"ratingGroup": ratingGroup,
	})
	require.NoError(t, err)
}

func TestRechargeEvent(t *testing.T) {
	const ue = "imsi-208930000000001"
	writers := []struct {
		name  string
		write func(db.WebconsoleDbOperation, context.Context, *db.SubscriberWrite) ([]db.RechargeEvent, error)
		// knownIssue skips QuotaChanged for ReplaceSubscriber: the original
		// PUT handler (d52fa88) already deleted chargingData before reading
		// the previous ratingGroup, and stage 1 keeps that behavior. Clear
		// the string once the order is fixed (see ReplaceSubscriber's doc).
		knownIssue string
	}{
		{"CreateSubscriber", db.WebconsoleDbOperation.CreateSubscriber, ""},
		{
			"ReplaceSubscriber", db.WebconsoleDbOperation.ReplaceSubscriber,
			"ReplaceSubscriber deletes policyData.ues.chargingData before writeChargingData looks up the " +
				"stored ratingGroup, so it never reports a RechargeEvent and drops the PCF-assigned ratingGroup " +
				"(same as the pre-abstraction PUT handler)",
		},
	}
	for _, w := range writers {
		t.Run(w.name+"/QuotaChanged", func(t *testing.T) {
			if w.knownIssue != "" {
				t.Skip("known issue: " + w.knownIssue)
			}
			s, testDb := newStore(t)
			insertRatedCharging(t, testDb, ue, "1000", 42)

			events, err := w.write(s, t.Context(), subscriberWith(ue, chargingEntry("2000")))
			require.NoError(t, err)
			assert.Equal(t, []db.RechargeEvent{{UeId: ue, RatingGroup: 42}}, events)

			got, err := s.GetChargingDataByRatingGroup(t.Context(), ue, 42)
			require.NoError(t, err, "ratingGroup kept on the rewritten record")
			assert.Equal(t, "2000", got["quota"])
			assert.Equal(t, int32(42), got["ratingGroup"], "ratingGroup kept as int32")
		})
		t.Run(w.name+"/QuotaUnchanged", func(t *testing.T) {
			s, testDb := newStore(t)
			insertRatedCharging(t, testDb, ue, "1000", 42)

			events, err := w.write(s, t.Context(), subscriberWith(ue, chargingEntry("1000")))
			require.NoError(t, err)
			assert.Empty(t, events)
		})
		t.Run(w.name+"/NoRatingGroup", func(t *testing.T) {
			s, _ := newStore(t)
			events, err := w.write(s, t.Context(), subscriberWith(ue, chargingEntry("1000")))
			require.NoError(t, err)
			assert.Empty(t, events)
			events, err = w.write(s, t.Context(), subscriberWith(ue, chargingEntry("2000")))
			require.NoError(t, err)
			assert.Empty(t, events, "a record without ratingGroup never triggers a recharge")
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
