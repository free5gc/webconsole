package db

import (
	"fmt"
	"strconv"

	"github.com/free5gc/webconsole/backend/logger"
)

const chargingMethodOnline = "Online"

// QuotaChange is a new quota on an online charging template that was stored
// before with another quota. Dnn and Filter are both empty for slice-level
// charging.
type QuotaChange struct {
	Snssai string
	Dnn    string
	Filter string
	QosRef int
	Quota  string
}

// chargingTemplateKey identifies a template across edits. A flow is identified
// by its slice, DNN and filter: the frontend renumbers qosRef in flow order, so
// adding or removing an earlier flow shifts qosRef of an unchanged flow.
func chargingTemplateKey(snssai, dnn string, qosRef int, filter string) string {
	if dnn == "" || filter == "" {
		dnn, filter = "", ""
	} else {
		qosRef = 0
	}
	return fmt.Sprintf("%s|%s|%d|%s", snssai, dnn, qosRef, filter)
}

func toInt(v interface{}) int {
	switch n := v.(type) {
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	case int:
		return n
	default:
		return 0
	}
}

// OnlineQuotaChanges compares the charging templates stored before a write
// with the entries written. It is shared by the implementations: they apply
// each change to the sessions already charged from the template.
func OnlineQuotaChanges(before []Document, written []ChargingDataEntry) []QuotaChange {
	type template struct{ method, quota string }
	previous := make(map[string]template, len(before))
	for _, t := range before {
		snssai, _ := t["snssai"].(string)
		dnn, _ := t["dnn"].(string)
		filter, _ := t["filter"].(string)
		method, _ := t["chargingMethod"].(string)
		quota, _ := t["quota"].(string)
		previous[chargingTemplateKey(snssai, dnn, toInt(t["qosRef"]), filter)] = template{method, quota}
	}

	var changes []QuotaChange
	for _, cd := range written {
		if method, _ := cd.Doc["chargingMethod"].(string); method != chargingMethodOnline {
			continue
		}
		dnn, filter := cd.Dnn, cd.Filter
		if dnn == "" || filter == "" {
			dnn, filter = "", ""
		}
		old, existed := previous[chargingTemplateKey(cd.Snssai, dnn, cd.QosRef, filter)]
		if !existed || old.method != chargingMethodOnline || old.quota == cd.Quota {
			continue
		}
		if _, err := strconv.ParseInt(cd.Quota, 10, 64); err != nil {
			logger.ProcLog.Errorf("Skip recharge on S-NSSAI %s: invalid quota %q", cd.Snssai, cd.Quota)
			continue
		}
		changes = append(changes, QuotaChange{
			Snssai: cd.Snssai, Dnn: dnn, Filter: filter, QosRef: cd.QosRef, Quota: cd.Quota,
		})
	}
	return changes
}
