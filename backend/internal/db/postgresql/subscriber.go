package postgresql

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/free5gc/webconsole/backend/internal/db"
)

// Field names written into the documents.
const (
	fieldUeId          = "ueId"
	fieldServingPlmnId = "servingPlmnId"
	fieldTenantId      = "tenantId"
	fieldRatingGroup   = "ratingGroup"
	fieldDnn           = "dnn"
	fieldFilter        = "filter"
	fieldGpsi          = "gpsi"
)

// storeTimeout limits storeSubscriber, which the client can't cancel.
const storeTimeout = 10 * time.Second

// Conditions on UDR's tables and webconsole_web_authentication, which have
// generated ue_id / serving_plmn_id columns.
const (
	byUe          = "ue_id = $1"
	byKey         = "ue_id = $1 AND serving_plmn_id = $2"
	byUeTenant    = byUe + " AND doc ->> 'tenantId' = $2"
	byKeyTenant   = byKey + " AND doc ->> 'tenantId' = $3"
	byUes         = "ue_id = ANY($1)"
	byKeys        = "(ue_id, serving_plmn_id) IN (SELECT * FROM unnest($1::text[], $2::text[]))"
	byUesTenant   = byUes + " AND doc ->> 'tenantId' = $2"
	byKeysTenant  = byKeys + " AND doc ->> 'tenantId' = $3"
	webAuthTenant = byUe + " AND tenant_id = $2"
	webAuthsScope = byUes + " AND tenant_id = $2"
	byGpsi        = "gpsi = $1"
)

// Conditions on the policy tables shared with PCF and CHF, which have no
// generated columns. A charging record without ratingGroup is the template
// webconsole writes; PCF copies it with a ratingGroup when a session starts,
// and CHF debits the copy's quota. Webconsole writes and deletes templates only;
// on a copy it changes nothing but the quota (rechargeSessions).
const (
	owner      = "doc ->> 'ueId' = $1 AND doc ->> 'servingPlmnId' = $2"
	owners     = "(doc ->> 'ueId', doc ->> 'servingPlmnId') IN (SELECT * FROM unnest($1::text[], $2::text[]))"
	isTemplate = " AND doc ->> 'ratingGroup' IS NULL"
	// templateKey is the key MongoDB's chargingData upsert uses, except that a
	// missing qosRef matches qosRef 0, as in PCF's template lookup: webconsole's
	// model omits qosRef 0 (slice-level charging), and MongoDB's {qosRef: 0}
	// filter never matches such a record, so writing it again adds a copy.
	templateKey = owner + " AND doc ->> 'snssai' = $3 AND doc ->> 'dnn' = $4" +
		" AND (doc -> 'qosRef' = to_jsonb($5::integer) OR ($5::integer = 0 AND doc -> 'qosRef' IS NULL))" +
		" AND doc ->> 'filter' = $6" + isTemplate
	// sessionKey matches the copies PCF made of a template.
	sessionKey = owner + " AND doc ->> 'snssai' = $3 AND doc ->> 'dnn' = $4 AND doc ->> 'filter' = $5" +
		" AND doc ->> 'ratingGroup' IS NOT NULL"
)

func ueFields(ueId, tenantId string) db.Document {
	f := db.Document{fieldUeId: ueId}
	if tenantId != "" {
		f[fieldTenantId] = tenantId
	}
	return f
}

func keyFields(k db.SubscriberKey, tenantId string) db.Document {
	f := ueFields(k.UeId, tenantId)
	f[fieldServingPlmnId] = k.ServingPlmnId
	return f
}

