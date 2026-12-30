package webui_service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/mocks"
)

func TestConnectDb(t *testing.T) {
	store := mocks.NewMockWebconsoleDbOperation(gomock.NewController(t))
	unavailable := fmt.Errorf("connect: %w", db.ErrUnavailable)
	noSchema := errors.New("missing schema")
	// answers returns the given errors one after the other, the last one again
	// and again, and counts the attempts.
	answers := func(attempts *int, errs ...error) func(context.Context) (db.WebconsoleDbOperation, error) {
		return func(context.Context) (db.WebconsoleDbOperation, error) {
			err := errs[min(*attempts, len(errs)-1)]
			*attempts++
			if err != nil {
				return nil, err
			}
			return store, nil
		}
	}

	t.Run("becomes available", func(t *testing.T) {
		attempts := 0
		got, err := connectDb(t.Context(), time.Millisecond, time.Minute,
			answers(&attempts, unavailable, unavailable, nil))
		require.NoError(t, err)
		require.Equal(t, store, got)
		require.Equal(t, 3, attempts)
	})
	t.Run("other error ends at once", func(t *testing.T) {
		attempts := 0
		_, err := connectDb(t.Context(), time.Millisecond, time.Minute, answers(&attempts, unavailable, noSchema))
		require.ErrorIs(t, err, noSchema)
		require.Equal(t, 2, attempts)
	})
	t.Run("gives up", func(t *testing.T) {
		attempts := 0
		_, err := connectDb(t.Context(), time.Millisecond, 20*time.Millisecond, answers(&attempts, unavailable))
		require.ErrorIs(t, err, db.ErrUnavailable)
		require.Greater(t, attempts, 1)
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		attempts := 0
		_, err := connectDb(ctx, time.Hour, 2*time.Hour, answers(&attempts, unavailable))
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, 1, attempts)
	})
}
