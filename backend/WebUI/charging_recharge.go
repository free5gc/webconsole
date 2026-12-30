package WebUI

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/free5gc/openapi/models"
	"github.com/free5gc/webconsole/backend/logger"
	"github.com/free5gc/webconsole/backend/webui_context"
)

const (
	rechargeTimeout    = 5 * time.Second
	chfRechargePathFmt = "/nchf-convergedcharging/v3/recharging/%s?ratingGroup=%d"
)

// sendChfRecharge asks CHF to re-authorize a rating group after the DB layer
// replaced its balance: CHF sends a ChargingNotify with REAUTHORIZATION
// (TS 32.291 clause 5.2.2.5) so SMF requests quota against the new balance.
// It is a variable so tests can observe the call without a CHF.
var sendChfRecharge = sendRechargeNotification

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
