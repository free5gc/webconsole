// Package dbtest is the behavioral contract of db.WebconsoleDbOperation.
//
// Every implementation runs RunSuite from its own _test.go file. The suite
// talks to the store only through the interface, so it must not import any
// database driver.
package dbtest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/free5gc/openapi/models"
	"github.com/free5gc/webconsole/backend/internal/db"
)

const (
	testPlmn      = "20893"
	otherPlmn     = "46692"
	sdA           = "010203"
	sdB           = "112233"
	snssaiA       = "01010203"
	dnnInternet   = "internet"
	filterA       = "1.1.1.1/32"
	filterB       = "2.2.2.2/32"
	methodOnline  = "Online"
	methodOffline = "Offline"
	adminName     = "admin"

	fieldSnssai     = "snssai"
	fieldFilter     = "filter"
	fieldQosRef     = "qosRef"
	fieldTenantId   = "tenantId"
	fieldUplink     = "uplink"
	fieldTenantName = "tenantName"
)

// Harness is what an implementation provides to the suite.
type Harness struct {
	// New is called once per subtest and must return a store that is empty.
	// The suite never calls Close: the caller owns the connection lifecycle
	// (implementations may share one connection between the stores they
	// return).
	New func(t *testing.T) db.WebconsoleDbOperation
	// AssignRatingGroup does what PCF does when a session starts on the
	// charging template of ueId with this quota: it stores a copy of it with
	// ratingGroup.
	AssignRatingGroup func(t *testing.T, ctx context.Context, ueId, quota string, ratingGroup int32)
}

// RunSuite runs the contract against the implementation h provides.
func RunSuite(t *testing.T, h Harness) {
	t.Helper()
	require.NotNil(t, h.New, "Harness.New")
	require.NotNil(t, h.AssignRatingGroup, "Harness.AssignRatingGroup")
	cases := []struct {
		name string
		fn   func(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation)
	}{
		{"EmptyStore", testEmptyStore},
		{"Profiles", testProfiles},
		{"Tenants", testTenants},
		{"Users", testUsers},
		{"DeleteTenantCascades", testDeleteTenantCascades},
		{"EnsureAdmin", testEnsureAdmin},
		{"Gpsi", testGpsi},
		{"CreateExistingSubscriber", testCreateExistingSubscriber},
		{"CreateSubscriberRoundTrip", testCreateSubscriberRoundTrip},
		{"CreateSubscriberWithoutTenant", testCreateSubscriberWithoutTenant},
		{"ReplaceSubscriberClearsOldRows", testReplaceSubscriberClearsOldRows},
		{"PatchSubscriber", testPatchSubscriber},
		{"PatchMissingRecord", testPatchMissingRecord},
		{"InputDocuments", testInputDocuments},
		{"DeleteSubscriber", testDeleteSubscriber},
		{"DeleteSubscriberTenantScope", testDeleteSubscriberTenantScope},
		{"DeleteSubscribers", testDeleteSubscribers},
		{"DeleteSubscribersTenantScope", testDeleteSubscribersTenantScope},
		{"ChargingData", func(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
			testChargingData(t, ctx, s, h.AssignRatingGroup)
		}},
		{"RechargeSessions", func(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
			testRechargeSessions(t, ctx, s, h.AssignRatingGroup)
		}},
		{"DeleteKeepsSessionCopies", func(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
			testDeleteKeepsSessionCopies(t, ctx, s, h.AssignRatingGroup)
		}},
		{"FindStaticIpCollision", testFindStaticIpCollision},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := h.New(t)
			require.NotNil(t, s, "Harness.New returned nil")
			c.fn(t, t.Context(), s)
		})
	}
}

// ---------------------------------------------------------------- fixtures

func key(ueId string) db.SubscriberKey {
	return db.SubscriberKey{UeId: ueId, ServingPlmnId: testPlmn}
}

func smEntry(sst int32, sd string) db.SmDataEntry {
	nssai := db.Document{"sst": int(sst)}
	if sd != "" {
		nssai["sd"] = sd
	}
	return db.SmDataEntry{
		SingleNssai: &models.Snssai{Sst: sst, Sd: sd},
		Doc: db.Document{
			"singleNssai": nssai,
			"dnnConfigurations": db.Document{
				dnnInternet: db.Document{"pduSessionTypes": db.Document{"defaultSessionType": "IPV4"}},
			},
		},
	}
}

// sliceCharging is a slice-level charging record (no dnn / filter).
func sliceCharging(method, quota string, qosRef int) db.ChargingDataEntry {
	return db.ChargingDataEntry{
		Doc: db.Document{
			fieldSnssai:      snssaiA,
			"dnn":            "",
			fieldFilter:      "",
			fieldQosRef:      qosRef,
			"chargingMethod": method,
			"quota":          quota,
			"unitCost":       "1",
		},
		Snssai: snssaiA,
		QosRef: qosRef,
		Quota:  quota,
	}
}

// flowCharging is a flow-level charging record.
func flowCharging(method, quota, filter string, qosRef int) db.ChargingDataEntry {
	return db.ChargingDataEntry{
		Doc: db.Document{
			fieldSnssai:      snssaiA,
			"dnn":            dnnInternet,
			fieldFilter:      filter,
			fieldQosRef:      qosRef,
			"chargingMethod": method,
			"quota":          quota,
			"unitCost":       "1",
		},
		Snssai: snssaiA,
		Dnn:    dnnInternet,
		Filter: filter,
		QosRef: qosRef,
		Quota:  quota,
	}
}

func flowRule(filter string, qosRef int) db.Document {
	return db.Document{
		fieldFilter: filter, "precedence": 128, fieldSnssai: snssaiA, "dnn": dnnInternet, fieldQosRef: qosRef,
	}
}

func qosFlow(qosRef int) db.Document {
	return db.Document{
		fieldSnssai: snssaiA, "dnn": dnnInternet, fieldQosRef: qosRef, "5qi": 9,
		"mbrUL": "200 Mbps", "mbrDL": "100 Mbps",
	}
}

// newSubscriber builds a complete subscriber with fresh maps (the
// implementation may add key fields to the documents it is given).
func newSubscriber(ueId, tenantId string) *db.SubscriberWrite {
	return &db.SubscriberWrite{
		SubscriberKey: key(ueId),
		TenantId:      tenantId,
		WebAuthenticationSubscription: db.Document{
			"authenticationMethod": "5G_AKA",
			"permanentKey":         db.Document{"permanentKeyValue": "8baf473f2f8fd09487cccbd7097c6862"},
			"sequenceNumber":       "16f3b3f70fc2",
		},
		AuthenticationSubscription: db.Document{
			"authenticationMethod":          "5G_AKA",
			"authenticationManagementField": "8000",
			"sequenceNumber":                db.Document{"sqn": "16f3b3f70fc2"},
		},
		AmData: db.Document{
			"gpsis":            []interface{}{"msisdn-0900000000"},
			"subscribedUeAmbr": db.Document{fieldUplink: "1 Gbps", "downlink": "2 Gbps"},
		},
		SmData: []db.SmDataEntry{smEntry(1, sdA), smEntry(1, sdB)},
		SmfSelectionData: db.Document{
			"subscribedSnssaiInfos": db.Document{
				snssaiA: db.Document{"dnnInfos": []interface{}{db.Document{"dnn": dnnInternet}}},
			},
		},
		AmPolicyData: db.Document{"subscCats": []interface{}{"free5gc"}},
		SmPolicyData: db.Document{
			"smPolicySnssaiData": db.Document{
				snssaiA: db.Document{fieldSnssai: db.Document{"sst": 1, "sd": sdA}},
			},
		},
		FlowRules: []db.Document{flowRule(filterA, 1)},
		QosFlows:  []db.Document{qosFlow(1)},
		ChargingData: []db.ChargingDataEntry{
			sliceCharging(methodOffline, "0", 0),
			flowCharging(methodOnline, "5000", filterA, 1),
		},
	}
}

