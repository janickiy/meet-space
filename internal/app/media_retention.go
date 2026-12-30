// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package app

import (
	"context"
	"log/slog"
	"time"
)

// runEncryptedRecordingRetention периодически удаляет зашифрованные записи с истёкшим сроком
// хранения.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - repo: хранилище с операцией удаления просроченных записей.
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
