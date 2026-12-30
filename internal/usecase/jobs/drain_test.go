// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package jobs

import (
	"context"
	"testing"
	"time"

	domain "github.com/janickiy/meet-space/internal/domain/jobs"
)

type emptyQueue struct {
	domain.Repository
	polled chan struct{}
}

// Claim сигнализирует об опросе очереди и имитирует отсутствие заданий.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Вид задания.
//   - arg3: Срок аренды задания.
func (q *emptyQueue) Claim(context.Context, string, time.Duration) (domain.Job, bool, error) {
	close(q.polled)
	return domain.Job{}, false, nil
}

// TestDrainingRunnerWakesIdleWorkers проверяет пробуждение простаивающих
// обработчиков при остановке очереди.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDrainingRunnerWakesIdleWorkers(t *testing.T) {
	q := &emptyQueue{polled: make(chan struct{})}
	r, err := New(q, []Pool{{Kind: "idle", Concurrency: 1, Timeout: time.Second, Handler: Handler{Handle: func(context.Context, domain.Job) error { return nil }}}}, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	go func() { defer close(stopped); r.Run(ctx) }()
	select {
	case <-q.polled:
	case <-time.After(time.Second):
		t.Fatal("no initial poll")
	}
	r.BeginDrain()
	r.BeginDrain()
	select {
	case <-stopped:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("idle runner is still waiting for its polling tick")
	}
}
