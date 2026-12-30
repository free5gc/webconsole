package postgresql

import (
	"context"

	"github.com/free5gc/webconsole/backend/internal/db"
)

// ListChargingData returns the charging templates of chargingMethod (records
// without ratingGroup), as the MongoDB implementation does.
func (p *webconsolePg) ListChargingData(ctx context.Context, chargingMethod string) ([]db.Document, error) {
	return list(ctx, p.pool, tableCharging, "doc ->> 'chargingMethod' = $1"+isTemplate, chargingMethod)
}

// GetChargingDataByRatingGroup returns the charging copy of a session, with
// the condition CHF uses (and indexes).
func (p *webconsolePg) GetChargingDataByRatingGroup(
	ctx context.Context, ueId string, ratingGroup int64,
) (db.Document, error) {
	return getOne(ctx, p.pool, tableCharging,
		"doc ->> 'ueId' = $1 AND doc -> 'ratingGroup' = to_jsonb($2::bigint)", ueId, ratingGroup)
}
