package mongodb

import (
	"context"
	"errors"
	"fmt"

	"github.com/free5gc/util/mongoapi"
	"github.com/free5gc/webconsole/backend/internal/db"
)

// Config is the MongoDB connection setting (configuration.db.mongodb).
type Config struct {
	Name string
	Url  string
}

// webconsoleMongo implements db.WebconsoleDbOperation on top of util/mongoapi.
//
// Stage 1 of the abstraction keeps mongoapi's global client and its
// RestfulAPI* helpers so that the queries sent to MongoDB are exactly the
// ones sent before; only their location changes. dbName is for the queries
// mongoapi has no helper for (see recharge.go).
type webconsoleMongo struct {
	dbName string
}

var _ db.WebconsoleDbOperation = (*webconsoleMongo)(nil)

// NewWebconsole connects to MongoDB and returns the implementation.
func NewWebconsole(_ context.Context, cfg *Config) (db.WebconsoleDbOperation, error) {
	if cfg == nil {
		return nil, errors.New("mongodb config is required")
	}
	if err := mongoapi.SetMongoDB(cfg.Name, cfg.Url); err != nil {
		return nil, fmt.Errorf("connect mongodb: %w", err)
	}
	return &webconsoleMongo{dbName: cfg.Name}, nil
}

// Close disconnects the shared mongoapi client and clears it, so that a later
// NewWebconsole in the same process connects again: mongoapi.SetMongoDB keeps
// an existing client, even a disconnected one.
func (m *webconsoleMongo) Close(ctx context.Context) error {
	client := mongoapi.Client
	if client == nil {
		return nil
	}
	mongoapi.Client = nil
	return client.Disconnect(ctx)
}

// getOne wraps RestfulAPIGetOne: "no document" becomes db.ErrNotFound.
func getOne(coll string, filter map[string]interface{}) (db.Document, error) {
	doc, err := mongoapi.RestfulAPIGetOne(coll, filter)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, db.ErrNotFound
	}
	return doc, nil
}

// getOneOrNil is getOne for callers that treat "missing" as an empty record.
func getOneOrNil(coll string, filter map[string]interface{}) (db.Document, error) {
	return mongoapi.RestfulAPIGetOne(coll, filter)
}

func getMany(coll string, filter map[string]interface{}) ([]db.Document, error) {
	return mongoapi.RestfulAPIGetMany(coll, filter)
}
