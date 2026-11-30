package WebUI

import (
	"errors"

	"github.com/golang-jwt/jwt/v5"

	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/logger"
	"github.com/free5gc/webconsole/backend/webui_context"
)

// dbOp returns the database created at startup (webui_service.Start).
func dbOp() db.WebconsoleDbOperation {
	return webui_context.GetSelf().DB
}

// orNil turns db.ErrNotFound into (nil, nil): the handlers below were written
// against the former MongoDB helper, which reports "no document" that way, and
// they check len(doc) == 0. Keeping that shape keeps their behavior unchanged.
func orNil(doc db.Document, err error) (db.Document, error) {
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	return doc, err
}

// logDbErrors logs err one failure per line, as the handlers did before the
// DB layer: methods that carry on after a failed write return them joined.
func logDbErrors(op string, err error) {
	if err == nil {
		return
	}
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		for _, e := range joined.Unwrap() {
			logger.ProcLog.Errorf("%s err: %+v", op, e)
		}
		return
	}
	logger.ProcLog.Errorf("%s err: %+v", op, err)
}

// tenantScope is the DB-side form of tenantScopedFilter: admin (or no claims,
// or a token without tenantId) is unrestricted.
func tenantScope(claims jwt.MapClaims) db.TenantScope {
	if claims == nil || isAdminClaims(claims) {
		return db.TenantScope{}
	}
	tenantId, _ := getClaimString(claims, "tenantId")
	return db.TenantScope{TenantId: tenantId}
}
