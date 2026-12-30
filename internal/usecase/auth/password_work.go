// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package auth

import (
	"context"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

// Argon2 uses 64 MiB per derivation. The API owns one auth Service, so this
// shared budget bounds active password work to 128 MiB without weakening the
// password parameters. Per-IP request limits alone do not bound concurrency.
const maxPasswordWork = 2

// acquirePasswordWork резервирует место для обработки пароля без накопления очереди запросов при
// перегрузке.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (s *Service) acquirePasswordWork(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.passwordWork <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s.passwordWork
			return err
		}
		return nil
	default:
		return apperrors.ErrRateLimited
	}
}

// hashPassword вычисляет хеш пароля только при активном контексте и освобождает занятое место при
// выходе.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - password: пароль пользователя.
func (s *Service) hashPassword(ctx context.Context, password string) (string, error) {
	if err := s.acquirePasswordWork(ctx); err != nil {
		return "", err
	}
	defer func() { <-s.passwordWork }()
	return s.passwords.Hash(password)
}

// verifyPassword сверяет пароль с хешем, пропуская работу при отмене до запуска. Начатое вычисление
// Argon2 прервать нельзя.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - password: пароль пользователя.
//   - encoded: сохранённый хеш пароля с параметрами вычисления.
func (s *Service) verifyPassword(ctx context.Context, password, encoded string) (bool, error) {
	if err := s.acquirePasswordWork(ctx); err != nil {
		return false, err
	}
	defer func() { <-s.passwordWork }()
	return s.passwords.Verify(password, encoded)
}
