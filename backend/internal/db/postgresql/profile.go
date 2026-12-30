package postgresql

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/free5gc/webconsole/backend/internal/db"
)

const byProfileName = "profile_name = $1"

func (p *webconsolePg) ListProfiles(ctx context.Context) ([]db.Document, error) {
	return list(ctx, p.pool, tableProfile, "true")
}

func (p *webconsolePg) GetProfile(ctx context.Context, profileName string) (db.Document, error) {
	return getOne(ctx, p.pool, tableProfile, byProfileName, profileName)
}

func (p *webconsolePg) PutProfile(ctx context.Context, profileName string, profile db.Document) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		return putOne(ctx, tx, tableProfile, byProfileName, profile, profileName)
	})
}

// ReplaceProfile deletes the profile, then stores the new one, in one
// transaction.
func (p *webconsolePg) ReplaceProfile(ctx context.Context, profileName string, profile db.Document) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if err := deleteOne(ctx, tx, tableProfile, byProfileName, profileName); err != nil {
			return err
		}
		return putOne(ctx, tx, tableProfile, byProfileName, profile, profileName)
	})
}

func (p *webconsolePg) DeleteProfile(ctx context.Context, profileName string) error {
	return deleteOne(ctx, p.pool, tableProfile, byProfileName, profileName)
}

// DeleteProfiles deletes the profiles with one statement.
func (p *webconsolePg) DeleteProfiles(ctx context.Context, profileNames []string) error {
	if len(profileNames) == 0 {
		return errors.New("delete profiles: empty list")
	}
	return deleteMany(ctx, p.pool, tableProfile, "profile_name = ANY($1)", profileNames)
}
