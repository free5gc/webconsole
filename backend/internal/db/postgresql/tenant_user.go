package postgresql

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/free5gc/webconsole/backend/internal/db"
)

const (
	adminName  = "admin"
	byTenantId = "tenant_id = $1"
	byUserKey  = "tenant_id = $1 AND user_id = $2"
	byEmail    = "email = $1"
	byName     = "tenant_name = $1"
)

func (p *webconsolePg) ListTenants(ctx context.Context) ([]db.Document, error) {
	return list(ctx, p.pool, tableTenant, "true")
}

func (p *webconsolePg) GetTenant(ctx context.Context, tenantId string) (db.Document, error) {
	return getOne(ctx, p.pool, tableTenant, byTenantId, tenantId)
}

func (p *webconsolePg) GetTenantByName(ctx context.Context, tenantName string) (db.Document, error) {
	return getOne(ctx, p.pool, tableTenant, byName, tenantName)
}

func (p *webconsolePg) PutTenant(ctx context.Context, tenantId string, tenant db.Document) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		return putOne(ctx, tx, tableTenant, byTenantId, tenant, tenantId)
	})
}

// DeleteTenant deletes the tenant's amData and users, then the tenant, in one
// transaction.
func (p *webconsolePg) DeleteTenant(ctx context.Context, tenantId string) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if err := deleteMany(ctx, tx, p.udr.amData, "doc ->> 'tenantId' = $1", tenantId); err != nil {
			return err
		}
		if err := deleteMany(ctx, tx, tableUser, byTenantId, tenantId); err != nil {
			return err
		}
		return deleteOne(ctx, tx, tableTenant, byTenantId, tenantId)
	})
}

func (p *webconsolePg) ListUsers(ctx context.Context, tenantId string) ([]db.Document, error) {
	return list(ctx, p.pool, tableUser, byTenantId, tenantId)
}

func (p *webconsolePg) GetUser(ctx context.Context, tenantId, userId string) (db.Document, error) {
	return getOne(ctx, p.pool, tableUser, byUserKey, tenantId, userId)
}

func (p *webconsolePg) GetUserByEmail(ctx context.Context, email string) (db.Document, error) {
	return getOne(ctx, p.pool, tableUser, byEmail, email)
}

func (p *webconsolePg) PutUser(ctx context.Context, tenantId, userId string, user db.Document) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		return putOne(ctx, tx, tableUser, byUserKey, user, tenantId, userId)
	})
}

func (p *webconsolePg) DeleteUser(ctx context.Context, tenantId, userId string) error {
	return deleteOne(ctx, p.pool, tableUser, byUserKey, tenantId, userId)
}

// EnsureAdmin follows the MongoDB implementation, in one transaction.
func (p *webconsolePg) EnsureAdmin(ctx context.Context, tenant, user db.Document) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if err := deleteOne(ctx, tx, tableTenant, byName, adminName); err != nil {
			return err
		}
		if err := deleteOne(ctx, tx, tableUser, byEmail, adminName); err != nil {
			return err
		}
		if err := putOne(ctx, tx, tableTenant, byName, tenant, adminName); err != nil {
			return err
		}
		stored, err := getOneOrNil(ctx, tx, tableTenant, byName, adminName)
		if err != nil {
			return err
		}
		user = withFields(user, db.Document{fieldTenantId: stored[fieldTenantId]})
		return putOne(ctx, tx, tableUser, byEmail, user, adminName)
	})
}
