package WebUI

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/free5gc/openapi/models"
	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/mocks"
	"github.com/free5gc/webconsole/backend/webui_context"
)

const (
	testUeId = "imsi-208930000000001"
	testPath = "/api/subscriber/" + testUeId + "/20893"
	testGpsi = "msisdn-0900000001"
	testKey  = "8baf473f2f8fd09487cccbd7097c6862"
)

// testSubsData is the smallest body the write handlers accept.
func testSubsData() *SubsData {
	return &SubsData{
		WebAuthenticationSubscription: WebAuthenticationSubscription{
			PermanentKey: &PermanentKey{PermanentKeyValue: testKey},
			Opc:          &Opc{OpcValue: testKey},
		},
		AccessAndMobilitySubscriptionData: models.Udr_DR_AccessAndMobilitySubscriptionData{
			Gpsis: []string{testGpsi},
		},
	}
}

// serve sends an authenticated request to the subscriber API on store.
func serve(t *testing.T, store db.WebconsoleDbOperation, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	self := webui_context.GetSelf()
	oldKey, oldDB := jwtKey, self.DB
	jwtKey, self.DB = "subscriber-write-test-key", store
	defer func() { jwtKey, self.DB = oldKey, oldDB }()

	data, err := json.Marshal(body)
	require.NoError(t, err)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "user-a", "tenantId": "tenant-a", "email": "a@example.com", "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(jwtKey))
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Token", token)
	router := gin.New()
	AddService(router)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

// expectOwnSubscriber lets the handlers find the subscriber in their tenant.
func expectOwnSubscriber(store *mocks.MockWebconsoleDbOperation) {
	store.EXPECT().GetAmData(gomock.Any(), db.SubscriberKey{UeId: testUeId, ServingPlmnId: "20893"}).
		Return(db.Document{"tenantId": "tenant-a"}, nil).AnyTimes()
}

// TestSubscriberWriteStatus: the handlers answer what the DB layer reports.
func TestSubscriberWriteStatus(t *testing.T) {
	failure := errors.New("write failed")
	create := func(err error) func(*mocks.MockWebconsoleDbOperation) {
		return func(m *mocks.MockWebconsoleDbOperation) {
			m.EXPECT().CreateSubscriber(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
					require.Equal(t, testGpsi, sub.Gpsi)
					return nil, err
				})
		}
	}
	replace := func(err error) func(*mocks.MockWebconsoleDbOperation) {
		return func(m *mocks.MockWebconsoleDbOperation) {
			m.EXPECT().ReplaceSubscriber(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
					require.Equal(t, testGpsi, sub.Gpsi)
					return nil, err
				})
		}
	}
	deleteOne := func(err error) func(*mocks.MockWebconsoleDbOperation) {
		return func(m *mocks.MockWebconsoleDbOperation) {
			m.EXPECT().DeleteSubscriber(gomock.Any(), gomock.Any(), gomock.Any()).Return(err)
		}
	}
	deleteMany := func(err error) func(*mocks.MockWebconsoleDbOperation) {
		return func(m *mocks.MockWebconsoleDbOperation) {
			m.EXPECT().DeleteSubscribers(gomock.Any(), gomock.Any(), gomock.Any()).Return(err)
		}
	}
	many := []SubsListIE{{UeId: testUeId, PlmnID: "20893"}}

	for _, tt := range []struct {
		name, method, path string
		body               any
		expect             func(*mocks.MockWebconsoleDbOperation)
		want               int
		cause              string
	}{
		{"post", http.MethodPost, testPath, testSubsData(), create(nil), http.StatusCreated, ""},
		{"post fails", http.MethodPost, testPath, testSubsData(), create(failure), http.StatusInternalServerError, ""},
		{
			"post fails in part", http.MethodPost, testPath, testSubsData(),
			create(errors.Join(failure, failure)), http.StatusInternalServerError, "",
		},
		{
			"post existing ueId", http.MethodPost, testPath, testSubsData(),
			create(db.ErrAlreadyExists), http.StatusConflict, testUeId + " already exists",
		},
		{
			"post gpsi in use", http.MethodPost, testPath, testSubsData(),
			create(db.ErrGpsiInUse), http.StatusBadRequest, "duplicate gpsi",
		},
		{"put", http.MethodPut, testPath, testSubsData(), replace(nil), http.StatusNoContent, ""},
		{"put fails", http.MethodPut, testPath, testSubsData(), replace(failure), http.StatusInternalServerError, ""},
		{
			"put gpsi in use", http.MethodPut, testPath, testSubsData(),
			replace(db.ErrGpsiInUse), http.StatusBadRequest, "duplicate gpsi",
		},
		{"delete", http.MethodDelete, testPath, nil, deleteOne(nil), http.StatusNoContent, ""},
		{"delete fails", http.MethodDelete, testPath, nil, deleteOne(failure), http.StatusInternalServerError, ""},
		{"delete many", http.MethodDelete, "/api/subscriber", many, deleteMany(nil), http.StatusNoContent, ""},
		{
			"delete many fails", http.MethodDelete, "/api/subscriber", many,
			deleteMany(failure), http.StatusInternalServerError, "",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := mocks.NewMockWebconsoleDbOperation(gomock.NewController(t))
			expectOwnSubscriber(store)
			tt.expect(store)
			got := serve(t, store, tt.method, tt.path, tt.body)
			require.Equal(t, tt.want, got.Code, got.Body.String())
			require.Contains(t, got.Body.String(), tt.cause)
		})
	}
}

