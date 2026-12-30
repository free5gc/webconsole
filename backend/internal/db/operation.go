package db

//go:generate mockgen -source=operation.go -destination=mocks/mock_db.go -package=mocks

import "context"

// WebconsoleDbOperation is every database operation webconsole performs.
//
// Rules (free5GC DB abstraction plan, section 3.2):
//   - no database-specific type in any signature;
//   - Get* return ErrNotFound when nothing matches (GetSubscriber excepted);
//   - Document values passed in are not modified; nil is an empty document;
//   - methods that write several records keep going after a failed write
//     and return all failures joined (errors.Join), exactly like the code they
//     replace, unless their comment says they stop at the first error. An
//     implementation with transactions (PostgreSQL) stores all of them or
//     none instead, and returns the first failure.
type WebconsoleDbOperation interface {
	WebconsoleSubscriberOperation
	WebconsoleChargingOperation
	WebconsoleTenantUserOperation
	WebconsoleProfileOperation

	// Close releases the connection. A new implementation can be created
	// afterwards in the same process.
	Close(ctx context.Context) error
}

// WebconsoleSubscriberOperation covers the 11 subscriber collections.
type WebconsoleSubscriberOperation interface {
	// ListSubscribers returns every amData record with the
	// webAuthenticationSubscription of the same ueId. Stops at the first error.
	ListSubscribers(ctx context.Context) ([]SubscriberListEntry, error)
	// GetSubscriber reads all records of one subscriber except amData and
	// the session copies of charging templates.
	// Missing records are left nil (documents) or empty (lists); it never
	// returns ErrNotFound, callers check amData first. Stops at the first error.
	GetSubscriber(ctx context.Context, key SubscriberKey) (*SubscriberData, error)
	// GetWebAuthenticationSubscription returns the record that makes a ueId
	// taken (see CreateSubscriber).
	GetWebAuthenticationSubscription(ctx context.Context, ueId string) (Document, error)
	// GetSmPolicyData returns the policyData.ues.smData record of ueId; PATCH
	// reads it to merge S-NSSAI entries before writing.
	GetSmPolicyData(ctx context.Context, ueId string) (Document, error)

	// CreateSubscriber writes a new subscriber and its GPSI. It changes nothing
	// and returns ErrAlreadyExists when the ueId has a
	// webAuthenticationSubscription, in any PLMN, or else ErrGpsiInUse when the
	// GPSI is mapped to another UE. Only an implementation with transactions
	// guarantees both when several subscribers are written at the same time.
	//
	// Other records the ueId still has (say, in a second PLMN) are overwritten.
	//
	// Charging data is written as templates (records without ratingGroup). PCF
	// copies a template per session and CHF debits the copy. When the quota of
	// a stored online template changes, the new quota also replaces the balance
	// of the sessions charged from it, and a RechargeEvent is returned for each.
	CreateSubscriber(ctx context.Context, sub *SubscriberWrite) ([]RechargeEvent, error)
	// ReplaceSubscriber removes the flow rules, QoS flows and charging
	// templates of the subscriber, then writes it like CreateSubscriber. The
	// ueId may exist or not; ErrGpsiInUse is returned as by CreateSubscriber.
	ReplaceSubscriber(ctx context.Context, sub *SubscriberWrite) ([]RechargeEvent, error)
	// PatchSubscriber stops at the first error. A record to patch that does not
	// exist is an error, except smData, which is always replaced, and
	// smPolicyData when ReplaceSmPolicyData is set.
	PatchSubscriber(ctx context.Context, patch *SubscriberPatch) error
	// DeleteSubscriber deletes one subscriber from the 11 collections. Session
	// copies of charging templates are kept: PCF owns them until final charging
	// settlement completes.
	DeleteSubscriber(ctx context.Context, key SubscriberKey, scope TenantScope) error
	// DeleteSubscribers deletes several subscribers with one query per
	// collection, and keeps session copies like DeleteSubscriber. An empty list
	// deletes nothing.
	DeleteSubscribers(ctx context.Context, keys []SubscriberKey, scope TenantScope) error

	// GetAmData returns the amData of ueId + servingPlmnId.
	GetAmData(ctx context.Context, key SubscriberKey) (Document, error)
	// GetAmDataByTenant returns the amData of ueId if it belongs to tenantId.
	GetAmDataByTenant(ctx context.Context, tenantId, ueId string) (Document, error)
	// ListAmDataByTenant returns every amData record of tenantId.
	ListAmDataByTenant(ctx context.Context, tenantId string) ([]Document, error)

	// GetIdentityByGpsi returns the identityData record mapping gpsi to ueId.
	GetIdentityByGpsi(ctx context.Context, gpsi string) (Document, error)

	// FindStaticIpCollision returns smData records of other UEs on the slice.
	FindStaticIpCollision(ctx context.Context, q StaticIpQuery) ([]Document, error)
}

// WebconsoleChargingOperation covers reads of policyData.ues.chargingData
// (written by CreateSubscriber / ReplaceSubscriber, PCF and CHF). Records
// without ratingGroup are the templates webconsole wrote; PCF stores a copy
// with a ratingGroup when a session starts, and CHF debits the copy's quota.
type WebconsoleChargingOperation interface {
	// ListChargingData returns the records of chargingMethod that have no
	// ratingGroup yet (field missing or null).
	ListChargingData(ctx context.Context, chargingMethod string) ([]Document, error)
	// GetChargingDataByRatingGroup returns the record of ueId + ratingGroup.
	GetChargingDataByRatingGroup(ctx context.Context, ueId string, ratingGroup int64) (Document, error)
}

// WebconsoleTenantUserOperation covers tenantData and userData.
type WebconsoleTenantUserOperation interface {
	ListTenants(ctx context.Context) ([]Document, error)
	GetTenant(ctx context.Context, tenantId string) (Document, error)
	GetTenantByName(ctx context.Context, tenantName string) (Document, error)
	// PutTenant upserts the tenant of tenantId.
	PutTenant(ctx context.Context, tenantId string, tenant Document) error
	// DeleteTenant deletes the amData and users of the tenant, then the tenant.
	// Stops at the first error.
	DeleteTenant(ctx context.Context, tenantId string) error

	ListUsers(ctx context.Context, tenantId string) ([]Document, error)
	GetUser(ctx context.Context, tenantId, userId string) (Document, error)
	GetUserByEmail(ctx context.Context, email string) (Document, error)
	// PutUser upserts the user of tenantId + userId.
	PutUser(ctx context.Context, tenantId, userId string, user Document) error
	DeleteUser(ctx context.Context, tenantId, userId string) error

	// EnsureAdmin removes any existing "admin" tenant and "admin" user, then
	// stores tenant and user. The stored user gets the tenantId of the stored
	// tenant.
	EnsureAdmin(ctx context.Context, tenant, user Document) error
}

// WebconsoleProfileOperation covers profileData.
type WebconsoleProfileOperation interface {
	ListProfiles(ctx context.Context) ([]Document, error)
	GetProfile(ctx context.Context, profileName string) (Document, error)
	// PutProfile upserts profile under profileName.
	PutProfile(ctx context.Context, profileName string, profile Document) error
	// ReplaceProfile deletes profileName, then stores profile.
	// If the delete fails, nothing is stored.
	ReplaceProfile(ctx context.Context, profileName string, profile Document) error
	DeleteProfile(ctx context.Context, profileName string) error
	// DeleteProfiles deletes the profiles in one query. An empty list is an
	// error (the API has always answered it with 500).
	DeleteProfiles(ctx context.Context, profileNames []string) error
}
