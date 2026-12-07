package factory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/free5gc/webconsole/backend/factory"
)

const (
	cfgHead = `info:
  version: 1.0.3
configuration:
  nrfUri: http://127.0.0.10:8000
  billingServer:
    enable: true
    hostIPv4: 127.0.0.1
    listenPort: 2121
    portRange:
      start: 2123
      end: 2130
    basePath: /tmp/webconsole
`
	cfgLogger = `logger:
  enable: true
  level: info
  reportCaller: false
`
	cfgNewDb = `  db:
    type: mongodb
    mongodb:
      name: newdb
      url: mongodb://new:27017
`
	cfgOldDb = `  mongodb:
    name: olddb
    url: mongodb://old:27017
`
	cfgPgDb = `  db:
    type: postgresql
    ensureIndexes: true
    postgresql:
      url: postgresql://free5gc@pg:5432/free5gc
      udrSchema: udr_test
`
	pgUrl = "postgresql://free5gc@pg:5432/free5gc"
)

func writeConfig(t *testing.T, dbPart string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "webuicfg.yaml")
	require.NoError(t, os.WriteFile(path, []byte(cfgHead+dbPart+cfgLogger), 0o600))
	return path
}

func TestReadConfigDb(t *testing.T) {
	tests := []struct {
		name     string
		dbPart   string
		wantName string // MongoDB name, or pgUrl for PostgreSQL; empty: ReadConfig must fail
	}{
		{name: "db block", dbPart: cfgNewDb, wantName: "newdb"},
		{name: "deprecated mongodb block", dbPart: cfgOldDb, wantName: "olddb"},
		{name: "both blocks, db wins", dbPart: cfgNewDb + cfgOldDb, wantName: "newdb"},
		{
			name:     "db block with an incomplete leftover mongodb block",
			dbPart:   cfgNewDb + "  mongodb:\n    name: olddb\n",
			wantName: "newdb",
		},
		{name: "incomplete deprecated mongodb block", dbPart: "  mongodb:\n    name: olddb\n"},
		{name: "no database"},
		{name: "db.mongodb missing", dbPart: "  db:\n    type: mongodb\n"},
		{name: "unsupported db.type", dbPart: "  db:\n    type: postgres\n"},
		{name: "db.mongodb.url missing", dbPart: "  db:\n    type: mongodb\n    mongodb:\n      name: newdb\n"},
		{name: "postgresql", dbPart: cfgPgDb, wantName: pgUrl},
		{name: "postgresql, deprecated mongodb block ignored", dbPart: cfgPgDb + cfgOldDb, wantName: pgUrl},
		{
			name:     "postgresql with an incomplete leftover db.mongodb block",
			dbPart:   cfgPgDb + "    mongodb:\n      name: newdb\n",
			wantName: pgUrl,
		},
		{
			name:     "mongodb with an incomplete leftover db.postgresql block",
			dbPart:   cfgNewDb + "    postgresql:\n      udrSchema: udr\n",
			wantName: "newdb",
		},
		{name: "db.postgresql missing", dbPart: "  db:\n    type: postgresql\n"},
		{
			name:   "db.postgresql.url missing",
			dbPart: "  db:\n    type: postgresql\n    postgresql:\n      udrSchema: udr\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.dbPart)
			var (
				cfg *factory.Config
				err error
			)
			require.NotPanics(t, func() { cfg, err = factory.ReadConfig(path) })
			if tt.wantName == "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			dbCfg := cfg.Configuration.Db
			require.NotNil(t, dbCfg)
			assert.Nil(t, cfg.Configuration.Mongodb, "only configuration.db is kept")
			if tt.wantName == pgUrl {
				assert.Equal(t, "postgresql", dbCfg.Type)
				require.NotNil(t, dbCfg.Postgresql)
				assert.Equal(t, pgUrl, dbCfg.Postgresql.Url)
				assert.Equal(t, "udr_test", dbCfg.Postgresql.UdrSchema)
				assert.True(t, dbCfg.EnsureIndexes, "db.ensureIndexes, as in PCF and CHF")
				assert.Nil(t, dbCfg.Mongodb, "the db block of the other type is dropped")
				return
			}
			assert.Equal(t, "mongodb", dbCfg.Type)
			require.NotNil(t, dbCfg.Mongodb)
			assert.Equal(t, tt.wantName, dbCfg.Mongodb.Name)
			assert.Nil(t, dbCfg.Postgresql, "the db block of the other type is dropped")
		})
	}
}