// TestAuthenticationDataIsCheckedBeforeWriting: data that can't be converted for
// UDR is answered with 400. The mock fails the test on any write.
func TestAuthenticationDataIsCheckedBeforeWriting(t *testing.T) {
	shortOp := &Milenage{Op: &Op{OpValue: testKey[1:]}}
	notHex := strings.Repeat("x", len(testKey))
	withOpc := func(k, opc string) WebAuthenticationSubscription {
		return WebAuthenticationSubscription{PermanentKey: &PermanentKey{PermanentKeyValue: k}, Opc: &Opc{OpcValue: opc}}
	}
	for name, auth := range map[string]WebAuthenticationSubscription{
		"OPc, empty K":        withOpc("", testKey),
		"OPc, K of 31 digits": withOpc(testKey[1:], testKey),
		"OPc, K of 33 digits": withOpc(testKey+"0", testKey),
		"OPc, K not hex":      withOpc(notHex, testKey),
		"OPc of 31 digits":    withOpc(testKey, testKey[1:]),
		"OPc of 33 digits":    withOpc(testKey, testKey+"0"),
		"OPc not hex":         withOpc(testKey, notHex),
		"nothing":             {},
		"no OPc and no OP":    {PermanentKey: &PermanentKey{PermanentKeyValue: testKey}},
		"empty OPc and OP":    {PermanentKey: &PermanentKey{PermanentKeyValue: testKey}, Opc: &Opc{}, Milenage: &Milenage{}},
		"OP of 31 digits":     {PermanentKey: &PermanentKey{PermanentKeyValue: testKey}, Milenage: shortOp},
		"no K":                {Opc: &Opc{OpcValue: testKey}},
		"OP not hex": {
			PermanentKey: &PermanentKey{PermanentKeyValue: testKey}, Milenage: &Milenage{Op: &Op{OpValue: notHex}},
		},
	} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
			t.Run(method+" "+name, func(t *testing.T) {
				store := mocks.NewMockWebconsoleDbOperation(gomock.NewController(t))
				expectOwnSubscriber(store)
				body := testSubsData()
				body.WebAuthenticationSubscription = auth
				got := serve(t, store, method, testPath, body)
				require.Equal(t, http.StatusBadRequest, got.Code, got.Body.String())
				require.Contains(t, got.Body.String(), "authentication data incorrect")
			})
		}
	}
}

// TestGpsisAreOptional: a body without gpsis is written with an empty list, so
// that a stored GPSI is removed, and authentication data is still checked.
func TestGpsisAreOptional(t *testing.T) {
	for _, gpsis := range [][]string{nil, {}} {
		for _, method := range []string{http.MethodPost, http.MethodPut} {
			store := mocks.NewMockWebconsoleDbOperation(gomock.NewController(t))
			expectOwnSubscriber(store)
			write := func(_ context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
				require.Empty(t, sub.Gpsi)
				require.Contains(t, sub.AmData, "gpsis")
				require.Empty(t, sub.AmData["gpsis"])
				return nil, nil
			}
			want := http.StatusCreated
			if method == http.MethodPut {
				want = http.StatusNoContent
				store.EXPECT().ReplaceSubscriber(gomock.Any(), gomock.Any()).DoAndReturn(write)
			} else {
				store.EXPECT().CreateSubscriber(gomock.Any(), gomock.Any()).DoAndReturn(write)
			}
			body := testSubsData()
			body.AccessAndMobilitySubscriptionData.Gpsis = gpsis
			got := serve(t, store, method, testPath, body)
			require.Equal(t, want, got.Code, got.Body.String())

			body.WebAuthenticationSubscription = WebAuthenticationSubscription{}
			got = serve(t, store, method, testPath, body)
			require.Equal(t, http.StatusBadRequest, got.Code, got.Body.String())
			require.Contains(t, got.Body.String(), "authentication data incorrect")
		}
	}
}

// TestSubscriberListWithoutGpsis: one subscriber without gpsis doesn't break the
// list.
func TestSubscriberListWithoutGpsis(t *testing.T) {
	store := mocks.NewMockWebconsoleDbOperation(gomock.NewController(t))
	entry := func(ueId string, gpsis any) db.SubscriberListEntry {
		amData := db.Document{"ueId": ueId, "servingPlmnId": "20893", "tenantId": "tenant-a"}
		if gpsis != nil {
			amData["gpsis"] = gpsis
		}
		return db.SubscriberListEntry{AmData: amData}
	}
	store.EXPECT().ListSubscribers(gomock.Any()).Return([]db.SubscriberListEntry{
		entry("imsi-1", nil), entry("imsi-2", []any{}), entry("imsi-3", []any{testGpsi}),
	}, nil)
	got := serve(t, store, http.MethodGet, "/api/subscriber", nil)
	require.Equal(t, http.StatusOK, got.Code, got.Body.String())
	var list []SubsListIE
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &list))
	require.Len(t, list, 3)
	require.Empty(t, list[0].Gpsi)
	require.Empty(t, list[1].Gpsi)
	require.Equal(t, testGpsi, list[2].Gpsi)
}
