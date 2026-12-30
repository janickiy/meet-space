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
	"github.com/janickiy/meet-space/internal/domain/settings"
	"github.com/janickiy/meet-space/internal/infrastructure/sfu"
	"time"
)

// startMediaSettings периодически обновляет ограничения SFU без чтения БД при каждом подключении.
// При сбое приостанавливает только новые подключения до успешного чтения.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - reader: источник ограничений медиасервера.
//   - engine: диспетчер SFU, применяющий новые ограничения.
func startMediaSettings(ctx context.Context, reader settings.Reader, engine *sfu.Manager) <-chan struct{} {
	// refresh обновляет лимиты SFU и при ошибке чтения приостанавливает приём новых подключений.
	refresh := func() {
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		values, err := reader.Snapshot(check)
		engine.SetAdmissionLimits(values.MediaMaxPeers, values.MediaMaxRooms, err == nil)
	}
	refresh()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refresh()
			}
		}
	}()
	return done
}
