// Package postgresql implements db.WebconsoleDbOperation on PostgreSQL.
//
// Every record keeps the document webconsole writes to MongoDB, in a jsonb
// column, in the table the NF that reads it expects:
//   - subscription and policy data read by UDR: UDR's tables, in UDR's schema
//     (created by UDR's migrations, see Config.UdrSchema);
//   - flow rules, QoS flows and charging data: the policy_ues_* tables shared
//     with PCF and CHF;
//   - data only webconsole reads (web authentication, tenants, users,
//     profiles): webconsole_* tables.
//
// Unlike the MongoDB implementation, every method runs in one transaction: a
// method that writes several records stores all of them or none.
package postgresql

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/free5gc/webconsole/backend/internal/db"
)

// DefaultUdrSchema is the schema UDR uses when its config names none.
const DefaultUdrSchema = "udr"

// udrSchemaVersion is the version of UDR's tables this implementation writes.
const udrSchemaVersion = 1

// schemaLock is the advisory lock PCF and CHF take while creating the shared
// policy tables; webconsole takes the same one.
const schemaLock = 50050405

// connectTimeout limits the first connection, so that a caller can try again
// when the server doesn't answer.
const connectTimeout = 3 * time.Second

// cannotConnectNow is the SQLSTATE of a server that is starting or stopping.
const cannotConnectNow = "57P03"

//go:embed schema.sql
var schema string

//go:embed indexes.sql
var indexes string

// Config is configuration.db.postgresql.
type Config struct {
	// Url is the connection URL. Its search_path (default: public) holds the
	// policy tables shared with PCF and CHF and webconsole's own tables.
	Url string
	// UdrSchema is the schema of UDR's tables; empty means DefaultUdrSchema.
	UdrSchema string
	// EnsureIndexes creates the indexes in indexes.sql.
	EnsureIndexes bool
}

// udrTables are the qualified names of UDR's tables webconsole writes.
type udrTables struct {
	auth, amData, smData, smfSel, identity, amPolicy, smPolicy string
}

func newUdrTables(schemaName string) udrTables {
	name := func(table string) string { return pgx.Identifier{schemaName, table}.Sanitize() }
	return udrTables{
		auth:     name("subscription_authentication"),
		amData:   name("subscription_am_data"),
		smData:   name("subscription_sm_data"),
		smfSel:   name("subscription_smf_selection_data"),
		identity: name("subscription_identity_data"),
		amPolicy: name("policy_ue_am_data"),
		smPolicy: name("policy_ue_sm_data"),
	}
}

// Tables in the connection's search_path.
const (
	tableFlowRule    = "policy_ues_flow_rule"
	tableQosFlow     = "policy_ues_qos_flow"
	tableCharging    = "policy_ues_charging_data"
	tableWebAuth     = "webconsole_web_authentication"
	tableTenant      = "webconsole_tenant"
	tableUser        = "webconsole_user"
	tableProfile     = "webconsole_profile"
	udrVersionTable  = "udr_schema_version"
	errAppliedSchema = "apply UDR's PostgreSQL migrations first"
)

type webconsolePg struct {
	pool *pgxpool.Pool
	udr  udrTables
}

var _ db.WebconsoleDbOperation = (*webconsolePg)(nil)

// NewWebconsole connects, checks UDR's schema and creates webconsole's tables.
// The error is a db.ErrUnavailable when the server can't be reached or is still
// starting.
func NewWebconsole(ctx context.Context, cfg *Config) (db.WebconsoleDbOperation, error) {
	if cfg == nil || cfg.Url == "" {
		return nil, errors.New("postgresql url is required")
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.Url)
	if err != nil {
		// The parser error can contain the password of the URL.
		return nil, errors.New("invalid postgresql url")
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("create postgresql pool: %w", err)
	}
	udrSchema := cfg.UdrSchema
	if udrSchema == "" {
		udrSchema = DefaultUdrSchema
	}
	if err = setUp(ctx, pool, udrSchema, cfg.EnsureIndexes); err != nil {
		pool.Close()
		return nil, err
	}
	return &webconsolePg{pool: pool, udr: newUdrTables(udrSchema)}, nil
}

// connect makes the first connection.
func connect(ctx context.Context, pool *pgxpool.Pool) error {
	pingCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	err := pool.Ping(pingCtx)
	if err == nil {
		return nil
	}
	// A server that answers with an error (wrong password, unknown database)
	// gives the same answer next time, unless it is only starting.
	var answer *pgconn.PgError
	if ctx.Err() != nil || errors.As(err, &answer) && answer.Code != cannotConnectNow {
		return fmt.Errorf("connect postgresql: %w", err)
	}
	return fmt.Errorf("connect postgresql: %w: %w", db.ErrUnavailable, err)
}

func setUp(ctx context.Context, pool *pgxpool.Pool, udrSchema string, ensureIndexes bool) error {
	if err := connect(ctx, pool); err != nil {
		return err
	}
	var version int
	err := pool.QueryRow(ctx, "SELECT version FROM "+pgx.Identifier{udrSchema, udrVersionTable}.Sanitize()+
		" WHERE singleton").Scan(&version)
	if err != nil {
		return fmt.Errorf("read UDR schema %q (%s): %w", udrSchema, errAppliedSchema, err)
	}
	if version != udrSchemaVersion {
		return fmt.Errorf("UDR schema %q has version %d, webconsole supports %d", udrSchema, version, udrSchemaVersion)
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, lockErr := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", schemaLock); lockErr != nil {
			return lockErr
		}
		if _, schemaErr := tx.Exec(ctx, schema); schemaErr != nil {
			return schemaErr
		}
		if !ensureIndexes {
			return nil
		}
		_, indexErr := tx.Exec(ctx, indexes)
		return indexErr
	})
	if err != nil {
		return fmt.Errorf("create webconsole tables: %w", err)
	}
	return nil
}

// Close closes the connection pool.
func (p *webconsolePg) Close(context.Context) error {
	p.pool.Close()
	return nil
}
