// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package mediaworker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/media"
	"github.com/janickiy/meet-space/internal/infrastructure/sfu"
)

type recordingRegistry struct{ route media.Route }

// RegisterWorker имитирует регистрацию медиаворкера.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Описание медиаворкера.
//   - arg3: Срок регистрации.
func (r recordingRegistry) RegisterWorker(context.Context, media.Worker, time.Duration) error {
	return nil
}

// GetOwner возвращает заранее заданный маршрут владельца комнаты.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
func (r recordingRegistry) GetOwner(context.Context, string) (media.Route, error) {
	return r.route, nil
}

// Renew имитирует продление аренды комнаты.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
//   - arg3: Маршрут текущего владельца.
//   - arg4: Срок продления.
func (r recordingRegistry) Renew(context.Context, string, media.Route, time.Duration) error {
	return nil
}

// Release имитирует освобождение комнаты её владельцем.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
//   - arg3: Маршрут текущего владельца.
func (r recordingRegistry) Release(context.Context, string, media.Route) error { return nil }

// RemoveWorker имитирует удаление обработчика из реестра медиа.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор обработчика.
//   - arg3: Адрес обработчика.
func (r recordingRegistry) RemoveWorker(context.Context, string, string) error { return nil }

// TestDrainWaitsForRecordingOnlyStream проверяет ожидание потока записи без подключений
// участников при завершении работы.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDrainWaitsForRecordingOnlyStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := sfu.NewManager(sfu.Options{Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Shutdown(ctx)
	req := testRecordingEgressRequest()
	cfg := config.MediaConfig{WorkerID: req.Route.WorkerID, WorkerInternalURL: req.Route.Endpoint, WorkerTTL: time.Minute, OwnershipTTL: time.Minute, OperationTimeout: time.Second, InternalSecret: "synthetic"}
	h := NewHandler(cfg, recordingRegistry{req.Route}, nil, nil, engine, nil, logger)
	h.heartbeat(ctx)
	server := httptest.NewServer(h.Routes())
	defer server.Close()

	// subscribe запрашивает подписку на медиапоток конференции с новыми идентификаторами запроса и
	// записи.
	//
	// @Parameters:
	//   - conferenceID: Идентификатор конференции.
	subscribe := func(conferenceID string) *http.Response {
		t.Helper()
		req.ConferenceID = conferenceID
		req.RequestID, req.RecordingID = uuid.NewString(), uuid.NewString()
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/internal/media/egress", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Request-ID", req.RequestID)
		r.Header.Set("Authorization", "Bearer "+cfg.InternalSecret)
		resp, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	roomID := req.ConferenceID
	stream := subscribe(roomID)
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("first stream: %v", stream.Status)
	}
	line, err := bufio.NewReader(stream.Body).ReadBytes('\n')
	var frame media.EgressFrame
	if err != nil || json.Unmarshal(line, &frame) != nil || frame.Type != "hello" {
		t.Fatalf("first frame: %s (%v)", line, err)
	}
	duplicate := subscribe(roomID)
	duplicate.Body.Close()
	if duplicate.StatusCode != http.StatusConflict {
		t.Fatalf("second stream for same conference: %v", duplicate.Status)
	}
	h.BeginDrain()
	if n := h.ActiveRooms(); n != 1 {
		t.Errorf("active with one recording and no participants: %d", n)
	}
	next := subscribe(uuid.NewString())
	next.Body.Close()
	if next.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("new stream during drain: %v", next.Status)
	}
	stream.Body.Close()
	for h.ActiveRooms() != 0 || engine.Snapshot().RecordingOutputs != 0 {
		select {
		case <-ctx.Done():
			t.Fatal("stream or recording room survived close")
		case <-time.After(time.Millisecond):
		}
	}
}
