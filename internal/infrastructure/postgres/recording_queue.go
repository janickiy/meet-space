// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/records"
	"gorm.io/gorm"
)

// CheckQueue проверяет схему и права воркера без резервирования команды.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (r *ConferenceRecordingRepository) CheckQueue(ctx context.Context) error {
	return r.db.WithContext(ctx).Exec(`SELECT attempts, failed_at, published_at, claim_token, claimed_until
		FROM recording_outbox WHERE false FOR UPDATE`).Error
}

// ClaimCommand атомарно арендует команду. Пока start не подтверждён, его нельзя обойти даже при
// отложенной попытке или блокировке другой репликой.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - allowStart: можно ли резервировать команды запуска записи.
func (r *ConferenceRecordingRepository) ClaimCommand(ctx context.Context, allowStart bool) (RecordingOutbox, error) {
	var out RecordingOutbox
	result := r.db.WithContext(ctx).Raw(`WITH next_command AS (
		SELECT o.id FROM recording_outbox o
		WHERE o.published_at IS NULL AND o.failed_at IS NULL
		  AND (? OR o.command_type = 'record.stop')
		  AND (o.claimed_until IS NULL OR o.claimed_until <= statement_timestamp())
		  AND NOT EXISTS (
			SELECT 1 FROM recording_outbox prev
			WHERE prev.record_id = o.record_id AND prev.id < o.id
			  AND prev.published_at IS NULL AND prev.failed_at IS NULL
		  )
		ORDER BY o.id LIMIT 1 FOR UPDATE OF o SKIP LOCKED
	)
	UPDATE recording_outbox AS q
	SET claim_token = ?, claimed_until = clock_timestamp() + interval '15 seconds',
		attempts = attempts + 1
	FROM next_command WHERE q.id = next_command.id
	RETURNING q.*`, allowStart, uuid.NewString()).Scan(&out)
	if result.Error != nil {
		return out, result.Error
	}
	if result.RowsAffected == 0 {
		return out, apperrors.ErrNotFound
	}
	return out, nil
}

// settleCommand обновляет результат обработки команды только от имени владельца действующей аренды.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - command: арендованная команда очереди записи.
//   - updates: поля команды, изменяемые по результату обработки.
func (r *ConferenceRecordingRepository) settleCommand(ctx context.Context, command RecordingOutbox, updates map[string]any) error {
	updates["claim_token"] = nil
	result := r.db.WithContext(ctx).Model(&RecordingOutbox{}).
		Where("id = ? AND claim_token = ? AND claimed_until > clock_timestamp()", command.ID, command.ClaimToken).
		Where("published_at IS NULL AND failed_at IS NULL").Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return records.ErrRecordStateChanged
	}
	return nil
}

// CompleteCommand подтверждает принятие команды, а не окончание обработки видео.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - command: арендованная команда очереди записи.
func (r *ConferenceRecordingRepository) CompleteCommand(ctx context.Context, command RecordingOutbox) error {
	return r.settleCommand(ctx, command, map[string]any{"published_at": gorm.Expr("clock_timestamp()"), "claimed_until": nil})
}

// RetryCommand освобождает команду с задержкой, отсчитываемой по часам PostgreSQL.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - command: арендованная команда очереди записи.
//   - delay: интервал до следующей попытки обработки команды.
func (r *ConferenceRecordingRepository) RetryCommand(ctx context.Context, command RecordingOutbox, delay time.Duration) error {
	return r.settleCommand(ctx, command, map[string]any{
		"claimed_until": gorm.Expr("clock_timestamp() + (? * interval '1 millisecond')", delay.Milliseconds()),
	})
}

// FailCommand изолирует несовместимую команду для разбора оператором.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - command: арендованная команда очереди записи.
func (r *ConferenceRecordingRepository) FailCommand(ctx context.Context, command RecordingOutbox) error {
	return r.settleCommand(ctx, command, map[string]any{"failed_at": gorm.Expr("clock_timestamp()"), "claimed_until": nil})
}