// withGpsi sets the GPSI of sub.
func withGpsi(sub *db.SubscriberWrite, gpsi string) *db.SubscriberWrite {
	sub.Gpsi = gpsi
	return sub
}

func emptyPatch(ueId, tenantId string) *db.SubscriberPatch {
	return &db.SubscriberPatch{
		SubscriberKey:                 key(ueId),
		TenantId:                      tenantId,
		WebAuthenticationSubscription: db.Document{},
		AuthenticationSubscription:    db.Document{},
		AmData:                        db.Document{},
		SmfSelectionData:              db.Document{},
		AmPolicyData:                  db.Document{},
		SmPolicyData:                  db.Document{},
	}
}

func mustCreate(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation, sub *db.SubscriberWrite) {
	t.Helper()
	events, err := s.CreateSubscriber(ctx, sub)
	require.NoError(t, err, "CreateSubscriber %s", sub.UeId)
	require.Empty(t, events, "CreateSubscriber %s: no stored ratingGroup, no recharge", sub.UeId)
}

// ---------------------------------------------------------------- helpers

func requireNotFound(t *testing.T, err error, what string) {
	t.Helper()
	require.Error(t, err, "%s: want ErrNotFound, got nil", what)
	require.Truef(t, errors.Is(err, db.ErrNotFound), "%s: want ErrNotFound, got %v", what, err)
}

// toFloat converts any numeric value a store may return (int, int32, int64,
// float64, ...) to float64.
func toFloat(v interface{}) (float64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	default:
		return 0, false
	}
}

func assertNum(t *testing.T, want float64, got interface{}, what string) {
	t.Helper()
	f, ok := toFloat(got)
	if assert.Truef(t, ok, "%s: %v (%T) is not a number", what, got, got) {
		assert.InDeltaf(t, want, f, 0, "%s", what)
	}
}

// asMap accepts any map with string keys (stores may return named map types
// for nested documents) and ordered documents (slices of {Key, Value}).
func asMap(v interface{}) (map[string]interface{}, bool) {
	if m, ok := v.(map[string]interface{}); ok {
		return m, true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().String()] = iter.Value().Interface()
		}
		return out, true
	case reflect.Slice:
		if rv.Type().Elem().Kind() != reflect.Struct {
			return nil, false
		}
		out := make(map[string]interface{}, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			e := rv.Index(i)
			k, val := e.FieldByName("Key"), e.FieldByName("Value")
			if !k.IsValid() || !val.IsValid() || k.Kind() != reflect.String {
				return nil, false
			}
			out[k.String()] = val.Interface()
		}
		return out, true
	default:
		return nil, false
	}
}

// path walks nested documents; it returns nil when a step is missing.
func path(doc interface{}, keys ...string) interface{} {
	cur := doc
	for _, k := range keys {
		m, ok := asMap(cur)
		if !ok {
			return nil
		}
		cur = m[k]
	}
	return cur
}

func assertKeyFields(t *testing.T, doc db.Document, ueId, plmn, tenantId, what string) {
	t.Helper()
	require.NotNilf(t, doc, "%s is nil", what)
	assert.Equalf(t, ueId, doc["ueId"], "%s.ueId", what)
	if plmn != "" {
		assert.Equalf(t, plmn, doc["servingPlmnId"], "%s.servingPlmnId", what)
	}
	if tenantId != "" {
		assert.Equalf(t, tenantId, doc[fieldTenantId], "%s.tenantId", what)
	}
}

func stringsOf(docs []db.Document, field string) []string {
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, fmt.Sprint(d[field]))
	}
	return out
}

// subscriberGone checks that nothing readable through the interface is left.
func subscriberGone(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation, k db.SubscriberKey) {
	t.Helper()
	_, err := s.GetWebAuthenticationSubscription(ctx, k.UeId)
	requireNotFound(t, err, "GetWebAuthenticationSubscription "+k.UeId)
	_, err = s.GetAmData(ctx, k)
	requireNotFound(t, err, "GetAmData "+k.UeId)
	data, err := s.GetSubscriber(ctx, k)
	require.NoError(t, err, "GetSubscriber %s never reports ErrNotFound", k.UeId)
	assert.Nil(t, data.WebAuthenticationSubscription, "webAuth")
	assert.Empty(t, data.SmData, "smData")
	assert.Nil(t, data.SmfSelectionData, "smfSelectionData")
	assert.Nil(t, data.AmPolicyData, "amPolicyData")
	assert.Nil(t, data.SmPolicyData, "smPolicyData")
	assert.Empty(t, data.FlowRules, "flowRules")
	assert.Empty(t, data.QosFlows, "qosFlows")
	assert.Empty(t, data.ChargingData, "chargingData")
}

// subscriberPresent checks the records read through the interface are there.
func subscriberPresent(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation, k db.SubscriberKey) {
	t.Helper()
	_, err := s.GetWebAuthenticationSubscription(ctx, k.UeId)
	require.NoError(t, err, "GetWebAuthenticationSubscription %s", k.UeId)
	_, err = s.GetAmData(ctx, k)
	require.NoError(t, err, "GetAmData %s", k.UeId)
	data, err := s.GetSubscriber(ctx, k)
	require.NoError(t, err, "GetSubscriber %s", k.UeId)
	assert.Len(t, data.SmData, 2, "smData of %s", k.UeId)
	assert.Len(t, data.FlowRules, 1, "flowRules of %s", k.UeId)
	assert.Len(t, data.QosFlows, 1, "qosFlows of %s", k.UeId)
	assert.Len(t, data.ChargingData, 2, "chargingData of %s", k.UeId)
}

// ---------------------------------------------------------------- cases

