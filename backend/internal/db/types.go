package db

import "github.com/free5gc/openapi/models"

// SubscriberKey identifies one subscriber (one amData record).
type SubscriberKey struct {
	UeId          string
	ServingPlmnId string
}

// TenantScope restricts subscriber deletes to one tenant.
// TenantId == "" means unrestricted (admin, or a token without tenantId).
//
// Only authenticationSubscription, webAuthenticationSubscription and amData
// are scoped; the other subscriber collections are deleted by key alone.
// This mirrors the behavior before the abstraction and is kept on purpose.
type TenantScope struct {
	TenantId string
}

// SmDataEntry is one sessionManagementSubscriptionData record of a subscriber.
type SmDataEntry struct {
	// SingleNssai is used, as before, as the "snssai" key when the record is
	// upserted. (Stored records use "singleNssai", so the key never matches
	// and every write inserts; kept unchanged.)
	SingleNssai *models.Snssai
	Doc         Document
}

// ChargingDataEntry is one policyData.ues.chargingData record of a subscriber.
// Doc is the record to store; the other fields are the values the storage key
// is built from.
type ChargingDataEntry struct {
	Doc    Document
	Snssai string
	Dnn    string
	Filter string
	QosRef int
	// Quota is the quota stored in Doc. It is compared with the stored
	// template to detect a change (see CreateSubscriber).
	Quota string
}

// RechargeEvent tells the caller to notify CHF that the balance of a session
// was replaced.
type RechargeEvent struct {
	UeId        string
	RatingGroup int32
}

// SubscriberWrite is everything stored for one subscriber on create/replace.
// Documents carry the user data only; the implementation adds the key fields
// (ueId, servingPlmnId, tenantId).
type SubscriberWrite struct {
	SubscriberKey
	// TenantId is written into authenticationSubscription,
	// webAuthenticationSubscription and amData when not empty.
	TenantId string
	// Gpsi is stored as the GPSI of the UE (identityData); empty removes the
	// stored one. No two UEs can have the same GPSI, except NoMsisdn.
	Gpsi string

	WebAuthenticationSubscription Document
	AuthenticationSubscription    Document
	AmData                        Document
	SmData                        []SmDataEntry
	SmfSelectionData              Document
	AmPolicyData                  Document
	SmPolicyData                  Document
	FlowRules                     []Document
	QosFlows                      []Document
	ChargingData                  []ChargingDataEntry
}

// NoMsisdn is the GPSI the frontend sends for a subscriber without MSISDN.
const NoMsisdn = "msisdn-"

// HasUniqueGpsi reports whether no other UE may have the same Gpsi.
func (s *SubscriberWrite) HasUniqueGpsi() bool {
	return s.Gpsi != "" && s.Gpsi != NoMsisdn
}

// SubscriberPatch is what PatchSubscriber merges into a subscriber.
// smData is replaced, the other documents are merge-patched; flow rules,
// QoS flows and charging data are left untouched.
type SubscriberPatch struct {
	SubscriberKey
	TenantId string

	WebAuthenticationSubscription Document
	AuthenticationSubscription    Document
	AmData                        Document
	SmData                        []Document
	SmfSelectionData              Document
	AmPolicyData                  Document
	SmPolicyData                  Document
	// ReplaceSmPolicyData writes SmPolicyData as a whole (fields it carries
	// overwrite the stored ones, nested maps included) instead of
	// merge-patching it. The handler sets it when it has already merged the
	// S-NSSAI entries itself, so old key aliases are dropped.
	ReplaceSmPolicyData bool
}

// SubscriberData is a subscriber as read back (amData excluded: callers read
// it first for the tenant check). Missing single records are nil.
type SubscriberData struct {
	WebAuthenticationSubscription Document
	SmData                        []Document
	SmfSelectionData              Document
	AmPolicyData                  Document
	SmPolicyData                  Document
	FlowRules                     []Document
	QosFlows                      []Document
	ChargingData                  []Document
}

// SubscriberListEntry is one row of the subscriber list: the amData record and
// the webAuthenticationSubscription of the same ueId (nil when missing).
type SubscriberListEntry struct {
	AmData                        Document
	WebAuthenticationSubscription Document
}

// StaticIpQuery finds smData records of other UEs on the same slice, used to
// detect a static IP already assigned elsewhere.
type StaticIpQuery struct {
	// ExcludeUeId is the UE being edited; its own records are ignored.
	ExcludeUeId string
	Sst         int32
	// Sd == "" matches records whose singleNssai.sd is missing or empty.
	Sd string
}
