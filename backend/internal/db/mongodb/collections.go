package mongodb

// Collection names used by webconsole.
//
// Several of them are shared with other NFs and must stay byte-identical with
// their internal/db/mongodb/collections.go:
//   - subscriptionData.*            written here, read by UDR
//   - policyData.ues.{amData,smData,flowRule,qosFlow}  read by UDR / PCF
//   - policyData.ues.chargingData   templates (no ratingGroup) written here; PCF
//     copies them per session with a ratingGroup, CHF debits the copy's quota
const (
	collAuthSubs     = "subscriptionData.authenticationData.authenticationSubscription"
	collWebAuthSubs  = "subscriptionData.authenticationData.webAuthenticationSubscription"
	collAmData       = "subscriptionData.provisionedData.amData"
	collSmData       = "subscriptionData.provisionedData.smData"
	collSmfSelData   = "subscriptionData.provisionedData.smfSelectionSubscriptionData"
	collIdentityData = "subscriptionData.identityData"
	collAmPolicy     = "policyData.ues.amData"
	collSmPolicy     = "policyData.ues.smData"
	collFlowRule     = "policyData.ues.flowRule"
	collQosFlow      = "policyData.ues.qosFlow"
	collChargingData = "policyData.ues.chargingData"
	collUserData     = "userData"
	collTenantData   = "tenantData"
	collProfileData  = "profileData"
)

// Field names used in filters and in the records written here.
const (
	fieldUeId          = "ueId"
	fieldServingPlmnId = "servingPlmnId"
	fieldTenantId      = "tenantId"
	fieldGpsi          = "gpsi"
	fieldUserId        = "userId"
	fieldEmail         = "email"
	fieldProfileName   = "profileName"
	fieldRatingGroup   = "ratingGroup"
	fieldDnn           = "dnn"
	fieldFilter        = "filter"
	fieldQosRef        = "qosRef"
	fieldQuota         = "quota"
	// fieldSnssai is the smData upsert key. Stored records use "singleNssai",
	// so it never matches; kept as before (see db.SmDataEntry).
	fieldSnssai = "snssai"
)
