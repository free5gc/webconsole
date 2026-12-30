package WebUI

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/mocks"
	"github.com/free5gc/webconsole/backend/webui_context"
)

// TestDbOperationNotifiesCHF: the handler notifies CHF of every session the DB
// layer recharged, also when the write failed in part (MongoDB), and hands it
// the charging templates as they are stored.
func TestDbOperationNotifiesCHF(t *testing.T) {
	const ueId, plmn = "imsi-208930000000001", "20893"
	mockDb := mocks.NewMockWebconsoleDbOperation(gomock.NewController(t))
	self := webui_context.GetSelf()
	oldDb, oldSend := self.DB, sendChfRecharge
	self.DB = mockDb
	t.Cleanup(func() { self.DB, sendChfRecharge = oldDb, oldSend })
	notified := make(chan db.RechargeEvent, 2)
	sendChfRecharge = func(ue string, rg int32) { notified <- db.RechargeEvent{UeId: ue, RatingGroup: rg} }

	failure := errors.New("one collection failed")
	events := []db.RechargeEvent{{UeId: ueId, RatingGroup: 7}, {UeId: ueId, RatingGroup: 8}}
	mockDb.EXPECT().ReplaceSubscriber(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
			require.Len(t, sub.ChargingData, 2)
			online, offline := sub.ChargingData[0], sub.ChargingData[1]
			require.Equal(t, "1000", online.Quota)
			require.Equal(t, 0, online.Doc["qosRef"], "qosRef 0 is stored")
			require.Equal(t, "0", offline.Quota, "offline charging has no quota")
			require.Equal(t, "0", offline.Doc["quota"])
			return events, failure
		})
	subsData := testSubsData()
	subsData.ChargingDatas = []ChargingData{
		{Snssai: "01010203", ChargingMethod: ChargingOnline, Quota: "1000"},
		{Snssai: "01112233", ChargingMethod: ChargingOffline, Quota: "500"},
	}
	require.ErrorIs(t, dbOperation(t.Context(), ueId, plmn, "put", subsData, nil, nil, false), failure)
	require.ElementsMatch(t, events, []db.RechargeEvent{<-notified, <-notified})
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