func testEmptyStore(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	k := key("imsi-208930000000001")

	_, err := s.GetWebAuthenticationSubscription(ctx, k.UeId)
	requireNotFound(t, err, "GetWebAuthenticationSubscription")
	_, err = s.GetAmData(ctx, k)
	requireNotFound(t, err, "GetAmData")
	_, err = s.GetAmDataByTenant(ctx, "t1", k.UeId)
	requireNotFound(t, err, "GetAmDataByTenant")
	_, err = s.GetIdentityByGpsi(ctx, "msisdn-0900000000")
	requireNotFound(t, err, "GetIdentityByGpsi")
	_, err = s.GetChargingDataByRatingGroup(ctx, k.UeId, 1)
	requireNotFound(t, err, "GetChargingDataByRatingGroup")
	_, err = s.GetTenant(ctx, "t1")
	requireNotFound(t, err, "GetTenant")
	_, err = s.GetTenantByName(ctx, "alpha")
	requireNotFound(t, err, "GetTenantByName")
	_, err = s.GetUser(ctx, "t1", "u1")
	requireNotFound(t, err, "GetUser")
	_, err = s.GetUserByEmail(ctx, "a@example.com")
	requireNotFound(t, err, "GetUserByEmail")
	_, err = s.GetSmPolicyData(ctx, k.UeId)
	requireNotFound(t, err, "GetSmPolicyData")
	_, err = s.GetProfile(ctx, "p1")
	requireNotFound(t, err, "GetProfile")

	// GetSubscriber of an unknown subscriber returns empty data, no error.
	subscriberGone(t, ctx, s, k)

	subs, err := s.ListSubscribers(ctx)
	require.NoError(t, err)
	assert.Empty(t, subs, "ListSubscribers")
	amData, err := s.ListAmDataByTenant(ctx, "t1")
	require.NoError(t, err)
	assert.Empty(t, amData, "ListAmDataByTenant")
	charging, err := s.ListChargingData(ctx, methodOnline)
	require.NoError(t, err)
	assert.Empty(t, charging, "ListChargingData")
	collisions, err := s.FindStaticIpCollision(ctx, db.StaticIpQuery{Sst: 1, Sd: sdA})
	require.NoError(t, err)
	assert.Empty(t, collisions, "FindStaticIpCollision")
	tenants, err := s.ListTenants(ctx)
	require.NoError(t, err)
	assert.Empty(t, tenants, "ListTenants")
	users, err := s.ListUsers(ctx, "t1")
	require.NoError(t, err)
	assert.Empty(t, users, "ListUsers")
	profiles, err := s.ListProfiles(ctx)
	require.NoError(t, err)
	assert.Empty(t, profiles, "ListProfiles")

	// Deleting what does not exist is not an error.
	require.NoError(t, s.DeleteSubscriber(ctx, k, db.TenantScope{}), "DeleteSubscriber")
	require.NoError(t, s.DeleteSubscribers(ctx, []db.SubscriberKey{k}, db.TenantScope{}), "DeleteSubscribers")
	require.NoError(t, s.DeleteTenant(ctx, "t1"), "DeleteTenant")
	require.NoError(t, s.DeleteUser(ctx, "t1", "u1"), "DeleteUser")
	require.NoError(t, s.DeleteProfile(ctx, "p1"), "DeleteProfile")
}

func profile(name, ambr string) db.Document {
	return db.Document{"profileName": name, "ueAmbr": ambr, fieldSnssai: db.Document{"sst": 1, "sd": sdA}}
}

func testProfiles(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	p1 := profile("p1", "1 Gbps")
	p1["legacy"] = "keep-or-drop"
	require.NoError(t, s.PutProfile(ctx, "p1", p1))

	got, err := s.GetProfile(ctx, "p1")
	require.NoError(t, err)
	assert.Equal(t, "p1", got["profileName"])
	assert.Equal(t, "1 Gbps", got["ueAmbr"])
	assertNum(t, 1, path(got, fieldSnssai, "sst"), "profile.snssai.sst")

	// PutProfile upserts.
	require.NoError(t, s.PutProfile(ctx, "p1", profile("p1", "2 Gbps")))
	got, err = s.GetProfile(ctx, "p1")
	require.NoError(t, err)
	assert.Equal(t, "2 Gbps", got["ueAmbr"], "PutProfile overwrite")
	list, err := s.ListProfiles(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1, "PutProfile twice keeps one record")

	// ReplaceProfile stores exactly the new profile.
	require.NoError(t, s.ReplaceProfile(ctx, "p1", profile("p1", "3 Gbps")))
	got, err = s.GetProfile(ctx, "p1")
	require.NoError(t, err)
	assert.Equal(t, "3 Gbps", got["ueAmbr"], "ReplaceProfile")
	assert.NotContains(t, got, "legacy", "ReplaceProfile drops fields of the old profile")

	// ReplaceProfile of an unknown name stores it.
	require.NoError(t, s.ReplaceProfile(ctx, "p2", profile("p2", "4 Gbps")))
	require.NoError(t, s.PutProfile(ctx, "p3", profile("p3", "5 Gbps")))
	require.NoError(t, s.PutProfile(ctx, "p4", profile("p4", "6 Gbps")))
	list, err = s.ListProfiles(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"p1", "p2", "p3", "p4"}, stringsOf(list, "profileName"))

	require.NoError(t, s.DeleteProfile(ctx, "p1"))
	_, err = s.GetProfile(ctx, "p1")
	requireNotFound(t, err, "GetProfile after DeleteProfile")

	require.NoError(t, s.DeleteProfiles(ctx, []string{"p2", "p3", "missing"}))
	list, err = s.ListProfiles(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"p4"}, stringsOf(list, "profileName"), "DeleteProfiles")
	require.Error(t, s.DeleteProfiles(ctx, nil), "DeleteProfiles of an empty list")
}

func testTenants(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	require.NoError(t, s.PutTenant(ctx, "t1", db.Document{fieldTenantId: "t1", fieldTenantName: "alpha"}))
	require.NoError(t, s.PutTenant(ctx, "t2", db.Document{fieldTenantId: "t2", fieldTenantName: "gamma"}))

	got, err := s.GetTenant(ctx, "t1")
	require.NoError(t, err)
	assert.Equal(t, "alpha", got[fieldTenantName])
	got, err = s.GetTenantByName(ctx, "alpha")
	require.NoError(t, err)
	assert.Equal(t, "t1", got[fieldTenantId])

	// PutTenant upserts.
	require.NoError(t, s.PutTenant(ctx, "t1", db.Document{fieldTenantId: "t1", fieldTenantName: "beta"}))
	got, err = s.GetTenant(ctx, "t1")
	require.NoError(t, err)
	assert.Equal(t, "beta", got[fieldTenantName], "PutTenant overwrite")
	_, err = s.GetTenantByName(ctx, "alpha")
	requireNotFound(t, err, "GetTenantByName old name")

	list, err := s.ListTenants(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"t1", "t2"}, stringsOf(list, fieldTenantId))
}

func user(tenantId, userId, email, password string) db.Document {
	return db.Document{fieldTenantId: tenantId, "userId": userId, "email": email, "encryptedPassword": password}
}

func testUsers(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const emailA, emailB = "a@example.com", "b@example.com"
	require.NoError(t, s.PutUser(ctx, "t1", "u1", user("t1", "u1", emailA, "h1")))
	require.NoError(t, s.PutUser(ctx, "t2", "u2", user("t2", "u2", emailB, "h1")))

	got, err := s.GetUser(ctx, "t1", "u1")
	require.NoError(t, err)
	assert.Equal(t, emailA, got["email"])
	_, err = s.GetUser(ctx, "t2", "u1")
	requireNotFound(t, err, "GetUser of another tenant")
	got, err = s.GetUserByEmail(ctx, emailA)
	require.NoError(t, err)
	assert.Equal(t, "u1", got["userId"])

	// PutUser upserts.
	require.NoError(t, s.PutUser(ctx, "t1", "u1", user("t1", "u1", emailA, "h2")))
	got, err = s.GetUser(ctx, "t1", "u1")
	require.NoError(t, err)
	assert.Equal(t, "h2", got["encryptedPassword"], "PutUser overwrite")

	list, err := s.ListUsers(ctx, "t1")
	require.NoError(t, err)
	assert.Equal(t, []string{"u1"}, stringsOf(list, "userId"), "ListUsers t1")
	list, err = s.ListUsers(ctx, "t2")
	require.NoError(t, err)
	assert.Equal(t, []string{"u2"}, stringsOf(list, "userId"), "ListUsers t2")

	// DeleteUser is tenant-scoped.
	require.NoError(t, s.DeleteUser(ctx, "t1", "u2"))
	_, err = s.GetUser(ctx, "t2", "u2")
	require.NoError(t, err, "DeleteUser with another tenant must not delete u2")
	require.NoError(t, s.DeleteUser(ctx, "t1", "u1"))
	_, err = s.GetUser(ctx, "t1", "u1")
	requireNotFound(t, err, "GetUser after DeleteUser")
}

