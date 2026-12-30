package postgresql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/free5gc/webconsole/backend/internal/db"
)

// The helpers below reproduce util/mongoapi's RestfulAPI* behavior on a jsonb
// column, so both implementations store the same documents. Table names and
// conditions are constants of this package; values are always parameters.

// querier is a pool or a transaction.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// selectDoc returns the stored document without a MongoDB _id, if one was
// imported with it.
const selectDoc = "SELECT doc - '_id' FROM "

// withFields returns a shallow copy of doc (which may be nil) with fields set,
// so a caller's document is never modified.
func withFields(doc db.Document, fields db.Document) db.Document {
	out := make(db.Document, len(doc)+len(fields))
	for k, v := range doc {
		out[k] = v
	}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

func decode(data []byte) (db.Document, error) {
	if data == nil {
		return nil, nil
	}
	var doc db.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// getOne is RestfulAPIGetOne, with "no record" reported as db.ErrNotFound.
func getOne(ctx context.Context, q querier, table, where string, args ...any) (db.Document, error) {
	var data []byte
	err := q.QueryRow(ctx, selectDoc+table+" WHERE "+where+" ORDER BY id LIMIT 1", args...).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, db.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decode(data)
}

// getOneOrNil is getOne for callers that treat "missing" as an empty record.
func getOneOrNil(ctx context.Context, q querier, table, where string, args ...any) (db.Document, error) {
	doc, err := getOne(ctx, q, table, where, args...)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	return doc, err
}

// list is RestfulAPIGetMany: records in insertion order, nil when none.
func list(ctx context.Context, q querier, table, where string, args ...any) ([]db.Document, error) {
	rows, err := q.Query(ctx, selectDoc+table+" WHERE "+where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []db.Document
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		doc, decodeErr := decode(data)
		if decodeErr != nil {
			return nil, decodeErr
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

func encode(doc db.Document) ([]byte, error) {
	if doc == nil {
		doc = db.Document{}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode document: %w", err)
	}
	return data, nil
}

// insert stores doc as a new record (RestfulAPIPostMany, one record).
func insert(ctx context.Context, q querier, table string, doc db.Document) error {
	data, err := encode(doc)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO "+table+" (doc) VALUES ($1::jsonb)", data)
	return err
}

// lockKey takes the advisory lock of key until the transaction ends. It works
// before any row of the key exists.
func lockKey(ctx context.Context, tx pgx.Tx, key ...any) error {
	data, err := json.Marshal(key)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", string(data))
	return err
}

// putOne is RestfulAPIPutOne: the first record matching where gets the
// top-level fields of doc ($set), or doc is inserted when none matches.
// Concurrent puts of the same key are serialized, so they never insert twice.
func putOne(ctx context.Context, tx pgx.Tx, table, where string, doc db.Document, args ...any) error {
	data, err := encode(doc)
	if err != nil {
		return err
	}
	if err = lockKey(ctx, tx, table, where, args); err != nil {
		return err
	}
	var id int64
	err = tx.QueryRow(ctx, "SELECT id FROM "+table+" WHERE "+where+" ORDER BY id LIMIT 1 FOR UPDATE",
		args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, "INSERT INTO "+table+" (doc) VALUES ($1::jsonb)", data)
		return err
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE "+table+" SET doc = doc || $1::jsonb WHERE id = $2", data, id)
	return err
}

// mergePatch is RestfulAPIMergePatch: the first record matching where is
// JSON-merge-patched (RFC 7386) and the result is $set on it, so top-level
// fields the patch deletes stay stored. No matching record: db.ErrNotFound.
func mergePatch(ctx context.Context, tx pgx.Tx, table, where string, patch db.Document, args ...any) error {
	patchData, err := encode(patch)
	if err != nil {
		return err
	}
	var (
		id       int64
		original []byte
	)
	err = tx.QueryRow(ctx, "SELECT id, doc - '_id' FROM "+table+" WHERE "+where+" ORDER BY id LIMIT 1 FOR UPDATE",
		args...).Scan(&id, &original)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("patch %s: %w", table, db.ErrNotFound)
	}
	if err != nil {
		return err
	}
	merged, err := jsonpatch.MergePatch(original, patchData)
	if err != nil {
		return fmt.Errorf("merge patch: %w", err)
	}
	var object db.Document
	if err = json.Unmarshal(merged, &object); err != nil || object == nil {
		return errors.New("merge patch result is not an object")
	}
	_, err = tx.Exec(ctx, "UPDATE "+table+" SET doc = doc || $1::jsonb WHERE id = $2", merged, id)
	return err
}

// deleteOne is RestfulAPIDeleteOne: removes the first matching record.
func deleteOne(ctx context.Context, q querier, table, where string, args ...any) error {
	_, err := q.Exec(ctx, "DELETE FROM "+table+" WHERE id = (SELECT id FROM "+table+" WHERE "+where+
		" ORDER BY id LIMIT 1 FOR UPDATE)", args...)
	return err
}

// deleteMany is RestfulAPIDeleteMany.
func deleteMany(ctx context.Context, q querier, table, where string, args ...any) error {
	_, err := q.Exec(ctx, "DELETE FROM "+table+" WHERE "+where, args...)
	return err
}

// inTx runs fn in a transaction: all its writes are stored, or none.
func (p *webconsolePg) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, p.pool, fn)
}
