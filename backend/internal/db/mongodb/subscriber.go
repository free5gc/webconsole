package mongodb

import (
	"context"
	"errors"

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

// templateFilter matches the charging templates webconsole provisioned: records
// without ratingGroup. The others are PCF's session copies, which must stay
// until final charging settlement completes.
func templateFilter(filter bson.M) bson.M {
	return withFields(filter, bson.M{fieldRatingGroup: nil})
}

// qosRefCondition matches qosRef. Older templates omit qosRef when it is zero.
func qosRefCondition(qosRef int) interface{} {
	if qosRef == 0 {
		return bson.M{"$in": bson.A{nil, 0}}
	}
	return qosRef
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
	if s.ChargingData, err = getMany(collChargingData, templateFilter(byKey)); err != nil {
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
	return getOne(collIdentityData, bson.M{fieldGpsi: gpsi})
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

func (m *webconsoleMongo) CreateSubscriber(
	ctx context.Context, sub *db.SubscriberWrite,
) ([]db.RechargeEvent, error) {
	_, err := getOne(collWebAuthSubs, ueFilter(sub.UeId))
	if err == nil {
		return nil, db.ErrAlreadyExists
	}
	if !errors.Is(err, db.ErrNotFound) {
		return nil, err
	}
	if err = checkGpsi(sub); err != nil {
		return nil, err
	}
	ec := &errorCollector{}
	ec.add(putGpsi(sub))
	previous, err := getMany(collChargingData, templateFilter(keyFilter(sub.SubscriberKey)))
	ec.add(err)
	events := m.writeSubscriber(ctx, sub, previous, ec)
	return events, ec.err()
}

func (m *webconsoleMongo) ReplaceSubscriber(
	ctx context.Context, sub *db.SubscriberWrite,
) ([]db.RechargeEvent, error) {
	if err := checkGpsi(sub); err != nil {
		return nil, err
	}
	ec := &errorCollector{}
	ec.add(putGpsi(sub))
	byKey := keyFilter(sub.SubscriberKey)
	previous, err := getMany(collChargingData, templateFilter(byKey))
	ec.add(err)
	ec.add(mongoapi.RestfulAPIDeleteMany(collFlowRule, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collQosFlow, byKey))
	ec.add(mongoapi.RestfulAPIDeleteMany(collChargingData, templateFilter(byKey)))
	events := m.writeSubscriber(ctx, sub, previous, ec)
	return events, ec.err()
}

// checkGpsi returns db.ErrGpsiInUse when the GPSI is mapped to another UE.
func checkGpsi(sub *db.SubscriberWrite) error {
	if !sub.HasUniqueGpsi() {
		return nil
	}
	identity, err := getOneOrNil(collIdentityData, bson.M{fieldGpsi: sub.Gpsi})
	if err != nil {
		return err
	}
	if identity != nil && identity[fieldUeId] != sub.UeId {
		return db.ErrGpsiInUse
	}
	return nil
}

// putGpsi maps the GPSI to the UE. It is written first, right after checkGpsi,
// to keep the time in which another UE can take the same GPSI short.
func putGpsi(sub *db.SubscriberWrite) error {
	byUe := ueFilter(sub.UeId)
	if sub.Gpsi == "" {
		return mongoapi.RestfulAPIDeleteOne(collIdentityData, byUe)
	}
	_, err := mongoapi.RestfulAPIPutOne(collIdentityData, byUe, withFields(byUe, bson.M{fieldGpsi: sub.Gpsi}))
	return err
}

// writeSubscriber is the "post" / "put" branch of the former WebUI.dbOperation,
// in the same order and with the same filters. previous holds the charging
// templates stored before the write.
func (m *webconsoleMongo) writeSubscriber(
	ctx context.Context, sub *db.SubscriberWrite, previous []db.Document, ec *errorCollector,
) []db.RechargeEvent {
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

	stored := make([]db.ChargingDataEntry, 0, len(sub.ChargingData))
	for _, cd := range sub.ChargingData {
		if err = writeChargingTemplate(sub.SubscriberKey, cd); err != nil {
			ec.add(err)
			continue
		}
		stored = append(stored, cd)
	}
	events := m.rechargeSessions(ctx, sub.SubscriberKey, db.OnlineQuotaChanges(previous, stored), ec)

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

// writeChargingTemplate upserts the template of one charging entry. Session
// copies (records with a ratingGroup) are never matched.
func writeChargingTemplate(k db.SubscriberKey, cd db.ChargingDataEntry) error {
	doc := withFields(cd.Doc, keyFilter(k))
	dnn, flowFilter := cd.Dnn, cd.Filter
	if dnn == "" || flowFilter == "" {
		// Slice-level charging applies without a DNN or flow filter.
		dnn, flowFilter = "", ""
		doc[fieldDnn], doc[fieldFilter] = "", ""
	}
	filter := templateFilter(keyFilter(k))
	filter[fieldSnssai] = cd.Snssai
	filter[fieldDnn] = dnn
	filter[fieldFilter] = flowFilter
	filter[fieldQosRef] = qosRefCondition(cd.QosRef)
	_, err := mongoapi.RestfulAPIPutOne(collChargingData, filter, doc)
	return err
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
	ec.add(mongoapi.RestfulAPIDeleteMany(collChargingData, templateFilter(byKey)))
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
	ec.add(mongoapi.RestfulAPIDeleteMany(collChargingData, templateFilter(byKey)))
	ec.add(mongoapi.RestfulAPIDeleteMany(collIdentityData, byUe))
	return ec.err()
}
