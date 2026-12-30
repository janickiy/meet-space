// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package s3

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNewClientClosesIdleConnectionsOnError проверяет закрытие простаивающих соединений при
// ошибке создания клиента S3.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestNewClientClosesIdleConnectionsOnError(t *testing.T) {
	endpoint, assertClosed := s3LifecycleServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "<Error><Code>AccessDenied</Code></Error>")
	}))
	for range 12 {
		if _, err := NewClient(t.Context(), endpoint, "example", "example", "fixtures", false); err == nil {
			t.Fatal("expected bucket check to fail")
		}
	}
	assertClosed()
}

// TestClientCloseReleasesIdleConnections проверяет освобождение простаивающих
// соединений при закрытии клиента S3.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestClientCloseReleasesIdleConnections(t *testing.T) {
	endpoint, assertClosed := s3LifecycleServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Has("location") {
			fmt.Fprint(w, "<LocationConstraint>us-east-1</LocationConstraint>")
		}
	}))
	client, err := NewClient(t.Context(), endpoint, "example", "example", "fixtures", false)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	assertClosed()
}

// s3LifecycleServer запускает тестовый HTTP-сервер с учётом открытых и закрытых соединений.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - handler: Обработчик запросов S3.
func s3LifecycleServer(t *testing.T, handler http.Handler) (string, func()) {
	t.Helper()
	var opened, closed atomic.Int32
	server := httptest.NewUnstartedServer(handler)
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			opened.Add(1)
		case http.StateClosed:
			closed.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://"), func() {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for opened.Load() > closed.Load() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if opened.Load() == 0 || opened.Load() != closed.Load() {
			t.Fatalf("connections after cleanup: opened=%d closed=%d", opened.Load(), closed.Load())
		}
	}
}
