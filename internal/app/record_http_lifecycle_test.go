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
	"net"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/operations"
)

type observedShutdown struct {
	context.Context
	observed chan struct{}
}

// Done сообщает о начале ожидания остановки и возвращает канал отмены.
func (c observedShutdown) Done() <-chan struct{} {
	select {
	case c.observed <- struct{}{}:
	default:
	}
	return c.Context.Done()
}

// TestRecordHTTPBindFailureDoesNotWaitForShutdown проверяет немедленный возврат ошибки
// привязки порта сервера записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordHTTPBindFailureDoesNotWaitForShutdown(t *testing.T) {
	occupied, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := observedShutdown{parent, make(chan struct{}, 1)}
	ops := operations.New("record-worker", "test", config.OperationsConfig{ShutdownTimeout: time.Second}, nil)
	for range 4 {
		if err := serveWorkerHTTP(ctx, occupied.Addr().(*net.TCPAddr).Port, ops); err == nil {
			t.Fatal("expected listener error")
		}
	}
	select {
	case <-ctx.observed:
		t.Fatal("failed listener left a shutdown observer on the parent context")
	case <-time.After(100 * time.Millisecond):
	}
}
