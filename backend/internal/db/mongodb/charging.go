package mongodb

import (
	"context"

	"go.mongodb.org/mongo-driver/bson"

	"github.com/free5gc/webconsole/backend/internal/db"
)

// ListChargingData matches ratingGroup == null, which in MongoDB also matches
// records without the field.
func (m *webconsoleMongo) ListChargingData(_ context.Context, chargingMethod string) ([]db.Document, error) {
	return getMany(collChargingData, bson.M{
		"chargingMethod": chargingMethod,
		fieldRatingGroup: nil,
	})
}

func (m *webconsoleMongo) GetChargingDataByRatingGroup(
	_ context.Context, ueId string, ratingGroup int64,
) (db.Document, error) {
	return getOne(collChargingData, bson.M{fieldUeId: ueId, fieldRatingGroup: ratingGroup})
}
