package background

import (
	"context"
	"log/slog"
	"time"
)

func RunEvery(ctx context.Context, interval time.Duration, log *slog.Logger, task func(context.Context) error) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := task(ctx); err != nil && ctx.Err() == nil {
				log.Warn("background task failed", "err", err)
			}
		}
	}
}
