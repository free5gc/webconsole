package db_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/free5gc/webconsole/backend/internal/db"
)

func TestOnlineQuotaChanges(t *testing.T) {
	const slice, dnn, filter = "01010203", "internet", "1.1.1.1/32"
	stored := func(method, quota, dnn, filter string, qosRef interface{}) db.Document {
		return db.Document{
			"snssai": slice, "dnn": dnn, "filter": filter, "qosRef": qosRef,
			"chargingMethod": method, "quota": quota,
		}
	}
	entry := func(method, quota, dnn, filter string, qosRef int) db.ChargingDataEntry {
		return db.ChargingDataEntry{
			Doc:    db.Document{"chargingMethod": method},
			Snssai: slice, Dnn: dnn, Filter: filter, QosRef: qosRef, Quota: quota,
		}
	}
	for _, tc := range []struct {
		name   string
		before []db.Document
		entry  db.ChargingDataEntry
		want   []db.QuotaChange
	}{
		{
			name:   "slice quota changed, qosRef 0 not stored",
			before: []db.Document{stored("Online", "100", "", "", nil)},
			entry:  entry("Online", "1000", "", "", 0),
			want:   []db.QuotaChange{{Snssai: slice, Quota: "1000"}},
		},
		{
			// The frontend renumbers qosRef when an earlier flow is added.
			name:   "renumbered flow",
			before: []db.Document{stored("Online", "100", dnn, filter, float64(1))},
			entry:  entry("Online", "900", dnn, filter, 2),
			want:   []db.QuotaChange{{Snssai: slice, Dnn: dnn, Filter: filter, QosRef: 2, Quota: "900"}},
		},
		{
			name:   "another slice-level qosRef",
			before: []db.Document{stored("Online", "100", "", "", int32(1))},
			entry:  entry("Online", "900", "", "", 2),
		},
		{
			name:   "same quota",
			before: []db.Document{stored("Online", "500", "", "", nil)},
			entry:  entry("Online", "500", "", "", 0),
		},
		{
			name:   "new template",
			before: nil,
			entry:  entry("Online", "500", "", "", 0),
		},
		{
			name:   "now offline",
			before: []db.Document{stored("Online", "500", "", "", nil)},
			entry:  entry("Offline", "0", "", "", 0),
		},
		{
			name:   "was offline",
			before: []db.Document{stored("Offline", "0", "", "", nil)},
			entry:  entry("Online", "500", "", "", 0),
		},
		{
			name:   "invalid quota",
			before: []db.Document{stored("Online", "500", "", "", nil)},
			entry:  entry("Online", "x", "", "", 0),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, db.OnlineQuotaChanges(tc.before, []db.ChargingDataEntry{tc.entry}))
		})
	}
}
