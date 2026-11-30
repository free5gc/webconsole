package mongodb

import (
	"context"

	"go.mongodb.org/mongo-driver/bson"

	"github.com/free5gc/util/mongoapi"
	"github.com/free5gc/webconsole/backend/internal/db"
)

func (m *webconsoleMongo) ListProfiles(_ context.Context) ([]db.Document, error) {
	return getMany(collProfileData, bson.M{})
}

func (m *webconsoleMongo) GetProfile(_ context.Context, profileName string) (db.Document, error) {
	return getOne(collProfileData, bson.M{fieldProfileName: profileName})
}

func (m *webconsoleMongo) PutProfile(_ context.Context, profileName string, profile db.Document) error {
	_, err := mongoapi.RestfulAPIPost(collProfileData, bson.M{fieldProfileName: profileName}, profile)
	return err
}

func (m *webconsoleMongo) ReplaceProfile(_ context.Context, profileName string, profile db.Document) error {
	filter := bson.M{fieldProfileName: profileName}
	if err := mongoapi.RestfulAPIDeleteOne(collProfileData, filter); err != nil {
		return err
	}
	_, err := mongoapi.RestfulAPIPost(collProfileData, filter, profile)
	return err
}

func (m *webconsoleMongo) DeleteProfile(_ context.Context, profileName string) error {
	return mongoapi.RestfulAPIDeleteOne(collProfileData, bson.M{fieldProfileName: profileName})
}

// DeleteProfiles sends one $or query, as before. An empty list is still sent
// (MongoDB rejects an empty $or, which the API reported as 500 before too).
func (m *webconsoleMongo) DeleteProfiles(_ context.Context, profileNames []string) error {
	conds := make([]bson.M, 0, len(profileNames))
	for _, name := range profileNames {
		conds = append(conds, bson.M{fieldProfileName: name})
	}
	return mongoapi.RestfulAPIDeleteMany(collProfileData, bson.M{"$or": conds})
}
