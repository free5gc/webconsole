package WebUI

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/free5gc/openapi/models"
	"github.com/free5gc/util/mongoapi"
	"github.com/free5gc/webconsole/backend/factory"
	"github.com/free5gc/webconsole/backend/logger"
	"github.com/free5gc/webconsole/backend/webui_context"
)

const (
	rechargeTimeout      = 5 * time.Second
	rechargeCASAttempts  = 8
	chfRechargePathFmt   = "/nchf-convergedcharging/v3/recharging/%s?ratingGroup=%d"
	chargingTemplateKeys = "%s|%s|%d|%s"
)

// chargingDatabase returns the database that holds policyData collections.
var chargingDatabase = func() *mongo.Database {
	return mongoapi.Client.Database(factory.WebuiConfig.Configuration.Mongodb.Name)
}

// sendChfRecharge asks CHF to re-authorize a rating group. It is a variable so
// tests can observe the call without a CHF.
var sendChfRecharge = sendRechargeNotification

type chargingTemplateSnapshot struct {
	method string
	quota  string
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
	return fmt.Sprintf(chargingTemplateKeys, snssai, dnn, qosRef, filter)
}

// snapshotChargingTemplates records the subscriber's charging templates before
// they are rewritten, so online quota changes can be detected afterwards.
func snapshotChargingTemplates(ueId, servingPlmnId string) map[string]chargingTemplateSnapshot {
	snapshot := make(map[string]chargingTemplateSnapshot)
	templates, err := mongoapi.RestfulAPIGetMany(chargingDataColl,
		bson.M{"ueId": ueId, "servingPlmnId": servingPlmnId, "ratingGroup": nil})
	if err != nil {
		logger.ProcLog.Errorf("Read charging templates before update: %v", err)
		return snapshot
	}
	for _, t := range templates {
		snssai, _ := t["snssai"].(string)
		dnn, _ := t["dnn"].(string)
		filter, _ := t["filter"].(string)
		method, _ := t["chargingMethod"].(string)
		quota, _ := t["quota"].(string)
		snapshot[chargingTemplateKey(snssai, dnn, toInt(t["qosRef"]), filter)] = chargingTemplateSnapshot{
			method: method, quota: quota,
		}
	}
	return snapshot
}

