// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package operations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// checkDrain сверяет статус завершения работы и число активных задач в служебном HTTP-ответе.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - r: Тестовая среда сервиса.
//   - method: Метод HTTP-запроса.
//   - draining: Ожидаемый признак завершения работы.
//   - active: Ожидаемое число активных задач.
func checkDrain(t *testing.T, r *Runtime, method string, draining bool, active int) {
	t.Helper()
	req := httptest.NewRequest(method, "/operations/drain", nil)
	req.Header.Set("Authorization", "Bearer "+r.Config.MetricsSecret)
	w := httptest.NewRecorder()
	r.DrainStatus(w, req)
	var got struct {
		Draining bool
		Active   int
		Ready    bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK ||
		got.Draining != draining || got.Active != active || got.Ready == draining {
		t.Fatalf("%s drain: code=%d body=%s, want draining=%t active=%d", method, w.Code, w.Body, draining, active)
	}
}

// TestAdminRequestsParticipateInDrain проверяет учёт административных
// запросов при завершении работы.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAdminRequestsParticipateInDrain(t *testing.T) {
	r := &Runtime{}
	r.Config.MetricsSecret = strings.Repeat("x", 32)
	r.ready.Store(true)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	handler := r.AdminHandler(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/first" {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	go func() {
		defer close(done)
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/first", nil))
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkDrain(t, r, "GET", false, 1)
	checkDrain(t, r, "POST", true, 1)
	for path, want := range map[string]int{"/health": 200, "/api/v1/admin/auth/me": 503} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", path, w.Code, want)
		}
	}
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkDrain(t, r, "GET", true, 0)
}

// TestDrainWaitsForMaintenanceAndAcceptedWork проверяет ожидание служебных операций и уже
// принятых задач при остановке.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDrainWaitsForMaintenanceAndAcceptedWork(t *testing.T) {
	r := &Runtime{}
	r.Config.MetricsSecret = strings.Repeat("x", 32)
	r.ready.Store(true)
	accepted := 1
	r.ConfigureDrain(nil, func() int { return accepted })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopping := make(chan struct{})
	release := make(chan struct{})
	r.StartMaintenance(ctx, func(ctx context.Context) { <-ctx.Done() }, func(loop context.Context) {
		<-loop.Done()
		close(stopping)
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	checkDrain(t, r, "GET", false, 1)
	checkDrain(t, r, "POST", true, 2)
	select {
	case <-stopping:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkDrain(t, r, "POST", true, 2)
	expired, stop := context.WithCancel(ctx)
	stop()
	if err := r.WaitMaintenance(expired); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait: %v", err)
	}
	close(release)
	if err := r.WaitMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	checkDrain(t, r, "GET", true, 1)
	accepted = 0
	checkDrain(t, r, "GET", true, 0)
}

// TestDrainStatusDuringAdmissionShutdown проверяет статус завершения работы во время
// прекращения приёма новых задач.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDrainStatusDuringAdmissionShutdown(t *testing.T) {
	r := &Runtime{}
	r.Config.MetricsSecret = strings.Repeat("x", 32)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.ConfigureDrain(func() {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}, nil)
	go func() {
		defer close(done)
		req := httptest.NewRequest("POST", "/operations/drain", nil)
		req.Header.Set("Authorization", "Bearer "+r.Config.MetricsSecret)
		r.DrainStatus(httptest.NewRecorder(), req)
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkDrain(t, r, "GET", true, 1)
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkDrain(t, r, "GET", true, 0)
}
