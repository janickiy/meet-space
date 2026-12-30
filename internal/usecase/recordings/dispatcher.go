// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package recordings

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/records"
	"github.com/janickiy/meet-space/internal/operations"
)

// CommandRepository выдаёт команды и проверяет аренду при фиксации результата.
type CommandRepository interface {
	// ClaimCommand резервирует следующую доступную команду записи с учётом возможности запуска.
	//
	// @Parameters:
	//   - ctx: контекст отмены и предельного времени операции.
	//   - allowStart: можно ли резервировать команды запуска записи.
	ClaimCommand(ctx context.Context, allowStart bool) (records.OutboxCommand, error)
	// CompleteCommand подтверждает принятие арендованной команды.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: арендованная команда очереди записи.
	CompleteCommand(context.Context, records.OutboxCommand) error
	// RetryCommand планирует повторную обработку команды после задержки.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: арендованная команда очереди записи.
	//   - arg3: интервал до следующей попытки обработки команды.
	RetryCommand(context.Context, records.OutboxCommand, time.Duration) error
	// FailCommand изолирует неисправимую команду для разбора.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: арендованная команда очереди записи.
	FailCommand(context.Context, records.OutboxCommand) error
}

// CommandDispatcher передаёт команды из PostgreSQL локальному обработчику воркера.
type CommandDispatcher struct {
	repo     CommandRepository
	handle   func(context.Context, records.Command) error
	canStart func() bool
}

// NewCommandDispatcher создаёт диспетчер очереди команд с проверкой свободной ёмкости для записи.
//
// @Parameters:
//   - repo: очередь команд и операций управления арендой.
//   - handle: функция обработки команды записи.
//   - canStart: проверка наличия ресурсов для запуска новой записи.
func NewCommandDispatcher(repo CommandRepository, handle func(context.Context, records.Command) error, canStart func() bool) *CommandDispatcher {
	return &CommandDispatcher{repo: repo, handle: handle, canStart: canStart}
}

// Run прекращает выборку при остановке фоновых задач воркера.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (d *CommandDispatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		for range 16 {
			if ctx.Err() != nil {
				return
			}
			if err := d.dispatchOne(ctx); err != nil {
				if ctx.Err() == nil && !errors.Is(err, apperrors.ErrNotFound) {
					slog.Error("recording queue operation failed", "error", err)
				}
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// dispatchOne ограничивает время на передачу команды. Дальнейшая запись выполняется независимо и
// защищена собственной арендой в таблице record.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (d *CommandDispatcher) dispatchOne(ctx context.Context) error {
	op, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command, err := d.repo.ClaimCommand(op, d.canStart())
	if err != nil {
		return err
	}
	started := time.Now()
	defer func() { operations.Observe("command", time.Since(started).Seconds()) }()
	operations.State("recording_queue_latency_seconds", max(0, started.Sub(command.CreatedAt).Seconds()))
	err = d.handle(op, records.Command{
		Type: command.CommandType, RecordID: command.RecordID, Reason: command.Reason,
	})

	// Отмена опроса при drain не должна прервать подтверждение уже принятой
	// команды. Если БД недоступна, просроченную аренду подберёт следующая реплика.
	settle, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer done()
	if err == nil {
		return d.repo.CompleteCommand(settle, command)
	}
	if errors.Is(err, records.ErrUnsupportedRecording) {
		if failure := d.repo.FailCommand(settle, command); failure != nil {
			return failure
		}
		operations.Event("recording_command_failed")
		slog.Error("unsupported recording command", "recording_id", command.RecordID, "command", command.CommandType)
		return nil
	}
	delay := time.Second
	if !errors.Is(err, records.ErrRecorderBusy) && !errors.Is(err, context.Canceled) {
		delay = min(30*time.Second, time.Second<<min(5, max(0, command.Attempts-1)))
		slog.Warn("recording command retry", "recording_id", command.RecordID, "command", command.CommandType, "attempt", command.Attempts, "error", err)
	}
	if retryErr := d.repo.RetryCommand(settle, command, delay); retryErr != nil {
		return retryErr
	}
	operations.Event("recording_command_retry")
	return nil
}