// lockUes serializes the writes and deletes of these UEs, even before any of
// their rows exists. Every method that writes or deletes several tables of a
// subscriber takes it first, so the order in which it then locks rows does not
// matter. The lock is per UE, not per (UE, PLMN): web authentication,
// authentication, policy and identity data are per UE. The UEs are locked in
// sorted order, so two calls that lock several UEs cannot deadlock.
func lockUes(ctx context.Context, tx pgx.Tx, ueIds ...string) error {
	sorted := slices.Clone(ueIds)
	slices.Sort(sorted)
	for _, ue := range slices.Compact(sorted) {
		if err := lockKey(ctx, tx, "webconsole subscriber", ue); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- read

// ListSubscribers reads every amData record and its web authentication in
// one query (MongoDB needs one query per subscriber).
func (p *webconsolePg) ListSubscribers(ctx context.Context) ([]db.SubscriberListEntry, error) {
	rows, err := p.pool.Query(ctx, "SELECT a.doc - '_id', w.doc - '_id' FROM "+p.udr.amData+" a"+
		" LEFT JOIN LATERAL (SELECT doc FROM "+tableWebAuth+" WHERE ue_id = a.ue_id ORDER BY id LIMIT 1) w ON true"+
		" ORDER BY a.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []db.SubscriberListEntry{}
	for rows.Next() {
		var amData, webAuth []byte
		if err = rows.Scan(&amData, &webAuth); err != nil {
			return nil, err
		}
		var entry db.SubscriberListEntry
		if entry.AmData, err = decode(amData); err != nil {
			return nil, err
		}
		if entry.WebAuthenticationSubscription, err = decode(webAuth); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

// GetSubscriber reads every record from one snapshot, so a concurrent replace
// is seen either completely or not at all.
func (p *webconsolePg) GetSubscriber(ctx context.Context, key db.SubscriberKey) (*db.SubscriberData, error) {
	var s db.SubscriberData
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, p.pool, opts, func(tx pgx.Tx) error {
		ue, plmn := key.UeId, key.ServingPlmnId
		var err error
		if s.WebAuthenticationSubscription, err = getOneOrNil(ctx, tx, tableWebAuth, byUe, ue); err != nil {
			return err
		}
		if s.SmData, err = list(ctx, tx, p.udr.smData, byKey, ue, plmn); err != nil {
			return err
		}
		if s.SmfSelectionData, err = getOneOrNil(ctx, tx, p.udr.smfSel, byKey, ue, plmn); err != nil {
			return err
		}
		if s.AmPolicyData, err = getOneOrNil(ctx, tx, p.udr.amPolicy, byUe, ue); err != nil {
			return err
		}
		if s.SmPolicyData, err = getOneOrNil(ctx, tx, p.udr.smPolicy, byUe, ue); err != nil {
			return err
		}
		if s.FlowRules, err = list(ctx, tx, tableFlowRule, owner, ue, plmn); err != nil {
			return err
		}
		if s.QosFlows, err = list(ctx, tx, tableQosFlow, owner, ue, plmn); err != nil {
			return err
		}
		s.ChargingData, err = list(ctx, tx, tableCharging, owner+isTemplate, ue, plmn)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (p *webconsolePg) GetWebAuthenticationSubscription(ctx context.Context, ueId string) (db.Document, error) {
	return getOne(ctx, p.pool, tableWebAuth, byUe, ueId)
}

func (p *webconsolePg) GetSmPolicyData(ctx context.Context, ueId string) (db.Document, error) {
	return getOne(ctx, p.pool, p.udr.smPolicy, byUe, ueId)
}

func (p *webconsolePg) GetAmData(ctx context.Context, key db.SubscriberKey) (db.Document, error) {
	return getOne(ctx, p.pool, p.udr.amData, byKey, key.UeId, key.ServingPlmnId)
}

func (p *webconsolePg) GetAmDataByTenant(ctx context.Context, tenantId, ueId string) (db.Document, error) {
	return getOne(ctx, p.pool, p.udr.amData, byUeTenant, ueId, tenantId)
}

func (p *webconsolePg) ListAmDataByTenant(ctx context.Context, tenantId string) ([]db.Document, error) {
	return list(ctx, p.pool, p.udr.amData, "doc ->> 'tenantId' = $1", tenantId)
}

func (p *webconsolePg) GetIdentityByGpsi(ctx context.Context, gpsi string) (db.Document, error) {
	return getOne(ctx, p.pool, p.udr.identity, byGpsi, gpsi)
}

func (p *webconsolePg) FindStaticIpCollision(ctx context.Context, q db.StaticIpQuery) ([]db.Document, error) {
	where := "snssai_sst = to_jsonb($1::integer) AND ue_id IS DISTINCT FROM $2"
	args := []any{q.Sst, q.ExcludeUeId}
	if q.Sd != "" {
		where += " AND snssai_sd = $3"
		args = append(args, q.Sd)
	} else {
		where += " AND (snssai_sd IS NULL OR snssai_sd = '')"
	}
	return list(ctx, p.pool, p.udr.smData, where, args...)
}

// ---------------------------------------------------------------- write

// CreateSubscriber stores the subscriber in one transaction.
func (p *webconsolePg) CreateSubscriber(ctx context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
	return p.storeSubscriber(ctx, sub, false)
}

// ReplaceSubscriber removes the flow rules, QoS flows and charging templates
// of the subscriber, then writes it like CreateSubscriber, in one transaction.
func (p *webconsolePg) ReplaceSubscriber(ctx context.Context, sub *db.SubscriberWrite) ([]db.RechargeEvent, error) {
	return p.storeSubscriber(ctx, sub, true)
}

func (p *webconsolePg) storeSubscriber(
	ctx context.Context, sub *db.SubscriberWrite, replace bool,
) ([]db.RechargeEvent, error) {
	// A client that disconnects during the commit must not make the caller miss
	// the events of a subscriber that was stored.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	var events []db.RechargeEvent
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockUes(ctx, tx, sub.UeId); err != nil {
			return err
		}
		if !replace {
			if err := checkNewUe(ctx, tx, sub.UeId); err != nil {
				return err
			}
		}
		if err := p.putGpsi(ctx, tx, sub); err != nil {
			return err
		}
		previous, err := list(ctx, tx, tableCharging, owner+isTemplate, sub.UeId, sub.ServingPlmnId)
		if err != nil {
			return err
		}
		if err = p.writeSubscriber(ctx, tx, sub, replace); err != nil {
			return err
		}
		// Last, so the rows CHF debits are locked only until the commit.
		events, err = rechargeSessions(ctx, tx, sub.SubscriberKey, db.OnlineQuotaChanges(previous, sub.ChargingData))
		return err
	})
	if err != nil {
		return nil, err
	}
	return events, nil
}

// checkNewUe returns db.ErrAlreadyExists when the UE has a web authentication
// record. The caller holds the lock of the UE.
func checkNewUe(ctx context.Context, tx pgx.Tx, ueId string) error {
	_, err := getOne(ctx, tx, tableWebAuth, byUe, ueId)
	if err == nil {
		return db.ErrAlreadyExists
	}
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	return err
}

// putGpsi maps the GPSI to the UE, or returns db.ErrGpsiInUse when another UE
// has it. The lock of the UE, which the caller holds, doesn't stop two UEs from
// taking one GPSI, so the GPSI is locked too. Always in this order, and one
// GPSI per transaction, so these locks can't deadlock.
func (p *webconsolePg) putGpsi(ctx context.Context, tx pgx.Tx, sub *db.SubscriberWrite) error {
	if sub.Gpsi == "" {
		return deleteOne(ctx, tx, p.udr.identity, byUe, sub.UeId)
	}
	if sub.HasUniqueGpsi() {
		if err := lockKey(ctx, tx, "webconsole gpsi", sub.Gpsi); err != nil {
			return err
		}
		identity, err := getOneOrNil(ctx, tx, p.udr.identity, byGpsi, sub.Gpsi)
		if err != nil {
			return err
		}
		if identity != nil && identity[fieldUeId] != sub.UeId {
			return db.ErrGpsiInUse
		}
	}
	return putOne(ctx, tx, p.udr.identity, byUe, db.Document{fieldUeId: sub.UeId, fieldGpsi: sub.Gpsi}, sub.UeId)
}

// rechargeSessions replaces the balance of the sessions charged from the
// changed templates. CHF debits with compare-and-swap on the quota, so a debit
// it is writing at the same time fails and is retried on the new balance.
func rechargeSessions(
	ctx context.Context, tx pgx.Tx, k db.SubscriberKey, changes []db.QuotaChange,
) ([]db.RechargeEvent, error) {
	var events []db.RechargeEvent
	for _, change := range changes {
		where := sessionKey
		args := []any{k.UeId, k.ServingPlmnId, change.Snssai, change.Dnn, change.Filter, change.Quota}
		// Session copies keep the qosRef of the template they were made from,
		// which may differ from the renumbered one; match flows without it.
		if change.Filter == "" {
			where += " AND (doc -> 'qosRef' = to_jsonb($7::integer) OR ($7::integer = 0 AND doc -> 'qosRef' IS NULL))"
			args = append(args, change.QosRef)
		}
		rows, err := tx.Query(ctx, "UPDATE "+tableCharging+
			" SET doc = jsonb_set(doc, '{quota}', to_jsonb($6::text)) WHERE "+where+
			" RETURNING (doc ->> 'ratingGroup')::integer", args...)
		if err != nil {
			return nil, err
		}
		ratingGroups, err := pgx.CollectRows(rows, pgx.RowTo[int32])
		if err != nil {
			return nil, err
		}
		for _, rg := range ratingGroups {
			events = append(events, db.RechargeEvent{UeId: k.UeId, RatingGroup: rg})
		}
	}
	return events, nil
}

// writeSubscriber writes the records in the order of the MongoDB
// implementation. The caller holds the lock of the UE.
func (p *webconsolePg) writeSubscriber(ctx context.Context, tx pgx.Tx, sub *db.SubscriberWrite, replace bool) error {
	k := sub.SubscriberKey
	ue, plmn := k.UeId, k.ServingPlmnId
	if replace {
		for _, d := range []struct{ table, where string }{
			{tableFlowRule, owner}, {tableQosFlow, owner}, {tableCharging, owner + isTemplate},
		} {
			if err := deleteMany(ctx, tx, d.table, d.where, ue, plmn); err != nil {
				return err
			}
		}
	}

	// Replace all smData with the new set.
	if err := deleteMany(ctx, tx, p.udr.smData, byKey, ue, plmn); err != nil {
		return err
	}
	keyed := keyFields(k, "")
	for _, sm := range sub.SmData {
		if err := insert(ctx, tx, p.udr.smData, withFields(sm.Doc, keyed)); err != nil {
			return err
		}
	}
	for _, d := range sub.FlowRules {
		if err := insert(ctx, tx, tableFlowRule, withFields(d, keyed)); err != nil {
			return err
		}
	}
	for _, d := range sub.QosFlows {
		if err := insert(ctx, tx, tableQosFlow, withFields(d, keyed)); err != nil {
			return err
		}
	}
	for _, cd := range sub.ChargingData {
		if err := writeChargingTemplate(ctx, tx, k, cd); err != nil {
			return err
		}
	}

	for _, put := range []struct {
		table, where string
		doc          db.Document
		args         []any
	}{
		{tableWebAuth, byUe, withFields(sub.WebAuthenticationSubscription, ueFields(ue, sub.TenantId)), []any{ue}},
		{p.udr.auth, byUe, withFields(sub.AuthenticationSubscription, ueFields(ue, sub.TenantId)), []any{ue}},
		{p.udr.amData, byKey, withFields(sub.AmData, keyFields(k, sub.TenantId)), []any{ue, plmn}},
		{p.udr.smfSel, byKey, withFields(sub.SmfSelectionData, keyed), []any{ue, plmn}},
		{p.udr.amPolicy, byUe, withFields(sub.AmPolicyData, ueFields(ue, "")), []any{ue}},
		{p.udr.smPolicy, byUe, withFields(sub.SmPolicyData, ueFields(ue, "")), []any{ue}},
	} {
		if err := putOne(ctx, tx, put.table, put.where, put.doc, put.args...); err != nil {
			return err
		}
	}
	return nil
}

// writeChargingTemplate upserts the template of one charging entry, with the
// key of the MongoDB implementation. A ratingGroup in the entry is dropped:
// PCF tells sessions from templates by it.
func writeChargingTemplate(ctx context.Context, tx pgx.Tx, k db.SubscriberKey, cd db.ChargingDataEntry) error {
	doc := withFields(cd.Doc, keyFields(k, ""))
	delete(doc, fieldRatingGroup)
	dnn, filter := cd.Dnn, cd.Filter
	if dnn == "" || filter == "" {
		// Slice-level charging
		dnn, filter = "", ""
		doc[fieldDnn], doc[fieldFilter] = "", ""
	}
	return putOne(ctx, tx, tableCharging, templateKey, doc,
		k.UeId, k.ServingPlmnId, cd.Snssai, dnn, cd.QosRef, filter)
}

// PatchSubscriber applies the patch in one transaction: when a record to patch
// is missing, nothing is changed.
func (p *webconsolePg) PatchSubscriber(ctx context.Context, patch *db.SubscriberPatch) error {
	k := patch.SubscriberKey
	ue, plmn := k.UeId, k.ServingPlmnId
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockUes(ctx, tx, ue); err != nil {
			return err
		}
		// Replace all smData with the new set.
		if err := deleteMany(ctx, tx, p.udr.smData, byKey, ue, plmn); err != nil {
			return err
		}
		keyed := keyFields(k, "")
		for _, d := range patch.SmData {
			if err := insert(ctx, tx, p.udr.smData, withFields(d, keyed)); err != nil {
				return err
			}
		}
		for _, s := range []struct {
			table, where string
			doc          db.Document
			args         []any
		}{
			{tableWebAuth, byUe, withFields(patch.WebAuthenticationSubscription, ueFields(ue, patch.TenantId)), []any{ue}},
			{p.udr.auth, byUe, withFields(patch.AuthenticationSubscription, ueFields(ue, patch.TenantId)), []any{ue}},
			{p.udr.amData, byKey, withFields(patch.AmData, keyFields(k, patch.TenantId)), []any{ue, plmn}},
			{p.udr.smfSel, byKey, withFields(patch.SmfSelectionData, keyed), []any{ue, plmn}},
			{p.udr.amPolicy, byUe, withFields(patch.AmPolicyData, ueFields(ue, "")), []any{ue}},
		} {
			if err := mergePatch(ctx, tx, s.table, s.where, s.doc, s.args...); err != nil {
				return err
			}
		}
		smPolicy := withFields(patch.SmPolicyData, ueFields(ue, ""))
		if patch.ReplaceSmPolicyData {
			return putOne(ctx, tx, p.udr.smPolicy, byUe, smPolicy, ue)
		}
		return mergePatch(ctx, tx, p.udr.smPolicy, byUe, smPolicy, ue)
	})
}

// ---------------------------------------------------------------- delete

// DeleteSubscriber deletes one subscriber in one transaction. Charging
// copies of running sessions are left to PCF.
func (p *webconsolePg) DeleteSubscriber(ctx context.Context, key db.SubscriberKey, scope db.TenantScope) error {
	ue, plmn := key.UeId, key.ServingPlmnId
	ueArgs, keyArgs := []any{ue}, []any{ue, plmn}
	authWhere, webAuthWhere, amWhere := byUe, byUe, byKey
	if scope.TenantId != "" {
		authWhere, webAuthWhere, amWhere = byUeTenant, webAuthTenant, byKeyTenant
	}
	scopedUe, scopedKey := ueArgs, keyArgs
	if scope.TenantId != "" {
		scopedUe, scopedKey = []any{ue, scope.TenantId}, []any{ue, plmn, scope.TenantId}
	}
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockUes(ctx, tx, ue); err != nil {
			return err
		}
		for _, d := range []struct {
			table, where string
			args         []any
			one          bool
		}{
			{p.udr.auth, authWhere, scopedUe, true},
			{tableWebAuth, webAuthWhere, scopedUe, true},
			{p.udr.amData, amWhere, scopedKey, true},
			{p.udr.smData, byKey, keyArgs, false},
			{tableFlowRule, owner, keyArgs, false},
			{p.udr.smfSel, byKey, keyArgs, true},
			{p.udr.amPolicy, byUe, ueArgs, true},
			{p.udr.smPolicy, byUe, ueArgs, true},
			{tableQosFlow, owner, keyArgs, false},
			{tableCharging, owner + isTemplate, keyArgs, false},
			{p.udr.identity, byUe, ueArgs, true},
		} {
			del := deleteMany
			if d.one {
				del = deleteOne
			}
			if err := del(ctx, tx, d.table, d.where, d.args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteSubscribers deletes several subscribers with one statement per table,
// in one transaction.
func (p *webconsolePg) DeleteSubscribers(ctx context.Context, keys []db.SubscriberKey, scope db.TenantScope) error {
	if len(keys) == 0 {
		return nil
	}
	ues := make([]string, 0, len(keys))
	plmns := make([]string, 0, len(keys))
	for _, k := range keys {
		ues = append(ues, k.UeId)
		plmns = append(plmns, k.ServingPlmnId)
	}
	ueArgs, keyArgs := []any{ues}, []any{ues, plmns}
	authWhere, webAuthWhere, amWhere := byUes, byUes, byKeys
	scopedUe, scopedKey := ueArgs, keyArgs
	if scope.TenantId != "" {
		authWhere, webAuthWhere, amWhere = byUesTenant, webAuthsScope, byKeysTenant
		scopedUe, scopedKey = []any{ues, scope.TenantId}, []any{ues, plmns, scope.TenantId}
	}
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockUes(ctx, tx, ues...); err != nil {
			return err
		}
		for _, d := range []struct {
			table, where string
			args         []any
		}{
			{p.udr.auth, authWhere, scopedUe},
			{tableWebAuth, webAuthWhere, scopedUe},
			{p.udr.amData, amWhere, scopedKey},
			{p.udr.smData, byKeys, keyArgs},
			{tableFlowRule, owners, keyArgs},
			{p.udr.smfSel, byKeys, keyArgs},
			{p.udr.amPolicy, byUes, ueArgs},
			{p.udr.smPolicy, byUes, ueArgs},
			{tableQosFlow, owners, keyArgs},
			{tableCharging, owners + isTemplate, keyArgs},
			{p.udr.identity, byUes, ueArgs},
		} {
			if err := deleteMany(ctx, tx, d.table, d.where, d.args...); err != nil {
				return err
			}
		}
		return nil
	})
}