func testDeleteTenantCascades(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	require.NoError(t, s.PutTenant(ctx, "t1", db.Document{fieldTenantId: "t1", fieldTenantName: "alpha"}))
	require.NoError(t, s.PutTenant(ctx, "t2", db.Document{fieldTenantId: "t2", fieldTenantName: "beta"}))
	require.NoError(t, s.PutUser(ctx, "t1", "u1", user("t1", "u1", "a@example.com", "h")))
	require.NoError(t, s.PutUser(ctx, "t1", "u2", user("t1", "u2", "b@example.com", "h")))
	require.NoError(t, s.PutUser(ctx, "t2", "u3", user("t2", "u3", "c@example.com", "h")))
	mustCreate(t, ctx, s, newSubscriber("imsi-208930000000001", "t1"))
	mustCreate(t, ctx, s, newSubscriber("imsi-208930000000002", "t2"))

	require.NoError(t, s.DeleteTenant(ctx, "t1"))

	_, err := s.GetTenant(ctx, "t1")
	requireNotFound(t, err, "GetTenant after DeleteTenant")
	users, err := s.ListUsers(ctx, "t1")
	require.NoError(t, err)
	assert.Empty(t, users, "users of the deleted tenant")
	amData, err := s.ListAmDataByTenant(ctx, "t1")
	require.NoError(t, err)
	assert.Empty(t, amData, "amData of the deleted tenant")
	_, err = s.GetAmData(ctx, key("imsi-208930000000001"))
	requireNotFound(t, err, "GetAmData of the deleted tenant")

	_, err = s.GetTenant(ctx, "t2")
	require.NoError(t, err, "other tenant kept")
	users, err = s.ListUsers(ctx, "t2")
	require.NoError(t, err)
	assert.Len(t, users, 1, "users of the other tenant kept")
	amData, err = s.ListAmDataByTenant(ctx, "t2")
	require.NoError(t, err)
	assert.Len(t, amData, 1, "amData of the other tenant kept")
}

func testEnsureAdmin(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	require.NoError(t, s.PutTenant(ctx, "t-other", db.Document{fieldTenantId: "t-other", fieldTenantName: "other"}))
	require.NoError(t, s.PutUser(ctx, "t-other", "u-other", user("t-other", "u-other", "o@example.com", "h")))

	for i, tenantId := range []string{"t-admin-1", "t-admin-2"} {
		tenant := db.Document{fieldTenantId: tenantId, fieldTenantName: adminName}
		admin := db.Document{"userId": fmt.Sprintf("u-admin-%d", i), "email": adminName, "encryptedPassword": "h"}
		require.NoError(t, s.EnsureAdmin(ctx, tenant, admin), "EnsureAdmin #%d", i+1)
	}

	tenants, err := s.ListTenants(ctx)
	require.NoError(t, err)
	var admins []db.Document
	for _, tn := range tenants {
		if tn[fieldTenantName] == adminName {
			admins = append(admins, tn)
		}
	}
	require.Len(t, admins, 1, "exactly one admin tenant")
	adminTenantId := admins[0][fieldTenantId]
	assert.Equal(t, "t-admin-2", adminTenantId, "the last EnsureAdmin wins")

	got, err := s.GetTenantByName(ctx, adminName)
	require.NoError(t, err)
	assert.Equal(t, adminTenantId, got[fieldTenantId])

	adminUser, err := s.GetUserByEmail(ctx, adminName)
	require.NoError(t, err)
	assert.Equal(t, adminTenantId, adminUser[fieldTenantId], "admin user.tenantId == admin tenant.tenantId")
	assert.Equal(t, "u-admin-1", adminUser["userId"])

	users, err := s.ListUsers(ctx, "t-admin-1")
	require.NoError(t, err)
	assert.Empty(t, users, "the first admin user was removed")
	users, err = s.ListUsers(ctx, "t-admin-2")
	require.NoError(t, err)
	assert.Len(t, users, 1, "exactly one admin user")

	_, err = s.GetTenant(ctx, "t-other")
	require.NoError(t, err, "non-admin tenant kept")
	_, err = s.GetUser(ctx, "t-other", "u-other")
	require.NoError(t, err, "non-admin user kept")
}

// testGpsi: a subscriber is stored with its GPSI, which no other UE can take.
func testGpsi(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue, other = "imsi-208930000000001", "imsi-208930000000002"
	const gpsi1, gpsi2 = "msisdn-0900000001", "msisdn-0900000002"
	requireOwner := func(gpsi, want string) {
		t.Helper()
		got, err := s.GetIdentityByGpsi(ctx, gpsi)
		require.NoError(t, err)
		assert.Equal(t, want, got["ueId"])
		assert.Equal(t, gpsi, got["gpsi"])
	}
	mustReplace := func(ueId, gpsi string) {
		t.Helper()
		_, err := s.ReplaceSubscriber(ctx, withGpsi(newSubscriber(ueId, "t1"), gpsi))
		require.NoError(t, err, "ReplaceSubscriber %s with %q", ueId, gpsi)
	}

	mustCreate(t, ctx, s, withGpsi(newSubscriber(ue, "t1"), gpsi1))
	requireOwner(gpsi1, ue)

	// Another UE can't take it, and nothing of that UE is stored.
	for _, op := range []func(context.Context, *db.SubscriberWrite) ([]db.RechargeEvent, error){
		s.CreateSubscriber, s.ReplaceSubscriber,
	} {
		_, err := op(ctx, withGpsi(newSubscriber(other, "t1"), gpsi1))
		require.ErrorIs(t, err, db.ErrGpsiInUse)
		subscriberGone(t, ctx, s, key(other))
		requireOwner(gpsi1, ue)
	}

	// The UE itself can keep it, or change it, which frees the old one.
	mustReplace(ue, gpsi1)
	requireOwner(gpsi1, ue)
	mustReplace(ue, gpsi2)
	requireOwner(gpsi2, ue)
	mustCreate(t, ctx, s, withGpsi(newSubscriber(other, "t1"), gpsi1))
	requireOwner(gpsi1, other)

	// Any number of UEs can be without MSISDN.
	mustReplace(ue, db.NoMsisdn)
	mustReplace(other, db.NoMsisdn)
	_, err := s.GetIdentityByGpsi(ctx, gpsi1)
	requireNotFound(t, err, "GetIdentityByGpsi of a replaced GPSI")

	// No GPSI removes the stored one.
	mustReplace(ue, gpsi1)
	mustReplace(ue, "")
	_, err = s.GetIdentityByGpsi(ctx, gpsi1)
	requireNotFound(t, err, "GetIdentityByGpsi of a removed GPSI")
}

// testCreateExistingSubscriber: a ueId can be created once, in one PLMN. The
// second attempt changes nothing, and it is reported before a GPSI in use.
func testCreateExistingSubscriber(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue, other = "imsi-208930000000001", "imsi-208930000000002"
	mustCreate(t, ctx, s, withGpsi(newSubscriber(ue, "t1"), "msisdn-0900000001"))
	mustCreate(t, ctx, s, withGpsi(newSubscriber(other, "t1"), "msisdn-0900000002"))

	for _, plmn := range []string{testPlmn, otherPlmn} {
		for _, gpsi := range []string{"msisdn-0900000002", "msisdn-0900000003"} {
			again := withGpsi(newSubscriber(ue, "t2"), gpsi)
			again.ServingPlmnId = plmn
			again.SmData = nil
			_, err := s.CreateSubscriber(ctx, again)
			require.ErrorIs(t, err, db.ErrAlreadyExists)
		}
	}
	subscriberPresent(t, ctx, s, key(ue))
	_, err := s.GetAmDataByTenant(ctx, "t1", ue)
	require.NoError(t, err, "tenant kept")
	_, err = s.GetAmData(ctx, db.SubscriberKey{UeId: ue, ServingPlmnId: otherPlmn})
	requireNotFound(t, err, "amData in the other PLMN")
	identity, err := s.GetIdentityByGpsi(ctx, "msisdn-0900000001")
	require.NoError(t, err, "GPSI kept")
	assert.Equal(t, ue, identity["ueId"])

	// Replacing it in another PLMN adds it there.
	second := withGpsi(newSubscriber(ue, "t1"), "msisdn-0900000001")
	second.ServingPlmnId = otherPlmn
	_, err = s.ReplaceSubscriber(ctx, second)
	require.NoError(t, err)
	subscriberPresent(t, ctx, s, db.SubscriberKey{UeId: ue, ServingPlmnId: otherPlmn})
}

