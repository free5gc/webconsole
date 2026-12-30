package webui_service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/logger"
)

const (
	// dbRetryInterval is the time between two attempts to connect.
	dbRetryInterval = time.Second
	// dbRetryLimit is how long an unavailable database is waited for.
	dbRetryLimit = time.Minute
)

// connectDb calls open until it succeeds. It tries again only while the
// database is unavailable (db.ErrUnavailable), for at most limit; any other
// error, such as a missing schema, is returned at once.
func connectDb(
	ctx context.Context, interval, limit time.Duration,
	open func(context.Context) (db.WebconsoleDbOperation, error),
) (db.WebconsoleDbOperation, error) {
	deadline := time.Now().Add(limit)
	for attempt := 1; ; attempt++ {
		dbOp, err := open(ctx)
		if err == nil {
			return dbOp, nil
		}
		if !errors.Is(err, db.ErrUnavailable) {
			return nil, err
		}
		if !time.Now().Add(interval).Before(deadline) {
			return nil, fmt.Errorf("gave up after %d attempts: %w", attempt, err)
		}
		// One line per attempt: pgx lists the addresses it tried on several.
		logger.InitLog.Warnf("Database not ready (attempt %d), next attempt in %v: %s",
			attempt, interval, strings.Join(strings.Fields(err.Error()), " "))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
	}
}
