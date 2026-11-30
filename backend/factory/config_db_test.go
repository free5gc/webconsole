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
		wantName string // empty: ReadConfig must fail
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
			require.NotNil(t, cfg.Configuration.Db)
			assert.Equal(t, "mongodb", cfg.Configuration.Db.Type)
			require.NotNil(t, cfg.Configuration.Db.Mongodb)
			assert.Equal(t, tt.wantName, cfg.Configuration.Db.Mongodb.Name)
			assert.Nil(t, cfg.Configuration.Mongodb, "only configuration.db is kept")
		})
	}
}
