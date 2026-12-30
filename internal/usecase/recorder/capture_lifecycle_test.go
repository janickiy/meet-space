// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package recorder

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/media"
	"github.com/janickiy/meet-space/internal/domain/records"
)

type captureRoute struct{ endpoint string }

// GetOwner возвращает маршрут к тестовому источнику потока записи.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
func (r captureRoute) GetOwner(context.Context, string) (media.Route, error) {
	return media.Route{Endpoint: r.endpoint}, nil
}

type captureStatusRepository struct {
	CompositeRepository
	record  records.Record
	started atomic.Bool
	poll    atomic.Int32
}

// TransitionComposite имитирует успешную смену состояния составной записи.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор записи.
//   - arg3: Токен аренды.
//   - arg4: Следующее состояние.
//   - arg5: Причина перехода при ошибке.
func (*captureStatusRepository) TransitionComposite(context.Context, string, string, string, error) error {
	return nil
}

// FindByUUID моделирует чтение состояния записи с временным сбоем проверки остановки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор записи.
func (r *captureStatusRepository) FindByUUID(context.Context, string) (records.Record, error) {
	record := r.record
	record.Status = records.StatusRecording
	if !r.started.Load() {
		return record, nil
	}
	switch r.poll.Add(1) {
	case 1:
		return records.Record{}, errors.New("temporary test database failure")
	case 2:
		record.Status = records.StatusStopping
	}
	return record, nil
}

// TestCaptureContinuesAfterTemporaryStopPollFailure проверяет продолжение захвата медиа после
// временного сбоя чтения признака остановки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCaptureContinuesAfterTemporaryStopPollFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.WriteString(w, "{\"type\":\"hello\",\"sequence\":1,\"capturedAt\":1000000000}\n")
		w.(http.Flusher).Flush()
		<-req.Context().Done()
	}))
	defer server.Close()

	record := sfuTestRecord(records.ModeComposite)
	repo := &captureStatusRepository{record: record}
	service := NewCompositeService(CompositeOptions{
		Registry:   captureRoute{server.URL},
		Repository: repo,
		Config:     config.CompositeConfig{PollInterval: 100 * time.Millisecond, MaxDuration: time.Minute},
		Publish: func(_ context.Context, _ records.Record, event string) error {
			if event == "recording.started" {
				repo.started.Store(true)
			}
			return nil
		},
	})
	defer service.Wait()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := service.capture(ctx, record, "token", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := repo.poll.Load(); got != 2 {
		t.Fatalf("capture stopped before a successful stop check: %d reads", got)
	}
}

// TestRejectedEgressReleasesIdleBody проверяет закрытие тела простаивающего HTTP-ответа
// при отказе от потока записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRejectedEgressReleasesIdleBody(t *testing.T) {
	headers := make(chan struct{})
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.(http.Flusher).Flush()
		close(headers)
		<-req.Context().Done()
		close(closed)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := NewCompositeService(CompositeOptions{Registry: captureRoute{server.URL}})
	defer s.Wait()
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() { done <- s.capture(ctx, sfuTestRecord(records.ModeAudioOnly), "token", dir) }()
	select {
	case <-headers:
	case <-ctx.Done():
		t.Fatal("egress request did not reach server")
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "(503)") {
			t.Fatalf("capture result: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("capture is still reading the rejected stream")
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("request body connection survived capture")
	}
}
