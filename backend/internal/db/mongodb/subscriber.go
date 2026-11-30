package mongodb

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/bson"

	"github.com/free5gc/util/mongoapi"
	"github.com/free5gc/webconsole/backend/internal/db"
)

func ueFilter(ueId string) bson.M {
	return bson.M{fieldUeId: ueId}
}

func keyFilter(k db.SubscriberKey) bson.M {
	return bson.M{fieldUeId: k.UeId, fieldServingPlmnId: k.ServingPlmnId}
}

// withFields returns a shallow copy of doc (which may be nil) with fields set,
// so a caller's document is never modified.
func withFields(doc db.Document, fields bson.M) db.Document {
	out := make(db.Document, len(doc)+len(fields))
	for k, v := range doc {
		out[k] = v
	}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

// withTenant returns filter plus tenantId, unless tenantId is empty.
func withTenant(filter bson.M, tenantId string) bson.M {
	if tenantId == "" {
		return filter
	}
	return withFields(filter, bson.M{fieldTenantId: tenantId})
}

// scoped adds tenantId to filter when scope is restricted.
func scoped(filter bson.M, scope db.TenantScope) bson.M {
	if scope.TenantId == "" {
		return filter
	}
	out := bson.M{}
	for k, v := range filter {
		out[k] = v
	}
	out[fieldTenantId] = scope.TenantId
	return out
}

// errorCollector keeps every failure of a method that carries on after a
// failed write; the caller gets them joined and logs them.
type errorCollector struct {
	errs []error
}

func (e *errorCollector) add(err error) {
	if err != nil {
		e.errs = append(e.errs, err)
	}
}

func (e *errorCollector) err() error {
	return errors.Join(e.errs...)
}

// ---------------------------------------------------------------- read

func (m *webconsoleMongo) ListSubscribers(_ context.Context) ([]db.SubscriberListEntry, error) {
	amDataList, err := getMany(collAmData, bson.M{})
	if err != nil {
		return nil, err
	}
	out := make([]db.SubscriberListEntry, 0, len(amDataList))
	for _, amData := range amDataList {
		webAuth, getErr := getOneOrNil(collWebAuthSubs, bson.M{fieldUeId: amData[fieldUeId]})
		if getErr != nil {
			return nil, getErr
		}
		out = append(out, db.SubscriberListEntry{AmData: amData, WebAuthenticationSubscription: webAuth})
	}
	return out, nil
}

func (m *webconsoleMongo) GetSubscriber(_ context.Context, key db.SubscriberKey) (*db.SubscriberData, error) {
	byUe := ueFilter(key.UeId)
	byKey := keyFilter(key)
	var (
		s   db.SubscriberData
		err error
	)
	if s.WebAuthenticationSubscription, err = getOneOrNil(collWebAuthSubs, byUe); err != nil {
		return nil, err
	}
	if s.SmData, err = getMany(collSmData, byKey); err != nil {
		return nil, err
	}
	if s.SmfSelectionData, err = getOneOrNil(collSmfSelData, byKey); err != nil {
		return nil, err
	}
	if s.AmPolicyData, err = getOneOrNil(collAmPolicy, byUe); err != nil {
		return nil, err
	}
	if s.SmPolicyData, err = getOneOrNil(collSmPolicy, byUe); err != nil {
		return nil, err
	}
	if s.FlowRules, err = getMany(collFlowRule, byKey); err != nil {
		return nil, err
	}
	if s.QosFlows, err = getMany(collQosFlow, byKey); err != nil {
		return nil, err
	}
	if s.ChargingData, err = getMany(collChargingData, byKey); err != nil {
		return nil, err
	}
	return &s, nil
}

func (m *webconsoleMongo) GetWebAuthenticationSubscription(_ context.Context, ueId string) (db.Document, error) {
	return getOne(collWebAuthSubs, ueFilter(ueId))
}

func (m *webconsoleMongo) GetSmPolicyData(_ context.Context, ueId string) (db.Document, error) {
	return getOne(collSmPolicy, ueFilter(ueId))
}

func (m *webconsoleMongo) GetAmData(_ context.Context, key db.SubscriberKey) (db.Document, error) {
	return getOne(collAmData, keyFilter(key))
}

func (m *webconsoleMongo) GetAmDataByTenant(_ context.Context, tenantId, ueId string) (db.Document, error) {
	return getOne(collAmData, bson.M{fieldTenantId: tenantId, fieldUeId: ueId})
}

func (m *webconsoleMongo) ListAmDataByTenant(_ context.Context, tenantId string) ([]db.Document, error) {
	return getMany(collAmData, bson.M{fieldTenantId: tenantId})
}

func (m *webconsoleMongo) GetIdentityByGpsi(_ context.Context, gpsi string) (db.Document, error) {
	return getOne(collIdentityData, bson.M{"gpsi": gpsi})
}

func (m *webconsoleMongo) PutIdentityData(_ context.Context, ueId, gpsi string) error {
	_, err := mongoapi.RestfulAPIPutOne(collIdentityData, ueFilter(ueId), bson.M{fieldUeId: ueId, "gpsi": gpsi})
	return err
}

func (m *webconsoleMongo) DeleteIdentityData(_ context.Context, ueId string) error {
	return mongoapi.RestfulAPIDeleteOne(collIdentityData, ueFilter(ueId))
}

func (m *webconsoleMongo) FindStaticIpCollision(_ context.Context, q db.StaticIpQuery) ([]db.Document, error) {
	const sdField = "singleNssai.sd"
	filter := bson.M{
		"singleNssai.sst": q.Sst,
		fieldUeId:         bson.D{{Key: "$ne", Value: q.ExcludeUeId}}, // not this UE
	}
	if q.Sd != "" {
		filter[sdField] = q.Sd
	} else {
		filter["$or"] = bson.A{
			bson.M{sdField: bson.M{"$exists": false}},
			bson.M{sdField: ""},
		}
	}
	return getMany(collSmData, filter)
}

// ---------------------------------------------------------------- write

func (m *webconsoleMongo) CreateSubscriber(_ context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
	ec := &errorCollector{}
	events := writeSubscriber(sub, ec)
	return events, ec.err()
}

func (m *webconsoleMongo) ReplaceSubscriber(_ context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
	ec := &errorCollector{}
	byKey := keyFilter(sub.SubscriberKey)
	ec.add(mongoapi.RestfulAPIDeleteMany(collFlowRule, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collQosFlow, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collChargingData, byKey))
	events := writeSubscriber(sub, ec)
	return events, ec.err()
}

// writeSubscriber is the "post" / "put" branch of the former WebUI.dbOperation,
// in the same order and with the same filters.
func writeSubscriber(sub *db.SubscriberWrite, ec *errorCollector) []db.RechargeEvent {
	ueId, plmn := sub.UeId, sub.ServingPlmnId
	byUe := ueFilter(ueId)
	byKey := keyFilter(sub.SubscriberKey)

	webAuth := withFields(sub.WebAuthenticationSubscription, withTenant(byUe, sub.TenantId))
	auth := withFields(sub.AuthenticationSubscription, withTenant(byUe, sub.TenantId))
	amData := withFields(sub.AmData, withTenant(byKey, sub.TenantId))

	// Replace all smData with the new set.
	var err error
	ec.add(mongoapi.RestfulAPIDeleteMany(collSmData, byKey))
	for _, sm := range sub.SmData {
		filter := bson.M{fieldUeId: ueId, fieldServingPlmnId: plmn, fieldSnssai: sm.SingleNssai}
		_, err = mongoapi.RestfulAPIPutOne(collSmData, filter, withFields(sm.Doc, byKey))
		ec.add(err)
	}

	smfSel := withFields(sub.SmfSelectionData, byKey)
	amPolicy := withFields(sub.AmPolicyData, byUe)
	smPolicy := withFields(sub.SmPolicyData, byUe)

	if len(sub.FlowRules) > 0 {
		docs := make([]interface{}, 0, len(sub.FlowRules))
		for _, d := range sub.FlowRules {
			docs = append(docs, withFields(d, byKey))
		}
		ec.add(mongoapi.RestfulAPIPostMany(collFlowRule, byKey, docs))
	}
	if len(sub.QosFlows) > 0 {
		docs := make([]interface{}, 0, len(sub.QosFlows))
		for _, d := range sub.QosFlows {
			docs = append(docs, withFields(d, byKey))
		}
		ec.add(mongoapi.RestfulAPIPostMany(collQosFlow, byKey, docs))
	}

	var events []db.RechargeEvent
	for _, cd := range sub.ChargingData {
		if ev := writeChargingData(sub.SubscriberKey, cd, ec); ev != nil {
			events = append(events, *ev)
		}
	}

	_, err = mongoapi.RestfulAPIPutOne(collWebAuthSubs, byUe, webAuth)
	ec.add(err)
	_, err = mongoapi.RestfulAPIPutOne(collAuthSubs, byUe, auth)
	ec.add(err)
	_, err = mongoapi.RestfulAPIPutOne(collAmData, byKey, amData)
	ec.add(err)
	_, err = mongoapi.RestfulAPIPutOne(collSmfSelData, byKey, smfSel)
	ec.add(err)
	_, err = mongoapi.RestfulAPIPutOne(collAmPolicy, byUe, amPolicy)
	ec.add(err)
	_, err = mongoapi.RestfulAPIPutOne(collSmPolicy, byUe, smPolicy)
	ec.add(err)
	return events
}

// writeChargingData upserts one charging record, keeping the ratingGroup that
// PCF may already have assigned. It returns a RechargeEvent when that record
// had a ratingGroup, its quota changed and the new record was stored.
func writeChargingData(k db.SubscriberKey, cd db.ChargingDataEntry, ec *errorCollector) *db.RechargeEvent {
	doc := withFields(cd.Doc, nil)
	var filter bson.M
	if cd.Dnn != "" && cd.Filter != "" {
		// Flow-level charging
		filter = bson.M{
			fieldUeId: k.UeId, fieldServingPlmnId: k.ServingPlmnId,
			fieldSnssai: cd.Snssai,
			"dnn":       cd.Dnn,
			"qosRef":    cd.QosRef,
			"filter":    cd.Filter,
		}
	} else {
		// Slice-level charging
		filter = bson.M{
			fieldUeId: k.UeId, fieldServingPlmnId: k.ServingPlmnId,
			fieldSnssai: cd.Snssai,
			"qosRef":    cd.QosRef,
			"dnn":       "",
			"filter":    "",
		}
		doc["dnn"] = ""
		doc["filter"] = ""
	}

	prev, err := mongoapi.RestfulAPIGetOne(collChargingData, filter)
	ec.add(err)

	var event *db.RechargeEvent
	if ratingGroup := prev["ratingGroup"]; ratingGroup != nil {
		rg, ok := ratingGroup.(int32)
		if !ok {
			// Same type PCF writes; anything else was a panic before.
			panic(fmt.Sprintf("chargingData ratingGroup has type %T, want int32", ratingGroup))
		}
		doc["ratingGroup"] = rg
		prevQuota, _ := prev["quota"].(string)
		if prevQuota != cd.Quota {
			event = &db.RechargeEvent{UeId: k.UeId, RatingGroup: rg}
		}
	}

	doc[fieldUeId] = k.UeId
	doc[fieldServingPlmnId] = k.ServingPlmnId
	_, err = mongoapi.RestfulAPIPutOne(collChargingData, filter, doc)
	ec.add(err)
	if err != nil {
		// The new quota is not stored; CHF must not be told to re-read it.
		return nil
	}
	return event
}

func (m *webconsoleMongo) PatchSubscriber(_ context.Context, p *db.SubscriberPatch) error {
	byUe := ueFilter(p.UeId)
	byKey := keyFilter(p.SubscriberKey)

	smData := make([]interface{}, 0, len(p.SmData))
	for _, d := range p.SmData {
		smData = append(smData, withFields(d, byKey))
	}

	// Replace all smData with the new set.
	if err := mongoapi.RestfulAPIDeleteMany(collSmData, byKey); err != nil {
		return err
	}
	if len(smData) > 0 {
		if err := mongoapi.RestfulAPIPostMany(collSmData, byKey, smData); err != nil {
			return err
		}
	}

	steps := []struct {
		coll   string
		filter bson.M
		doc    db.Document
	}{
		{collWebAuthSubs, byUe, withFields(p.WebAuthenticationSubscription, withTenant(byUe, p.TenantId))},
		{collAuthSubs, byUe, withFields(p.AuthenticationSubscription, withTenant(byUe, p.TenantId))},
		{collAmData, byKey, withFields(p.AmData, withTenant(byKey, p.TenantId))},
		{collSmfSelData, byKey, withFields(p.SmfSelectionData, byKey)},
		{collAmPolicy, byUe, withFields(p.AmPolicyData, byUe)},
	}
	for _, s := range steps {
		if err := mongoapi.RestfulAPIMergePatch(s.coll, s.filter, s.doc); err != nil {
			return err
		}
	}
	smPolicy := withFields(p.SmPolicyData, byUe)
	if p.ReplaceSmPolicyData {
		// Set the complete, merged policy map atomically to remove old aliases.
		_, err := mongoapi.RestfulAPIPutOne(collSmPolicy, byUe, smPolicy)
		return err
	}
	return mongoapi.RestfulAPIMergePatch(collSmPolicy, byUe, smPolicy)
}

// ---------------------------------------------------------------- delete

// DeleteSubscriber is the single-subscriber "delete" branch of the former
// WebUI.dbOperation: every collection is attempted even if one fails.
func (m *webconsoleMongo) DeleteSubscriber(_ context.Context, key db.SubscriberKey, scope db.TenantScope) error {
	ec := &errorCollector{}
	byUe := ueFilter(key.UeId)
	byKey := keyFilter(key)

	ec.add(mongoapi.RestfulAPIDeleteOne(collAuthSubs, scoped(byUe, scope)))
	ec.add(mongoapi.RestfulAPIDeleteOne(collWebAuthSubs, scoped(byUe, scope)))
	ec.add(mongoapi.RestfulAPIDeleteOne(collAmData, scoped(byKey, scope)))
	ec.add(mongoapi.RestfulAPIDeleteMany(collSmData, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collFlowRule, byKey))
	ec.add(mongoapi.RestfulAPIDeleteOne(collSmfSelData, byKey))
	ec.add(mongoapi.RestfulAPIDeleteOne(collAmPolicy, byUe))
	ec.add(mongoapi.RestfulAPIDeleteOne(collSmPolicy, byUe))
	ec.add(mongoapi.RestfulAPIDeleteMany(collQosFlow, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collChargingData, byKey))
	ec.add(mongoapi.RestfulAPIDeleteOne(collIdentityData, byUe))
	return ec.err()
}

// DeleteSubscribers is the multi-subscriber branch: one $or query per collection.
func (m *webconsoleMongo) DeleteSubscribers(_ context.Context, keys []db.SubscriberKey, scope db.TenantScope) error {
	if len(keys) == 0 {
		return nil
	}
	ec := &errorCollector{}
	byUeConds, byKeyConds := []bson.M{}, []bson.M{}
	for _, k := range keys {
		byUeConds = append(byUeConds, ueFilter(k.UeId))
		byKeyConds = append(byKeyConds, keyFilter(k))
	}
	byUe := bson.M{"$or": byUeConds}
	byKey := bson.M{"$or": byKeyConds}

	ec.add(mongoapi.RestfulAPIDeleteMany(collAuthSubs, scoped(byUe, scope)))
	ec.add(mongoapi.RestfulAPIDeleteMany(collWebAuthSubs, scoped(byUe, scope)))
	ec.add(mongoapi.RestfulAPIDeleteMany(collAmData, scoped(byKey, scope)))
	ec.add(mongoapi.RestfulAPIDeleteMany(collSmData, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collFlowRule, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collSmfSelData, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collAmPolicy, byUe))
	ec.add(mongoapi.RestfulAPIDeleteMany(collSmPolicy, byUe))
	ec.add(mongoapi.RestfulAPIDeleteMany(collQosFlow, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collChargingData, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collIdentityData, byUe))
	return ec.err()
}
