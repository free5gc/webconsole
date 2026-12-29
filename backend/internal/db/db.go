// Package db is webconsole's database abstraction layer.
//
// Business code (backend/WebUI, backend/webui_service) depends only on the
// interfaces in this package. The MongoDB implementation lives in
// internal/db/mongodb and is the only package allowed to use the MongoDB
// driver or free5gc/util's MongoDB helpers (enforced by depguard).
package db

import "errors"

// Document is a schemaless record, identical to what the MongoDB
// implementation returns (_id stripped). Values keep the types stored in the database.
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

const DbTypeMongoDB DbType = "mongodb"
