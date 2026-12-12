package background_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ticketing-api/internal/background"
)

func TestRunEveryTicksAndStopsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))

		var runs atomic.Int64
		done := make(chan error, 1)
		go func() {
			done <- background.RunEvery(ctx, 30*time.Second, logger, func(context.Context) error {
				runs.Add(1)
				return errors.New("transient failure must not stop the loop")
			})
		}()

		time.Sleep(95 * time.Second)
		synctest.Wait()
		if got := runs.Load(); got != 3 {
			t.Errorf("runs after 95s = %d, want 3", got)
		}

		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("RunEvery() = %v, want nil", err)
			}
		default:
			t.Fatal("RunEvery did not return after cancel")
		}
	})
}