func testCreateSubscriberRoundTrip(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue, tenant = "imsi-208930000000001", "t1"
	k := key(ue)
	mustCreate(t, ctx, s, newSubscriber(ue, tenant))

	webAuth, err := s.GetWebAuthenticationSubscription(ctx, ue)
	require.NoError(t, err)
	assertKeyFields(t, webAuth, ue, "", tenant, "webAuth")
	assert.Equal(t, "8baf473f2f8fd09487cccbd7097c6862", path(webAuth, "permanentKey", "permanentKeyValue"))

	amData, err := s.GetAmData(ctx, k)
	require.NoError(t, err)
	assertKeyFields(t, amData, ue, testPlmn, tenant, "amData")
	assert.Equal(t, "2 Gbps", path(amData, "subscribedUeAmbr", "downlink"))
	_, err = s.GetAmData(ctx, db.SubscriberKey{UeId: ue, ServingPlmnId: otherPlmn})
	requireNotFound(t, err, "GetAmData with another plmn")

	amData, err = s.GetAmDataByTenant(ctx, tenant, ue)
	require.NoError(t, err)
	assertKeyFields(t, amData, ue, testPlmn, tenant, "GetAmDataByTenant")
	_, err = s.GetAmDataByTenant(ctx, "t2", ue)
	requireNotFound(t, err, "GetAmDataByTenant of another tenant")
	list, err := s.ListAmDataByTenant(ctx, tenant)
	require.NoError(t, err)
	assert.Equal(t, []string{ue}, stringsOf(list, "ueId"), "ListAmDataByTenant")

	data, err := s.GetSubscriber(ctx, k)
	require.NoError(t, err)
	assertKeyFields(t, data.WebAuthenticationSubscription, ue, "", tenant, "GetSubscriber.webAuth")
	require.Len(t, data.SmData, 2, "smData")
	for i, d := range data.SmData {
		assertKeyFields(t, d, ue, testPlmn, "", fmt.Sprintf("smData[%d]", i))
		assertNum(t, 1, path(d, "singleNssai", "sst"), "smData.singleNssai.sst")
	}
	assert.ElementsMatch(t, []interface{}{sdA, sdB},
		[]interface{}{path(data.SmData[0], "singleNssai", "sd"), path(data.SmData[1], "singleNssai", "sd")})
	assertKeyFields(t, data.SmfSelectionData, ue, testPlmn, "", "smfSelectionData")
	assert.NotNil(t, path(data.SmfSelectionData, "subscribedSnssaiInfos", snssaiA), "smfSelectionData content")
	assertKeyFields(t, data.AmPolicyData, ue, "", "", "amPolicyData")
	assertKeyFields(t, data.SmPolicyData, ue, "", "", "smPolicyData")
	assert.Equal(t, sdA, path(data.SmPolicyData, "smPolicySnssaiData", snssaiA, fieldSnssai, "sd"))
	require.Len(t, data.FlowRules, 1, "flowRules")
	assertKeyFields(t, data.FlowRules[0], ue, testPlmn, "", "flowRule")
	assert.Equal(t, filterA, data.FlowRules[0][fieldFilter])
	require.Len(t, data.QosFlows, 1, "qosFlows")
	assertKeyFields(t, data.QosFlows[0], ue, testPlmn, "", "qosFlow")
	assertNum(t, 9, data.QosFlows[0]["5qi"], "qosFlow.5qi")
	require.Len(t, data.ChargingData, 2, "chargingData")
	for i, d := range data.ChargingData {
		assertKeyFields(t, d, ue, testPlmn, "", fmt.Sprintf("chargingData[%d]", i))
	}
	assert.ElementsMatch(t, []string{methodOnline, methodOffline}, stringsOf(data.ChargingData, "chargingMethod"))

	entries, err := s.ListSubscribers(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 1, "ListSubscribers")
	assertKeyFields(t, entries[0].AmData, ue, testPlmn, tenant, "ListSubscribers.amData")
	assertKeyFields(t, entries[0].WebAuthenticationSubscription, ue, "", tenant, "ListSubscribers.webAuth")

	// A second subscriber shows up with its own webAuth.
	const ue2 = "imsi-208930000000002"
	mustCreate(t, ctx, s, newSubscriber(ue2, tenant))
	entries, err = s.ListSubscribers(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 2, "ListSubscribers")
	for _, e := range entries {
		require.NotNil(t, e.WebAuthenticationSubscription)
		assert.Equal(t, e.AmData["ueId"], e.WebAuthenticationSubscription["ueId"], "entry pairs amData with its webAuth")
	}
}

func testCreateSubscriberWithoutTenant(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue = "imsi-208930000000001"
	mustCreate(t, ctx, s, newSubscriber(ue, ""))

	amData, err := s.GetAmData(ctx, key(ue))
	require.NoError(t, err)
	assertKeyFields(t, amData, ue, testPlmn, "", "amData")
	assert.NotContains(t, amData, fieldTenantId, "no tenantId written when TenantId is empty")
	webAuth, err := s.GetWebAuthenticationSubscription(ctx, ue)
	require.NoError(t, err)
	assert.NotContains(t, webAuth, fieldTenantId, "no tenantId written when TenantId is empty")
}

func testReplaceSubscriberClearsOldRows(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue, tenant = "imsi-208930000000001", "t1"
	mustCreate(t, ctx, s, newSubscriber(ue, tenant))
	const other = "imsi-208930000000002"
	mustCreate(t, ctx, s, newSubscriber(other, tenant))

	sub := newSubscriber(ue, tenant)
	sub.AmData["subscribedUeAmbr"] = db.Document{fieldUplink: "3 Gbps", "downlink": "4 Gbps"}
	sub.SmData = []db.SmDataEntry{smEntry(2, sdA)}
	sub.FlowRules = []db.Document{flowRule(filterB, 2), flowRule("3.3.3.3/32", 3)}
	sub.QosFlows = nil
	sub.ChargingData = nil
	events, err := s.ReplaceSubscriber(ctx, sub)
	require.NoError(t, err)
	assert.Empty(t, events)

	data, err := s.GetSubscriber(ctx, key(ue))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{filterB, "3.3.3.3/32"}, stringsOf(data.FlowRules, fieldFilter),
		"old flow rules removed, new ones written")
	assert.Empty(t, data.QosFlows, "old QoS flows removed")
	assert.Empty(t, data.ChargingData, "old charging data removed")
	require.Len(t, data.SmData, 1, "smData replaced")
	assertNum(t, 2, path(data.SmData[0], "singleNssai", "sst"), "smData.singleNssai.sst")

	amData, err := s.GetAmData(ctx, key(ue))
	require.NoError(t, err)
	assert.Equal(t, "4 Gbps", path(amData, "subscribedUeAmbr", "downlink"), "amData replaced")
	assertKeyFields(t, amData, ue, testPlmn, tenant, "amData")

	// Replace with charging data again writes it.
	sub = newSubscriber(ue, tenant)
	events, err = s.ReplaceSubscriber(ctx, sub)
	require.NoError(t, err)
	assert.Empty(t, events, "no stored ratingGroup, no recharge")
	data, err = s.GetSubscriber(ctx, key(ue))
	require.NoError(t, err)
	assert.Len(t, data.ChargingData, 2)
	assert.Len(t, data.QosFlows, 1)
	assert.Len(t, data.FlowRules, 1)

	// The other subscriber is untouched.
	subscriberPresent(t, ctx, s, key(other))
}

