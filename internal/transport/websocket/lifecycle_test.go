// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package websocket

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/config"
	domain "github.com/janickiy/meet-space/internal/domain/realtime"
)

type pendingMedia struct {
	started chan struct{}
	release chan struct{}
}

// Handle удерживает обработку медиакоманды до отмены или явного разрешения продолжить.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - arg2: Сеанс участника.
//   - arg3: Срок действия авторизации.
//   - arg4: Команда медиасервиса.
func (m pendingMedia) Handle(ctx context.Context, _ domain.Session, _ time.Time, _ domain.Envelope) error {
	close(m.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.release:
		return nil
	}
}

// TestConferenceStopCancelsMediaCommand проверяет отмену выполняемой медиакоманды при
// остановке подключения к конференции.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestConferenceStopCancelsMediaCommand(t *testing.T) {
	media := pendingMedia{started: make(chan struct{}), release: make(chan struct{})}
	c := queueClient()
	c.handler.SetMedia(media)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.handleMedia(domain.Event("media.offer", "test-room", nil))
	}()
	defer func() { close(media.release); <-done }()
	<-media.started
	c.Stop("server_shutdown")
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("media command still holds the closed WebSocket")
	}
}

type pendingTicket struct {
	Tickets
	started chan struct{}
	release chan struct{}
}

// ConsumeTicket приостанавливает погашение билета до отмены запроса или сигнала теста.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - arg2: Одноразовый билет.
//   - arg3: Идентификатор конференции.
func (t pendingTicket) ConsumeTicket(ctx context.Context, _, _ string) (domain.Identity, error) {
	close(t.started)
	select {
	case <-ctx.Done():
	case <-t.release:
	}
	return domain.Identity{}, context.Canceled
}

// TestUserSocketShutdownHonorsDeadlineDuringHandshake проверяет соблюдение срока остановки
// пользовательского WebSocket во время установления связи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestUserSocketShutdownHonorsDeadlineDuringHandshake(t *testing.T) {
	tickets := pendingTicket{started: make(chan struct{}), release: make(chan struct{})}
	h := NewUserHandler(nil, tickets, nil, config.RealtimeConfig{}, nil, nil, nil)
	router := gin.New()
	h.RegisterRoutes(router)
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ws?ticket="+strings.Repeat("x", 43), nil)
		router.ServeHTTP(httptest.NewRecorder(), req)
	}()
	<-tickets.started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- h.ShutdownContext(ctx) }()
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("shutdown error = %v", err)
		}
	case <-time.After(time.Second):
		t.Error("shutdown waited past caller cancellation")
	}
	close(tickets.release)
	<-done
	if err := h.ShutdownContext(t.Context()); err != nil || h.LocalCount() != 0 {
		t.Fatalf("final shutdown = %v, reserved = %d", err, h.LocalCount())
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ws", nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("new connection after shutdown returned %d", resp.Code)
	}
}
