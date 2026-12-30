package mongodb

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/bson"

	"github.com/free5gc/util/mongoapi"
	"github.com/free5gc/webconsole/backend/internal/db"
)

func (m *webconsoleMongo) ListTenants(_ context.Context) ([]db.Document, error) {
	return getMany(collTenantData, bson.M{})
}

func (m *webconsoleMongo) GetTenant(_ context.Context, tenantId string) (db.Document, error) {
	return getOne(collTenantData, bson.M{fieldTenantId: tenantId})
}

func (m *webconsoleMongo) GetTenantByName(_ context.Context, tenantName string) (db.Document, error) {
	return getOne(collTenantData, bson.M{"tenantName": tenantName})
}

func (m *webconsoleMongo) PutTenant(_ context.Context, tenantId string, tenant db.Document) error {
	_, err := mongoapi.RestfulAPIPost(collTenantData, bson.M{fieldTenantId: tenantId}, tenant)
	return err
}

func (m *webconsoleMongo) DeleteTenant(_ context.Context, tenantId string) error {
	filter := bson.M{fieldTenantId: tenantId}
	if err := mongoapi.RestfulAPIDeleteMany(collAmData, filter); err != nil {
		return err
	}
	if err := mongoapi.RestfulAPIDeleteMany(collUserData, filter); err != nil {
		return err
	}
	return mongoapi.RestfulAPIDeleteOne(collTenantData, filter)
}

func (m *webconsoleMongo) ListUsers(_ context.Context, tenantId string) ([]db.Document, error) {
	return getMany(collUserData, bson.M{fieldTenantId: tenantId})
}

func (m *webconsoleMongo) GetUser(_ context.Context, tenantId, userId string) (db.Document, error) {
	return getOne(collUserData, bson.M{fieldTenantId: tenantId, fieldUserId: userId})
}

func (m *webconsoleMongo) GetUserByEmail(_ context.Context, email string) (db.Document, error) {
	return getOne(collUserData, bson.M{fieldEmail: email})
}

func (m *webconsoleMongo) PutUser(_ context.Context, tenantId, userId string, user db.Document) error {
	_, err := mongoapi.RestfulAPIPost(collUserData, bson.M{fieldTenantId: tenantId, fieldUserId: userId}, user)
	return err
}

func (m *webconsoleMongo) DeleteUser(_ context.Context, tenantId, userId string) error {
	return mongoapi.RestfulAPIDeleteOne(collUserData, bson.M{fieldTenantId: tenantId, fieldUserId: userId})
}

// EnsureAdmin keeps the order of the former WebUI.SetAdmin: every step runs
// even if an earlier one failed.
func (m *webconsoleMongo) EnsureAdmin(_ context.Context, tenant, user db.Document) error {
	adminTenant := bson.M{"tenantName": "admin"}
	adminUser := bson.M{fieldEmail: "admin"}
	var errs []error

	if err := mongoapi.RestfulAPIDeleteOne(collTenantData, adminTenant); err != nil {
		errs = append(errs, err)
	}
	if err := mongoapi.RestfulAPIDeleteOne(collUserData, adminUser); err != nil {
		errs = append(errs, err)
	}
	if _, err := mongoapi.RestfulAPIPutOne(collTenantData, adminTenant, tenant); err != nil {
		errs = append(errs, err)
	}
	stored, err := mongoapi.RestfulAPIGetOne(collTenantData, adminTenant)
	if err != nil {
		errs = append(errs, err)
	}
	user = withFields(user, bson.M{fieldTenantId: stored[fieldTenantId]})
	if _, putErr := mongoapi.RestfulAPIPutOne(collUserData, adminUser, user); putErr != nil {
		errs = append(errs, putErr)
	}
	return errors.Join(errs...)
}
