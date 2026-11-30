package WebUI

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"

	"github.com/free5gc/util/mongoapi"
)

func TestRechargeActiveSessionsUpdatesBalanceAndNotifiesCHF(t *testing.T) {
	const (
		database = "recharge_test"
		ueId     = "imsi-208930000000001"
		plmn     = "20893"
	)
	oldClient, oldDB, oldSend := mongoapi.Client, chargingDatabase, sendChfRecharge
	mongoapi.Client = nil
	require.NoError(t, mongoapi.SetMongoDB(database, "mongodb://localhost:27017"))
	client := mongoapi.Client
	t.Cleanup(func() {
		mongoapi.Client, chargingDatabase, sendChfRecharge = oldClient, oldDB, oldSend
		require.NoError(t, client.Disconnect(context.Background()))
	})

	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("online quota change", func(mt *mtest.T) {
		mongoapi.Client = mt.Client
		chargingDatabase = func() *mongo.Database { return mt.Client.Database(database) }
		var mu sync.Mutex
		var wg sync.WaitGroup
		var notified []int32
		wg.Add(1)
		sendChfRecharge = func(ue string, rg int32) {
			defer wg.Done()
			require.Equal(mt, ueId, ue)
			mu.Lock()
			notified = append(notified, rg)
			mu.Unlock()
		}

		id := primitive.NewObjectID()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, database+"."+chargingDataColl, mtest.FirstBatch, bson.D{
				{Key: "_id", Value: id},
				{Key: "ueId", Value: ueId},
				{Key: "ratingGroup", Value: int32(7)},
				{Key: "quota", Value: "40"},
			}),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1}),
		)
		before := map[string]chargingTemplateSnapshot{
			chargingTemplateKey("01010203", "", 0, ""): {method: ChargingOnline, quota: "100"},
			chargingTemplateKey("01112233", "", 0, ""): {method: ChargingOnline, quota: "500"},
		}
		// A flow keeps its identity when qosRef is renumbered.
		require.Equal(mt, chargingTemplateKey("01010203", "internet", 1, "1.1.1.1/32"),
			chargingTemplateKey("01010203", "internet", 3, "1.1.1.1/32"))
		rechargeActiveSessions(ueId, plmn, before, []ChargingData{
			{Snssai: "01010203", ChargingMethod: ChargingOnline, Quota: "1000"},
			// Unchanged quota and offline templates must not touch sessions.
			{Snssai: "01112233", ChargingMethod: ChargingOnline, Quota: "500"},
			{Snssai: "01010203", Dnn: "internet", Filter: "1.1.1.1/32", ChargingMethod: ChargingOffline, Quota: "0"},
		})
		wg.Wait()
		require.Equal(mt, []int32{7}, notified)

		var update bson.Raw
		for _, event := range mt.GetAllStartedEvents() {
			if event.CommandName == "update" {
				update = event.Command
			}
		}
		require.NotNil(mt, update, "session balance was not updated")
		entries, err := update.Lookup("updates").Array().Values()
		require.NoError(mt, err)
		entry := entries[0].Document()
		require.Equal(mt, "40", entry.Lookup("q", "quota").StringValue(), "update must compare-and-swap")
		require.Equal(mt, id, entry.Lookup("q", "_id").ObjectID())
		require.Equal(mt, "1000", entry.Lookup("u", "$set", "quota").StringValue())
		require.Equal(mt, 2, len(mt.GetAllStartedEvents()), "only one template changed")
	})
}

func TestPutRechargeCallsCHF(t *testing.T) {
	var gotMethod, gotPath, gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotQuery = r.Method, r.URL.Path, r.URL.RawQuery
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	noToken := func(*http.Request, context.Context) error { return nil }
	require.NoError(t, putRecharge(context.Background(), server.URL, "imsi-208930000000001", 7, noToken))
	require.Equal(t, http.MethodPut, gotMethod)
	require.Equal(t, "/nchf-convergedcharging/v3/recharging/imsi-208930000000001", gotPath)
	require.Equal(t, "ratingGroup=7", gotQuery)

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer failing.Close()
	require.Error(t, putRecharge(context.Background(), failing.URL, "imsi-208930000000001", 7, noToken))
}

func TestPutRechargeAcceptsSelfSignedSBI(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	noToken := func(*http.Request, context.Context) error { return nil }
	require.NoError(t, putRecharge(context.Background(), server.URL, "imsi-208930000000001", 7, noToken))
}

func TestRechargeMatchesFlowSessionsWithoutQosRef(t *testing.T) {
	const database = "recharge_flow_test"
	oldClient, oldDB, oldSend := mongoapi.Client, chargingDatabase, sendChfRecharge
	mongoapi.Client = nil
	require.NoError(t, mongoapi.SetMongoDB(database, "mongodb://localhost:27017"))
	client := mongoapi.Client
	t.Cleanup(func() {
		mongoapi.Client, chargingDatabase, sendChfRecharge = oldClient, oldDB, oldSend
		require.NoError(t, client.Disconnect(context.Background()))
	})
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("renumbered flow", func(mt *mtest.T) {
		chargingDatabase = func() *mongo.Database { return mt.Client.Database(database) }
		sendChfRecharge = func(string, int32) {}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, database+"."+chargingDataColl, mtest.FirstBatch))
		// The flow was qosRef 1 before an earlier flow was inserted; now it is 2.
		before := map[string]chargingTemplateSnapshot{
			chargingTemplateKey("01010203", "internet", 1, "1.1.1.1/32"): {method: ChargingOnline, quota: "100"},
		}
		rechargeActiveSessions("imsi-208930000000001", "20893", before, []ChargingData{{
			Snssai: "01010203", Dnn: "internet", Filter: "1.1.1.1/32", QosRef: 2,
			ChargingMethod: ChargingOnline, Quota: "900",
		}})
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 1, "the changed flow must be looked up")
		filter := events[0].Command.Lookup("filter").Document()
		_, err := filter.LookupErr("qosRef")
		require.Error(mt, err, "flow sessions must not be matched by qosRef")
		require.Equal(mt, "1.1.1.1/32", filter.Lookup("filter").StringValue())
	})
}
