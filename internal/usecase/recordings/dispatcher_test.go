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
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/records"
)

type commandQueueFixture struct {
	command   records.OutboxCommand
	claims    int
	result    string
	delay     time.Duration
	settleErr error
}

// ClaimCommand подсчитывает попытки получения команды и возвращает
// подготовленную команду с учётом отмены.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - arg2: Разрешено ли получать команды запуска.
func (q *commandQueueFixture) ClaimCommand(ctx context.Context, _ bool) (records.OutboxCommand, error) {
	q.claims++
	return q.command, ctx.Err()
}

// settle сверяет аренду и допускает только один итог обработки команды.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - cmd: Команда очереди записи.
//   - result: Ожидаемый итог обработки.
func (q *commandQueueFixture) settle(ctx context.Context, cmd records.OutboxCommand, result string) error {
	if q.result != "" || q.command != cmd {
		return errors.New("duplicate settlement or different lease")
	}
	q.result = result
	return errors.Join(q.settleErr, ctx.Err())
}

// CompleteCommand фиксирует успешное завершение тестовой команды.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - cmd: Выполненная команда очереди записи.
func (q *commandQueueFixture) CompleteCommand(ctx context.Context, cmd records.OutboxCommand) error {
	return q.settle(ctx, cmd, "complete")
}

// RetryCommand сохраняет задержку и отмечает команду для повторной доставки.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - cmd: Команда для повторной доставки.
//   - delay: Время до повторной попытки.
func (q *commandQueueFixture) RetryCommand(ctx context.Context, cmd records.OutboxCommand, delay time.Duration) error {
	q.delay = delay
	return q.settle(ctx, cmd, "retry")
}

// FailCommand фиксирует окончательную ошибку команды очереди.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - cmd: Команда, завершившаяся ошибкой.
func (q *commandQueueFixture) FailCommand(ctx context.Context, cmd records.OutboxCommand) error {
	return q.settle(ctx, cmd, "failed")
}

// TestRecordingCommandDelivery проверяет варианты подтверждения, повтора и отказа
// при доставке команд записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingCommandDelivery(t *testing.T) {
	transient := errors.New("temporarily unavailable")
	for _, tc := range []struct {
		name          string
		attempts      int
		handlingError error
		result        string
		delay         time.Duration
	}{
		{"accepted", 1, nil, "complete", 0},
		{"unsupported", 1, records.ErrUnsupportedRecording, "failed", 0},
		{"first retry", 1, transient, "retry", time.Second},
		{"backoff", 4, transient, "retry", 8 * time.Second},
		{"bounded backoff", 100, transient, "retry", 30 * time.Second},
		{"at capacity", 12, records.ErrRecorderBusy, "retry", time.Second},
		{"shutting down", 12, context.Canceled, "retry", time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			q := &commandQueueFixture{command: records.OutboxCommand{
				ID: 9, RecordID: "test-record", CommandType: "record.stop", Reason: "owner_requested", Attempts: tc.attempts,
			}}
			d := NewCommandDispatcher(q, func(op context.Context, cmd records.Command) error {
				if cmd.Type != "record.stop" || cmd.RecordID != q.command.RecordID || cmd.Reason != q.command.Reason {
					t.Fatalf("wrong command: %+v", cmd)
				}
				if _, ok := op.Deadline(); !ok {
					t.Fatal("unbounded delivery")
				}
				stop() // An in-flight command must still be settled during drain.
				return tc.handlingError
			}, func() bool { return true })
			if err := d.dispatchOne(ctx); err != nil {
				t.Fatal(err)
			}
			d.Run(ctx)
			if q.claims != 1 || q.result != tc.result || q.delay != tc.delay {
				t.Fatalf("claims=%d result=%q delay=%s", q.claims, q.result, q.delay)
			}
		})
	}
}

// TestRecordingCommandDoesNotOverwriteLostAcknowledgement проверяет отсутствие повторной фиксации
// при потере подтверждения команды записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingCommandDoesNotOverwriteLostAcknowledgement(t *testing.T) {
	q := &commandQueueFixture{settleErr: records.ErrRecordStateChanged}
	d := NewCommandDispatcher(q, func(context.Context, records.Command) error { return nil }, func() bool { return true })
	if err := d.dispatchOne(t.Context()); !errors.Is(err, q.settleErr) || q.result != "complete" {
		t.Fatalf("unexpected settlement: %s, %v", q.result, err)
	}
}
