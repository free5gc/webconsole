// Package db is webconsole's database abstraction layer.
//
// Business code (backend/WebUI, backend/webui_service) depends only on the
// interfaces in this package. The implementations live in internal/db/mongodb
// and internal/db/postgresql; only they may use a database driver (enforced by
// depguard), and only internal/db/dbfactory picks one.
package db

import "errors"

// Document is a schemaless record, identical to what the MongoDB
// implementation returns (_id stripped). Values keep the types stored in the
// database: MongoDB keeps int32 / int64, PostgreSQL (jsonb) returns float64.
type Document = map[string]interface{}

var (
	// ErrNotFound is returned by Get* methods when no record matches.
	ErrNotFound = errors.New("db: not found")
	// ErrAlreadyExists is for insert-only methods whose key is taken. Stage 1
	// has none: every write upserts, as the code it replaces did.
	ErrAlreadyExists = errors.New("db: already exists")
)

// DbType selects the implementation built by dbfactory.
type DbType string

const (
	DbTypeMongoDB    DbType = "mongodb"
	DbTypePostgreSQL DbType = "postgresql"
)
