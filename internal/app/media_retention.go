package app

import (
	"context"
	"log/slog"
	"time"
)

func runEncryptedRecordingRetention(ctx context.Context, repo interface{ Expire(context.Context) error }) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		sweep, cancel := context.WithTimeout(ctx, 55*time.Second)
		err := repo.Expire(sweep)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("encrypted recording cleanup failed", "event_type", "recording.encrypted.cleanup")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
