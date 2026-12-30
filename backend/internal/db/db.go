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
	// ErrAlreadyExists is returned by CreateSubscriber when the ueId is taken.
	ErrAlreadyExists = errors.New("db: already exists")
	// ErrGpsiInUse is returned by CreateSubscriber and ReplaceSubscriber when
	// the GPSI is mapped to another UE.
	ErrGpsiInUse = errors.New("db: gpsi already in use")
	// ErrUnavailable is returned when connecting to a database that can't be
	// reached or is still starting. Trying again later can succeed.
	ErrUnavailable = errors.New("db: unavailable")
)

// DbType selects the implementation built by dbfactory.
type DbType string

const (
	DbTypeMongoDB    DbType = "mongodb"
	DbTypePostgreSQL DbType = "postgresql"
)