func toInt(v any) int {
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

// rechargeActiveSessions applies an online quota change to the sessions already
// charged from the changed template. PCF copies the template into a per-session
// record (with a rating group) that CHF's ABMF debits; changing only the
// template would leave active sessions on the old balance. After the balance is
// replaced, CHF is asked to send a ChargingNotify with REAUTHORIZATION
// (TS 32.291 clause 5.2.2.5) so SMF requests quota against the new balance.
func rechargeActiveSessions(
	ueId, servingPlmnId string, before map[string]chargingTemplateSnapshot, charging []ChargingData,
) {
	for _, data := range charging {
		if data.ChargingMethod != ChargingOnline {
			continue
		}
		dnn, flowFilter := data.Dnn, data.Filter
		if dnn == "" || flowFilter == "" {
			dnn, flowFilter = "", ""
		}
		previous, existed := before[chargingTemplateKey(data.Snssai, dnn, data.QosRef, flowFilter)]
		if !existed || previous.method != ChargingOnline || previous.quota == data.Quota {
			continue
		}
		if _, err := strconv.ParseInt(data.Quota, 10, 64); err != nil {
			logger.ProcLog.Errorf("Skip recharge for UE %s: invalid quota %q", ueId, data.Quota)
			continue
		}
		sessionFilter := bson.M{
			"ueId": ueId, "servingPlmnId": servingPlmnId,
			"snssai": data.Snssai, "dnn": dnn, "filter": flowFilter,
			"ratingGroup": bson.M{"$ne": nil},
		}
		// Session copies keep the qosRef of the template they were made from,
		// which may differ from the renumbered one; match flows without it.
		if flowFilter == "" {
			sessionFilter["qosRef"] = data.QosRef
			if data.QosRef == 0 {
				sessionFilter["qosRef"] = bson.M{"$in": bson.A{nil, 0}}
			}
		}
		sessions, err := findChargedSessions(sessionFilter)
		if err != nil {
			logger.ProcLog.Errorf("Find charged sessions for UE %s: %v", ueId, err)
			continue
		}
		for _, session := range sessions {
			ratingGroup, ok := session["ratingGroup"].(int32)
			if !ok {
				continue
			}
			if err = replaceSessionQuota(session["_id"], session["quota"], data.Quota); err != nil {
				logger.ProcLog.Errorf("Recharge UE %s rating group %d: %v", ueId, ratingGroup, err)
				continue
			}
			go sendChfRecharge(ueId, ratingGroup)
		}
	}
}

// findChargedSessions returns session charging records including their _id,
// which RestfulAPIGetMany strips.
func findChargedSessions(filter bson.M) ([]bson.M, error) {
	ctx, cancel := context.WithTimeout(context.Background(), rechargeTimeout)
	defer cancel()
	cur, err := chargingDatabase().Collection(chargingDataColl).Find(ctx, filter)
	if err != nil {
		return nil, err
	}
	var sessions []bson.M
	if err = cur.All(ctx, &sessions); err != nil {
		return nil, err
	}
	return sessions, nil
}

// replaceSessionQuota sets the balance with compare-and-swap on the previous
// value, so a debit CHF is writing at the same time is retried by CHF rather
// than silently lost, and a released session is never recreated.
func replaceSessionQuota(id, current any, quota string) error {
	coll := chargingDatabase().Collection(chargingDataColl)
	for range rechargeCASAttempts {
		ctx, cancel := context.WithTimeout(context.Background(), rechargeTimeout)
		result, err := coll.UpdateOne(ctx, bson.M{"_id": id, "quota": current},
			bson.M{"$set": bson.M{"quota": quota}})
		if err != nil {
			cancel()
			return err
		}
		if result.MatchedCount == 1 {
			cancel()
			return nil
		}
		var latest bson.M
		err = coll.FindOne(ctx, bson.M{"_id": id}).Decode(&latest)
		cancel()
		if err != nil {
			// The session was released in the meantime: nothing to recharge.
			return err
		}
		current = latest["quota"]
	}
	return fmt.Errorf("session balance changed too often")
}

func sendRechargeNotification(ueId string, rg int32) {
	logger.ProcLog.Infof("Notify CHF of a quota change for UE %s rating group %d", ueId, rg)
	webuiSelf := webui_context.GetSelf()
	profiles, err := webui_context.SendSearchNFInstances(models.Nrf_NFMgmt_NFType_CHF)
	if err != nil {
		logger.ProcLog.Errorf("Discover CHF for recharge: %v", err)
		return
	}
	apiRoot := ""
	for i := range profiles {
		if apiRoot = webui_context.GetNfServiceApiRoot(
			&profiles[i], models.Nrf_NFMgmt_ServiceName_NCHF_CONVERGEDCHARGING); apiRoot != "" {
			break
		}
	}
	if apiRoot == "" {
		logger.ProcLog.Errorf("No CHF offers %s for recharge", models.Nrf_NFMgmt_ServiceName_NCHF_CONVERGEDCHARGING)
		return
	}
	tokenCtx, pd, err := webuiSelf.GetTokenCtx(
		models.Nrf_NFMgmt_ServiceName_NCHF_CONVERGEDCHARGING, models.Nrf_NFMgmt_NFType_CHF)
	if err != nil {
		logger.ProcLog.Errorf("GetTokenCtx for CHF recharge: %v %+v", err, pd)
		return
	}
	if err = putRecharge(tokenCtx, apiRoot, ueId, rg, webuiSelf.RequestBindToken); err != nil {
		logger.ProcLog.Errorf("CHF recharge for UE %s rating group %d: %v", ueId, rg, err)
	}
}

func putRecharge(
	tokenCtx context.Context, apiRoot, ueId string, rg int32,
	bindToken func(*http.Request, context.Context) error,
) error {
	ctx, cancel := context.WithTimeout(tokenCtx, rechargeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		apiRoot+fmt.Sprintf(chfRechargePathFmt, url.PathEscape(ueId), rg), http.NoBody)
	if err != nil {
		return err
	}
	if err = bindToken(req, tokenCtx); err != nil {
		return err
	}
	// Use the SBI client: CHF may serve https with a self-signed certificate.
	rsp, err := httpsClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := rsp.Body.Close(); closeErr != nil {
			logger.ProcLog.Error(closeErr)
		}
	}()
	if rsp.StatusCode != http.StatusNoContent && rsp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP status %d", rsp.StatusCode)
	}
	return nil
}
