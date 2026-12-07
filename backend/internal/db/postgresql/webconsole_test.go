package postgresql_test

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/dbtest"
	"github.com/free5gc/webconsole/backend/internal/db/postgresql"
)

// udrMigration creates UDR's tables in the schema of the search_path.
//
//go:embed testdata/udr_001_init.sql
var udrMigration string

const (
	testPlmn = "20893"
	snssai   = "01010203"
)

var (
	setUpOnce sync.Once
	setUpErr  error
	// admin is a direct connection pool on POSTGRESQL_TEST_URL.
	admin *pgxpool.Pool
	store db.WebconsoleDbOperation
	// The tests create these two schemas and drop them at the end; they
	// never touch other schemas.
	udrSchema, wcSchema string
	storeUrl            string
)

func TestMain(m *testing.M) {
	code := m.Run()
	if err := tearDown(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

// connect returns the store under test and the admin pool. It skips the test
// when POSTGRESQL_TEST_URL is not set.
func connect(t *testing.T) (db.WebconsoleDbOperation, *pgxpool.Pool) {
	t.Helper()
	baseUrl := os.Getenv("POSTGRESQL_TEST_URL")
	if baseUrl == "" {
		t.Skip("POSTGRESQL_TEST_URL is not set; skipping PostgreSQL tests")
	}
	setUpOnce.Do(func() { setUpErr = setUp(baseUrl) })
	require.NoError(t, setUpErr, "set up PostgreSQL test schemas")
	return store, admin
}

// setUp creates a UDR schema with UDR's migration applied, and a webconsole
// schema the store uses as its search_path.
func setUp(baseUrl string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var err error
	if admin, err = pgxpool.New(ctx, baseUrl); err != nil {
		return err
	}
	suffix := fmt.Sprintf("%d_%d", os.Getpid(), time.Now().UnixNano())
	udrSchema, wcSchema = "cndi_test_udr_"+suffix, "cndi_test_wc_"+suffix
	for _, s := range []string{udrSchema, wcSchema} {
		if _, err = admin.Exec(ctx, "CREATE SCHEMA "+ident(s)); err != nil {
			return err
		}
	}
	if err = applyUdrMigration(ctx, baseUrl, udrSchema); err != nil {
		return err
	}
	if storeUrl, err = withSearchPath(baseUrl, wcSchema); err != nil {
		return err
	}
	store, err = postgresql.NewWebconsole(ctx,
		&postgresql.Config{Url: storeUrl, UdrSchema: udrSchema, EnsureIndexes: true})
	return err
}

// applyUdrMigration runs UDR's migration the way UDR does: in the schema of
// the search_path. It uses its own connection so that the pool keeps its
// search_path.
func applyUdrMigration(ctx context.Context, baseUrl, schemaName string) error {
	conn, err := pgx.Connect(ctx, baseUrl)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := conn.Close(ctx); closeErr != nil {
			fmt.Fprintf(os.Stderr, "close migration connection: %v\n", closeErr)
		}
	}()
	if _, err = conn.Exec(ctx, "SET search_path TO "+ident(schemaName)); err != nil {
		return err
	}
	if _, err = conn.Exec(ctx, udrMigration); err != nil {
		return fmt.Errorf("apply UDR migration: %w", err)
	}
	return nil
}

func tearDown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var errs []error
	if store != nil {
		if err := store.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("Close: %w", err))
		}
	}
	if admin != nil {
		for _, s := range []string{udrSchema, wcSchema} {
			if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+ident(s)+" CASCADE"); err != nil {
				errs = append(errs, fmt.Errorf("drop schema %s: %w", s, err))
			}
		}
		admin.Close()
	}
	return errors.Join(errs...)
}

func ident(parts ...string) string { return pgx.Identifier(parts).Sanitize() }