func testPatchSubscriber(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue, tenant = "imsi-208930000000001", "t1"
	mustCreate(t, ctx, s, newSubscriber(ue, tenant))

	p := emptyPatch(ue, tenant)
	p.AmData["subscribedUeAmbr"] = db.Document{fieldUplink: "5 Gbps"}
	p.AmData["nssai"] = db.Document{"defaultSingleNssais": []interface{}{db.Document{"sst": 1, "sd": sdA}}}
	p.WebAuthenticationSubscription["sequenceNumber"] = "000000000001"
	p.AmPolicyData["subscCats"] = []interface{}{"free5gc", "patched"}
	p.SmData = []db.Document{{"singleNssai": db.Document{"sst": 3, "sd": sdB}}}
	require.NoError(t, s.PatchSubscriber(ctx, p))

	amData, err := s.GetAmData(ctx, key(ue))
	require.NoError(t, err)
	assertKeyFields(t, amData, ue, testPlmn, tenant, "amData")
	assert.Equal(t, "5 Gbps", path(amData, "subscribedUeAmbr", fieldUplink), "patched field")
	assert.Equal(t, "2 Gbps", path(amData, "subscribedUeAmbr", "downlink"), "merge keeps sibling field")
	assert.NotNil(t, amData["gpsis"], "merge keeps untouched field")
	assert.NotNil(t, amData["nssai"], "merge adds new field")

	data, err := s.GetSubscriber(ctx, key(ue))
	require.NoError(t, err)
	webAuth := data.WebAuthenticationSubscription
	assertKeyFields(t, webAuth, ue, "", tenant, "webAuth")
	assert.Equal(t, "000000000001", webAuth["sequenceNumber"])
	assert.Equal(t, "5G_AKA", webAuth["authenticationMethod"], "merge keeps untouched field")
	assert.Len(t, path(data.AmPolicyData, "subscCats"), 2, "amPolicyData patched")
	require.Len(t, data.SmData, 1, "smData replaced, not merged")
	assertKeyFields(t, data.SmData[0], ue, testPlmn, "", "smData")
	assertNum(t, 3, path(data.SmData[0], "singleNssai", "sst"), "smData.singleNssai.sst")
	assert.NotNil(t, data.SmfSelectionData["subscribedSnssaiInfos"], "smfSelectionData kept")
	assert.Len(t, data.FlowRules, 1, "flow rules untouched")
	assert.Len(t, data.QosFlows, 1, "QoS flows untouched")
	assert.Len(t, data.ChargingData, 2, "charging data untouched")

	// An empty smData list removes all smData.
	p = emptyPatch(ue, tenant)
	require.NoError(t, s.PatchSubscriber(ctx, p))
	data, err = s.GetSubscriber(ctx, key(ue))
	require.NoError(t, err)
	assert.Empty(t, data.SmData, "smData replaced by the empty set")

	// smPolicyData: merge-patch keeps stored S-NSSAI entries next to new ones,
	// ReplaceSmPolicyData writes the given map in place of the stored one.
	const snssaiB = "03112233"
	entryB := db.Document{snssaiB: db.Document{fieldSnssai: db.Document{"sst": 3, "sd": sdB}}}
	p = emptyPatch(ue, tenant)
	p.SmPolicyData = db.Document{"smPolicySnssaiData": entryB}
	require.NoError(t, s.PatchSubscriber(ctx, p))
	smPolicy, err := s.GetSmPolicyData(ctx, ue)
	require.NoError(t, err)
	assertKeyFields(t, smPolicy, ue, "", "", "smPolicyData")
	assert.NotNil(t, path(smPolicy, "smPolicySnssaiData", snssaiA), "merge keeps the stored entry")
	assert.NotNil(t, path(smPolicy, "smPolicySnssaiData", snssaiB), "merge adds the new entry")

	p = emptyPatch(ue, tenant)
	p.SmPolicyData = db.Document{"smPolicySnssaiData": entryB}
	p.ReplaceSmPolicyData = true
	require.NoError(t, s.PatchSubscriber(ctx, p))
	smPolicy, err = s.GetSmPolicyData(ctx, ue)
	require.NoError(t, err)
	assertKeyFields(t, smPolicy, ue, "", "", "smPolicyData")
	assert.Nil(t, path(smPolicy, "smPolicySnssaiData", snssaiA), "replace drops the old entry")
	assert.NotNil(t, path(smPolicy, "smPolicySnssaiData", snssaiB), "replace writes the new entry")
}

// testPatchMissingRecord: a patch doesn't skip a record that is not stored.
func testPatchMissingRecord(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue = "imsi-208930000000001"
	require.Error(t, s.PatchSubscriber(ctx, emptyPatch(ue, "t1")), "unknown subscriber")
	subscriberGone(t, ctx, s, key(ue))

	// Deleting the subscriber in one of its two PLMNs removes the records it has
	// once per UE, such as the authentication data.
	mustCreate(t, ctx, s, newSubscriber(ue, "t1"))
	second := newSubscriber(ue, "t1")
	second.ServingPlmnId = otherPlmn
	_, err := s.ReplaceSubscriber(ctx, second)
	require.NoError(t, err)
	require.NoError(t, s.DeleteSubscriber(ctx, key(ue), db.TenantScope{}))

	p := emptyPatch(ue, "t1")
	p.ServingPlmnId = otherPlmn
	require.Error(t, s.PatchSubscriber(ctx, p), "authentication data missing")
}

// testInputDocuments: writes accept nil documents and never modify the
// documents they are given.
func testInputDocuments(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue = "imsi-208930000000001"
	sub := newSubscriber(ue, "t1")
	sub.AuthenticationSubscription = nil
	sub.SmfSelectionData = nil
	smDoc := sub.SmData[0].Doc
	flow := sub.FlowRules[0]
	charging := sub.ChargingData[0].Doc
	require.NotPanics(t, func() { mustCreate(t, ctx, s, sub) })
	for what, doc := range map[string]db.Document{
		"webAuth": sub.WebAuthenticationSubscription, "amData": sub.AmData,
		"smData": smDoc, "flowRule": flow, "chargingData": charging,
	} {
		assert.NotContains(t, doc, "ueId", "CreateSubscriber modified the %s document", what)
	}
	assert.NotContains(t, sub.WebAuthenticationSubscription, fieldTenantId)

	patch := emptyPatch(ue, "t1")
	patch.AuthenticationSubscription = nil
	patch.SmPolicyData = nil
	require.NotPanics(t, func() { require.NoError(t, s.PatchSubscriber(ctx, patch)) })
	assert.Empty(t, patch.WebAuthenticationSubscription, "PatchSubscriber modified webAuth")
	_, err := s.GetWebAuthenticationSubscription(ctx, ue)
	require.NoError(t, err, "webAuth kept after patch")
	_, err = s.GetAmData(ctx, key(ue))
	require.NoError(t, err, "amData kept after patch")

	tenant := db.Document{fieldTenantId: "t-admin", fieldTenantName: adminName}
	admin := db.Document{"userId": "u-admin", "email": adminName, "encryptedPassword": "h"}
	require.NoError(t, s.EnsureAdmin(ctx, tenant, admin))
	assert.NotContains(t, admin, fieldTenantId, "EnsureAdmin modified the user document")
	stored, err := s.GetUserByEmail(ctx, adminName)
	require.NoError(t, err)
	assert.Equal(t, "t-admin", stored[fieldTenantId])
}

