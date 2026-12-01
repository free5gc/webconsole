// Package dbfactory builds the database implementation selected in the config.
// It is the only package that knows every implementation; business code calls
// NewWebconsoleDb and keeps the returned interface.
package dbfactory

import (
	"context"
	"errors"
	"fmt"

	"github.com/free5gc/webconsole/backend/factory"
	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/mongodb"
)

func NewWebconsoleDb(ctx context.Context, cfg *factory.DbConfig) (db.WebconsoleDbOperation, error) {
	if cfg == nil {
		return nil, errors.New("db config is required")
	}
	switch db.DbType(cfg.Type) {
	case db.DbTypeMongoDB:
		if cfg.Mongodb == nil {
			return nil, errors.New("db.mongodb is required when db.type is mongodb")
		}
		return mongodb.NewWebconsole(ctx, &mongodb.Config{Name: cfg.Mongodb.Name, Url: cfg.Mongodb.Url})
	default:
		return nil, fmt.Errorf("unsupported db type %q", cfg.Type)
	}
}