// withSearchPath adds search_path to the URL's runtime parameters.
func withSearchPath(rawUrl, schemaName string) (string, error) {
	u, err := url.Parse(rawUrl)
	if err != nil || u.Scheme == "" {
		return "", errors.New("POSTGRESQL_TEST_URL must be a postgres:// URL")
	}
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// newStore returns the store with every table of the test schemas empty
// (UDR's schema version is kept).
func newStore(t *testing.T) db.WebconsoleDbOperation {
	t.Helper()
	s, pool := connect(t)
	ctx := t.Context()
	rows, err := pool.Query(ctx, `SELECT schemaname, tablename FROM pg_tables
		WHERE schemaname IN ($1, $2) AND NOT (schemaname = $1 AND tablename = 'udr_schema_version')`,
		udrSchema, wcSchema)
	require.NoError(t, err)
	var tables []string
	for rows.Next() {
		var schemaName, table string
		require.NoError(t, rows.Scan(&schemaName, &table))
		tables = append(tables, ident(schemaName, table))
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, tables)
	_, err = pool.Exec(ctx, "TRUNCATE "+strings.Join(tables, ", ")+" RESTART IDENTITY")
	require.NoError(t, err)
	return s
}

// assignRatingGroup does what PCF on PostgreSQL does when a session starts:
// it inserts a copy of the charging template with the ratingGroup.
func assignRatingGroup(t *testing.T, ctx context.Context, ueId, quota string, ratingGroup int32) {
	t.Helper()
	_, pool := connect(t)
	table := ident(wcSchema, "policy_ues_charging_data")
	tag, err := pool.Exec(ctx, "INSERT INTO "+table+
		" (doc) SELECT doc || jsonb_build_object('ratingGroup', $3::integer) FROM "+table+
		" WHERE doc ->> 'ueId' = $1 AND doc ->> 'quota' = $2 AND doc ->> 'ratingGroup' IS NULL",
		ueId, quota, ratingGroup)
	require.NoError(t, err)
	require.EqualValues(t, 1, tag.RowsAffected(), "charging template of %s with quota %s", ueId, quota)
}

func TestWebconsoleContract(t *testing.T) {
	dbtest.RunSuite(t, dbtest.Harness{New: newStore, AssignRatingGroup: assignRatingGroup})
}

func TestNewWebconsoleChecksUdrSchema(t *testing.T) {
	_, pool := connect(t)
	ctx := t.Context()

	t.Run("Missing", func(t *testing.T) {
		_, err := postgresql.NewWebconsole(ctx,
			&postgresql.Config{Url: storeUrl, UdrSchema: udrSchema + "_missing"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "apply UDR's PostgreSQL migrations first")
	})
	t.Run("OtherVersion", func(t *testing.T) {
		other := udrSchema + "_v2"
		_, err := pool.Exec(ctx, "CREATE SCHEMA "+ident(other)+"; CREATE TABLE "+ident(other, "udr_schema_version")+
			" (singleton boolean PRIMARY KEY DEFAULT true, version integer NOT NULL); INSERT INTO "+
			ident(other, "udr_schema_version")+" (version) VALUES (2)")
		require.NoError(t, err)
		t.Cleanup(func() {
			_, dropErr := pool.Exec(context.Background(), "DROP SCHEMA "+ident(other)+" CASCADE")
			assert.NoError(t, dropErr)
		})
		_, err = postgresql.NewWebconsole(ctx, &postgresql.Config{Url: storeUrl, UdrSchema: other})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "version 2")
	})
	t.Run("Again", func(t *testing.T) {
		// Tables and indexes exist already (as when PCF or CHF created the
		// policy tables first).
		again, err := postgresql.NewWebconsole(ctx,
			&postgresql.Config{Url: storeUrl, UdrSchema: udrSchema, EnsureIndexes: true})
		require.NoError(t, err)
		require.NoError(t, again.Close(ctx))
	})
}

func TestInvalidUrlHidesPassword(t *testing.T) {
	_, err := postgresql.NewWebconsole(t.Context(),
		&postgresql.Config{Url: "postgres://free5gc:s3cr3t-pw@localhost:notaport/free5gc"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cr3t-pw")
}

func chargingEntry(quota string) db.ChargingDataEntry {
	return db.ChargingDataEntry{
		Doc: db.Document{
			"snssai": snssai, "dnn": "", "filter": "", "qosRef": 1,
			"chargingMethod": "Online", "quota": quota, "unitCost": "1",
		},
		Snssai: snssai,
		QosRef: 1,
		Quota:  quota,
	}
}

func subscriberWith(ueId string, charging ...db.ChargingDataEntry) *db.SubscriberWrite {
	return &db.SubscriberWrite{
		SubscriberKey:                 db.SubscriberKey{UeId: ueId, ServingPlmnId: testPlmn},
		WebAuthenticationSubscription: db.Document{},
		AuthenticationSubscription:    db.Document{},
		AmData:                        db.Document{},
		SmfSelectionData:              db.Document{},
		AmPolicyData:                  db.Document{},
		SmPolicyData:                  db.Document{},
		ChargingData:                  charging,
	}
}

// TestSessionCopyIsLeftToPcf: webconsole writes templates only. The copy PCF
// made for a running session keeps its quota, and stays after the
// subscriber is deleted; PCF and CHF own it.
func TestSessionCopyIsLeftToPcf(t *testing.T) {
	const ue = "imsi-208930000000001"
	s := newStore(t)
	ctx := t.Context()
	events, err := s.CreateSubscriber(ctx, subscriberWith(ue, chargingEntry("1000")))
	require.NoError(t, err)
	require.Empty(t, events)
	assignRatingGroup(t, ctx, ue, "1000", 42)

	writes := []struct {
		name  string
		write func(db.WebconsoleDbOperation, context.Context, *db.SubscriberWrite) ([]db.RechargeEvent, error)
		quota string
	}{
		{"CreateSubscriber", db.WebconsoleDbOperation.CreateSubscriber, "2000"},
		{"ReplaceSubscriber", db.WebconsoleDbOperation.ReplaceSubscriber, "3000"},
	}
	for _, w := range writes {
		name := w.name
		events, err = w.write(s, ctx, subscriberWith(ue, chargingEntry(w.quota)))
		require.NoError(t, err, name)
		assert.Empty(t, events, "%s: no RechargeEvent on PostgreSQL", name)
		got, getErr := s.GetChargingDataByRatingGroup(ctx, ue, 42)
		require.NoError(t, getErr, "%s: session copy kept", name)
		assert.Equal(t, "1000", got["quota"], "%s: session copy keeps its quota", name)
	}

	templates, err := s.ListChargingData(ctx, "Online")
	require.NoError(t, err)
	require.Len(t, templates, 1)
	assert.Equal(t, "3000", templates[0]["quota"])

	key := db.SubscriberKey{UeId: ue, ServingPlmnId: testPlmn}
	sub, err := s.GetSubscriber(ctx, key)
	require.NoError(t, err)
	require.Len(t, sub.ChargingData, 1, "GetSubscriber returns the template, not the session copy")
	assert.Equal(t, "3000", sub.ChargingData[0]["quota"])
	assert.Nil(t, sub.ChargingData[0]["ratingGroup"])

	require.NoError(t, s.DeleteSubscriber(ctx, key, db.TenantScope{}))
	templates, err = s.ListChargingData(ctx, "Online")
	require.NoError(t, err)
	assert.Empty(t, templates)
	_, err = s.GetChargingDataByRatingGroup(ctx, ue, 42)
	assert.NoError(t, err, "session copy left to PCF")
}

// TestTenantScopeKeepsAuthenticationSubscription checks the UDR table the
// interface cannot read back.
func TestTenantScopeKeepsAuthenticationSubscription(t *testing.T) {
	const ue = "imsi-208930000000001"
	s := newStore(t)
	_, pool := connect(t)
	sub := subscriberWith(ue)
	sub.TenantId = "t1"
	_, err := s.CreateSubscriber(t.Context(), sub)
	require.NoError(t, err)
	count := func() int {
		var n int
		require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM "+
			ident(udrSchema, "subscription_authentication")+" WHERE ue_id = $1", ue).Scan(&n))
		return n
	}
	require.Equal(t, 1, count())

	key := db.SubscriberKey{UeId: ue, ServingPlmnId: testPlmn}
	require.NoError(t, s.DeleteSubscriber(t.Context(), key, db.TenantScope{TenantId: "t2"}))
	assert.Equal(t, 1, count(), "DeleteSubscriber scoped to t2")
	require.NoError(t, s.DeleteSubscribers(t.Context(), []db.SubscriberKey{key}, db.TenantScope{TenantId: "t2"}))
	assert.Equal(t, 1, count(), "DeleteSubscribers scoped to t2")
	require.NoError(t, s.DeleteSubscriber(t.Context(), key, db.TenantScope{TenantId: "t1"}))
	assert.Equal(t, 0, count(), "DeleteSubscriber scoped to t1")
}

// TestSliceTemplateWithoutQosRef: webconsole's model omits qosRef 0, so a
// slice-level template is stored without it. Writing the subscriber again
// must update that template, not add a second one (PCF's template lookup
// treats a missing qosRef as 0 too).
func TestSliceTemplateWithoutQosRef(t *testing.T) {
	const ue = "imsi-208930000000001"
	s := newStore(t)
	ctx := t.Context()
	slice := func(quota string) db.ChargingDataEntry {
		return db.ChargingDataEntry{
			Doc: db.Document{
				"snssai": snssai, "dnn": "", "filter": "",
				"chargingMethod": "Online", "quota": quota, "unitCost": "1",
			},
			Snssai: snssai,
			Quota:  quota,
		}
	}
	for _, quota := range []string{"1000", "2000"} {
		_, err := s.CreateSubscriber(ctx, subscriberWith(ue, slice(quota)))
		require.NoError(t, err)
	}
	templates, err := s.ListChargingData(ctx, "Online")
	require.NoError(t, err)
	require.Len(t, templates, 1, "one slice-level template")
	assert.Equal(t, "2000", templates[0]["quota"])
	assert.NotContains(t, templates[0], "qosRef")
}

// TestConcurrentSubscriberWritesDoNotDeadlock runs every multi-table write
// and delete at the same time on overlapping subscribers: the same UE in two
// PLMNs, and batches that list the same UEs in opposite orders. Without the
// per-UE lock taken in sorted order, PostgreSQL aborts some of them with a
// deadlock (SQLSTATE 40P01).
func TestConcurrentSubscriberWritesDoNotDeadlock(t *testing.T) {
	const ue1, ue2 = "imsi-208930000000001", "imsi-208930000000002"
	const plmnA, plmnB = "20893", "46692"
	s := newStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	sub := func(ue, plmn string) *db.SubscriberWrite {
		w := subscriberWith(ue, chargingEntry("1000"))
		w.ServingPlmnId = plmn
		w.SmData = []db.SmDataEntry{{Doc: db.Document{"singleNssai": db.Document{"sst": 1, "sd": "010203"}}}}
		w.FlowRules = []db.Document{{"filter": "1.1.1.1/32", "snssai": snssai, "dnn": "internet"}}
		return w
	}
	patch := func(ue, plmn string) *db.SubscriberPatch {
		return &db.SubscriberPatch{
			SubscriberKey:                 db.SubscriberKey{UeId: ue, ServingPlmnId: plmn},
			WebAuthenticationSubscription: db.Document{"sequenceNumber": "000000000001"},
			AuthenticationSubscription:    db.Document{"sequenceNumber": "000000000001"},
			AmData:                        db.Document{"gpsis": []any{"msisdn-0900000001"}},
			SmfSelectionData:              db.Document{},
			AmPolicyData:                  db.Document{},
			SmPolicyData:                  db.Document{},
		}
	}
	keys := func(k ...db.SubscriberKey) []db.SubscriberKey { return k }
	a1 := db.SubscriberKey{UeId: ue1, ServingPlmnId: plmnA}
	b1 := db.SubscriberKey{UeId: ue1, ServingPlmnId: plmnB}
	a2 := db.SubscriberKey{UeId: ue2, ServingPlmnId: plmnA}

	ops := []func() error{
		func() error { _, err := s.ReplaceSubscriber(ctx, sub(ue1, plmnA)); return err },
		func() error { _, err := s.CreateSubscriber(ctx, sub(ue1, plmnB)); return err },
		func() error { _, err := s.ReplaceSubscriber(ctx, sub(ue2, plmnA)); return err },
		func() error { return s.PatchSubscriber(ctx, patch(ue1, plmnB)) },
		func() error { return s.PatchSubscriber(ctx, patch(ue2, plmnA)) },
		func() error { return s.DeleteSubscriber(ctx, a1, db.TenantScope{}) },
		func() error { return s.DeleteSubscribers(ctx, keys(a1, a2), db.TenantScope{}) },
		func() error { return s.DeleteSubscribers(ctx, keys(a2, b1), db.TenantScope{}) },
	}
	const rounds = 25
	var wg sync.WaitGroup
	errs := make(chan error, len(ops)*rounds)
	for i, op := range ops {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range rounds {
				if err := op(); err != nil {
					errs <- fmt.Errorf("op %d round %d: %w", i, r, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