func testDeleteSubscriber(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue1, ue2 = "imsi-208930000000001", "imsi-208930000000002"
	mustCreate(t, ctx, s, withGpsi(newSubscriber(ue1, "t1"), "msisdn-0900000001"))
	mustCreate(t, ctx, s, withGpsi(newSubscriber(ue2, "t1"), "msisdn-0900000002"))

	require.NoError(t, s.DeleteSubscriber(ctx, key(ue1), db.TenantScope{}))
	subscriberGone(t, ctx, s, key(ue1))
	_, err := s.GetIdentityByGpsi(ctx, "msisdn-0900000001")
	requireNotFound(t, err, "identityData of the deleted subscriber")
	entries, err := s.ListSubscribers(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, ue2, entries[0].AmData["ueId"])

	subscriberPresent(t, ctx, s, key(ue2))
	_, err = s.GetIdentityByGpsi(ctx, "msisdn-0900000002")
	require.NoError(t, err, "identityData of the other subscriber kept")
}

func testDeleteSubscriberTenantScope(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue = "imsi-208930000000001"
	mustCreate(t, ctx, s, newSubscriber(ue, "t1"))

	// Another tenant's user cannot delete the tenant-scoped records.
	require.NoError(t, s.DeleteSubscriber(ctx, key(ue), db.TenantScope{TenantId: "t2"}))
	_, err := s.GetWebAuthenticationSubscription(ctx, ue)
	require.NoError(t, err, "webAuth of t1 kept after delete scoped to t2")
	_, err = s.GetAmData(ctx, key(ue))
	require.NoError(t, err, "amData of t1 kept after delete scoped to t2")
	_, err = s.GetAmDataByTenant(ctx, "t1", ue)
	require.NoError(t, err)

	// The owner can.
	require.NoError(t, s.DeleteSubscriber(ctx, key(ue), db.TenantScope{TenantId: "t1"}))
	subscriberGone(t, ctx, s, key(ue))
}

func testDeleteSubscribers(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue1, ue2, ue3 = "imsi-208930000000001", "imsi-208930000000002", "imsi-208930000000003"
	for _, ue := range []string{ue1, ue2, ue3} {
		mustCreate(t, ctx, s, withGpsi(newSubscriber(ue, "t1"), "msisdn-"+ue[len(ue)-10:]))
	}

	require.NoError(t, s.DeleteSubscribers(ctx, nil, db.TenantScope{}), "empty list")
	entries, err := s.ListSubscribers(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 3, "an empty list deletes nothing")

	require.NoError(t, s.DeleteSubscribers(ctx, []db.SubscriberKey{key(ue1), key(ue2)}, db.TenantScope{}))
	subscriberGone(t, ctx, s, key(ue1))
	subscriberGone(t, ctx, s, key(ue2))
	_, err = s.GetIdentityByGpsi(ctx, "msisdn-"+ue1[len(ue1)-10:])
	requireNotFound(t, err, "identityData of a deleted subscriber")

	subscriberPresent(t, ctx, s, key(ue3))
	_, err = s.GetIdentityByGpsi(ctx, "msisdn-"+ue3[len(ue3)-10:])
	require.NoError(t, err, "identityData of the remaining subscriber kept")
	entries, err = s.ListSubscribers(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, ue3, entries[0].AmData["ueId"])
}

func testDeleteSubscribersTenantScope(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const own, foreign = "imsi-208930000000001", "imsi-208930000000002"
	mustCreate(t, ctx, s, newSubscriber(own, "t1"))
	mustCreate(t, ctx, s, newSubscriber(foreign, "t2"))

	keys := []db.SubscriberKey{key(own), key(foreign)}
	require.NoError(t, s.DeleteSubscribers(ctx, keys, db.TenantScope{TenantId: "t1"}))

	subscriberGone(t, ctx, s, key(own))
	_, err := s.GetWebAuthenticationSubscription(ctx, foreign)
	require.NoError(t, err, "webAuth of t2 kept after delete scoped to t1")
	_, err = s.GetAmData(ctx, key(foreign))
	require.NoError(t, err, "amData of t2 kept after delete scoped to t1")
	amData, err := s.ListAmDataByTenant(ctx, "t2")
	require.NoError(t, err)
	assert.Len(t, amData, 1)
}

func testChargingData(
	t *testing.T, ctx context.Context, s db.WebconsoleDbOperation,
	assignRatingGroup func(t *testing.T, ctx context.Context, ueId, quota string, ratingGroup int32),
) {
	const ue1, ue2 = "imsi-208930000000001", "imsi-208930000000002"

	// A null ratingGroup counts as "no ratingGroup yet".
	nullRg := flowCharging(methodOnline, "8000", "3.3.3.3/32", 3)
	nullRg.Doc["ratingGroup"] = nil

	sub := newSubscriber(ue1, "t1")
	sub.ChargingData = []db.ChargingDataEntry{
		sliceCharging(methodOffline, "0", 0),
		flowCharging(methodOnline, "5000", filterA, 1),
		flowCharging(methodOnline, "7000", filterB, 2),
		nullRg,
	}
	mustCreate(t, ctx, s, sub)
	sub = newSubscriber(ue2, "t1")
	sub.ChargingData = []db.ChargingDataEntry{sliceCharging(methodOnline, "6000", 0)}
	mustCreate(t, ctx, s, sub)
	// PCF starts a session on the 7000 record.
	assignRatingGroup(t, ctx, ue1, "7000", 3)

	online, err := s.ListChargingData(ctx, methodOnline)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"5000", "7000", "8000", "6000"}, stringsOf(online, "quota"),
		"Online templates (ratingGroup missing or null), not the session copy")
	for _, d := range online {
		assert.Nil(t, d["ratingGroup"], "ListChargingData returns only records without ratingGroup")
	}
	offline, err := s.ListChargingData(ctx, methodOffline)
	require.NoError(t, err)
	require.Len(t, offline, 1)
	assertKeyFields(t, offline[0], ue1, testPlmn, "", "offline chargingData")

	got, err := s.GetChargingDataByRatingGroup(ctx, ue1, 3)
	require.NoError(t, err)
	assert.Equal(t, "7000", got["quota"])
	assertNum(t, 3, got["ratingGroup"], "ratingGroup")
	assertKeyFields(t, got, ue1, testPlmn, "", "chargingData")
	_, err = s.GetChargingDataByRatingGroup(ctx, ue1, 4)
	requireNotFound(t, err, "GetChargingDataByRatingGroup unknown ratingGroup")
	_, err = s.GetChargingDataByRatingGroup(ctx, ue2, 3)
	requireNotFound(t, err, "GetChargingDataByRatingGroup of another UE")
}

// testRechargeSessions: a new quota on an online template replaces the balance
// of the sessions charged from it, and only of those.
func testRechargeSessions(
	t *testing.T, ctx context.Context, s db.WebconsoleDbOperation,
	assignRatingGroup func(t *testing.T, ctx context.Context, ueId, quota string, ratingGroup int32),
) {
	const ue, other = "imsi-208930000000001", "imsi-208930000000002"
	write := func(op func(context.Context, *db.SubscriberWrite) ([]db.RechargeEvent, error),
		ueId string, charging ...db.ChargingDataEntry,
	) []db.RechargeEvent {
		t.Helper()
		sub := newSubscriber(ueId, "t1")
		sub.ChargingData = charging
		events, err := op(ctx, sub)
		require.NoError(t, err)
		data, err := s.GetSubscriber(ctx, key(ueId))
		require.NoError(t, err)
		require.Len(t, data.ChargingData, len(charging), "GetSubscriber returns the templates, not the session copies")
		return events
	}
	balance := func(ueId string, ratingGroup int64, want string) {
		t.Helper()
		got, err := s.GetChargingDataByRatingGroup(ctx, ueId, ratingGroup)
		require.NoError(t, err, "session copy %d kept", ratingGroup)
		assert.Equal(t, want, got["quota"], "balance of session %d", ratingGroup)
	}

	// Slice-level qosRef 0 as older webconsoles stored it: without qosRef.
	slice := sliceCharging(methodOnline, "1000", 0)
	delete(slice.Doc, fieldQosRef)
	require.Empty(t, write(s.CreateSubscriber, ue, slice,
		flowCharging(methodOnline, "2000", filterA, 1), flowCharging(methodOnline, "3000", filterB, 2)))
	require.Empty(t, write(s.CreateSubscriber, other, sliceCharging(methodOnline, "1000", 0)))
	assignRatingGroup(t, ctx, ue, "1000", 1)
	assignRatingGroup(t, ctx, ue, "2000", 2)
	assignRatingGroup(t, ctx, ue, "3000", 3)
	assignRatingGroup(t, ctx, other, "1000", 4)

	// Only the slice-level quota changes. The subscriber can be created again
	// because deleting it in another PLMN removed its authentication data.
	require.NoError(t, s.DeleteSubscriber(ctx, db.SubscriberKey{UeId: ue, ServingPlmnId: otherPlmn}, db.TenantScope{}))
	events := write(s.CreateSubscriber, ue, sliceCharging(methodOnline, "1500", 0),
		flowCharging(methodOnline, "2000", filterA, 1), flowCharging(methodOnline, "3000", filterB, 2))
	assert.Equal(t, []db.RechargeEvent{{UeId: ue, RatingGroup: 1}}, events)
	balance(ue, 1, "1500")
	balance(ue, 2, "2000")
	balance(ue, 3, "3000")

	// Flow A is removed, so the frontend renumbers flow B from qosRef 2 to 1.
	// The session of the removed flow keeps its balance.
	events = write(s.ReplaceSubscriber, ue, sliceCharging(methodOnline, "1500", 0),
		flowCharging(methodOnline, "3500", filterB, 1))
	assert.Equal(t, []db.RechargeEvent{{UeId: ue, RatingGroup: 3}}, events)
	balance(ue, 1, "1500")
	balance(ue, 2, "2000")
	balance(ue, 3, "3500")

	// Offline charging has no balance to replace.
	assert.Empty(t, write(s.ReplaceSubscriber, ue, sliceCharging(methodOffline, "0", 0)))
	balance(ue, 1, "1500")
	balance(other, 4, "1000")
}

// testDeleteKeepsSessionCopies: deleting a subscriber right after
// deregistration must not remove the records SMF and CHF still need for final
// charging.
func testDeleteKeepsSessionCopies(
	t *testing.T, ctx context.Context, s db.WebconsoleDbOperation,
	assignRatingGroup func(t *testing.T, ctx context.Context, ueId, quota string, ratingGroup int32),
) {
	const ue1, ue2 = "imsi-208930000000001", "imsi-208930000000002"
	for _, ue := range []string{ue1, ue2} {
		mustCreate(t, ctx, s, newSubscriber(ue, "t1"))
		assignRatingGroup(t, ctx, ue, "5000", 7)
	}
	require.NoError(t, s.DeleteSubscriber(ctx, key(ue1), db.TenantScope{}))
	require.NoError(t, s.DeleteSubscribers(ctx, []db.SubscriberKey{key(ue2)}, db.TenantScope{}))
	for _, ue := range []string{ue1, ue2} {
		subscriberGone(t, ctx, s, key(ue))
		_, err := s.GetChargingDataByRatingGroup(ctx, ue, 7)
		assert.NoError(t, err, "session copy of %s left to PCF", ue)
	}
	templates, err := s.ListChargingData(ctx, methodOnline)
	require.NoError(t, err)
	assert.Empty(t, templates, "templates deleted")
}

func testFindStaticIpCollision(t *testing.T, ctx context.Context, s db.WebconsoleDbOperation) {
	const ue1, ue2, ue3 = "imsi-208930000000001", "imsi-208930000000002", "imsi-208930000000003"

	emptySd := smEntry(1, "")
	emptySd.Doc["singleNssai"] = db.Document{"sst": 1, "sd": ""}

	sub := newSubscriber(ue1, "t1")
	sub.SmData = []db.SmDataEntry{smEntry(1, sdA), smEntry(1, "")}
	mustCreate(t, ctx, s, sub)
	sub = newSubscriber(ue2, "t1")
	sub.SmData = []db.SmDataEntry{smEntry(1, sdA), emptySd, smEntry(2, sdA)}
	mustCreate(t, ctx, s, sub)
	sub = newSubscriber(ue3, "t1")
	sub.SmData = []db.SmDataEntry{smEntry(1, ""), smEntry(1, sdB)}
	mustCreate(t, ctx, s, sub)

	find := func(q db.StaticIpQuery) []string {
		t.Helper()
		docs, err := s.FindStaticIpCollision(ctx, q)
		require.NoError(t, err, "FindStaticIpCollision %+v", q)
		for _, d := range docs {
			assert.NotEqual(t, q.ExcludeUeId, d["ueId"], "excluded UE returned")
			assertNum(t, float64(q.Sst), path(d, "singleNssai", "sst"), "sst")
		}
		return stringsOf(docs, "ueId")
	}

	assert.ElementsMatch(t, []string{ue2}, find(db.StaticIpQuery{ExcludeUeId: ue1, Sst: 1, Sd: sdA}),
		"same sst+sd, own records excluded")
	assert.ElementsMatch(t, []string{ue1}, find(db.StaticIpQuery{ExcludeUeId: ue2, Sst: 1, Sd: sdA}))
	assert.ElementsMatch(t, []string{ue1, ue2}, find(db.StaticIpQuery{ExcludeUeId: ue3, Sst: 1, Sd: sdA}))
	assert.ElementsMatch(t, []string{ue3}, find(db.StaticIpQuery{ExcludeUeId: ue1, Sst: 1, Sd: sdB}))
	assert.ElementsMatch(t, []string{ue2, ue3}, find(db.StaticIpQuery{ExcludeUeId: ue1, Sst: 1}),
		"no sd: matches missing and empty sd")
	assert.ElementsMatch(t, []string{ue1, ue3}, find(db.StaticIpQuery{ExcludeUeId: ue2, Sst: 1}))
	assert.ElementsMatch(t, []string{ue2}, find(db.StaticIpQuery{ExcludeUeId: ue1, Sst: 2, Sd: sdA}),
		"other sst")
	assert.Empty(t, find(db.StaticIpQuery{ExcludeUeId: ue1, Sst: 2}), "sst 2 without sd")
	assert.Empty(t, find(db.StaticIpQuery{ExcludeUeId: ue1, Sst: 3, Sd: sdA}), "unknown sst")
}
