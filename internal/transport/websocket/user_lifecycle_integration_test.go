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
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	ws "github.com/gorilla/websocket"
	"github.com/janickiy/meet-space/internal/config"
	domain "github.com/janickiy/meet-space/internal/domain/realtime"
	redisinfra "github.com/janickiy/meet-space/internal/infrastructure/redis"
)

type socketTestAccount struct{}

// Account имитирует активный аккаунт при проверке повторного подключения.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
func (socketTestAccount) Account(context.Context, string) error { return nil }

// TestUserSocketReconnectAndShutdownReleasePresence проверяет очистку присутствия пользователя в
// Redis при переподключении и остановке WebSocket.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestUserSocketReconnectAndShutdownReleasePresence(t *testing.T) {
	addr := os.Getenv("MEETSPACE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires disposable Redis via MEETSPACE_TEST_REDIS_ADDR")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client, err := redisinfra.NewClient(ctx, addr, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ns, user := "audit:"+uuid.NewString(), uuid.NewString()
	store := redisinfra.NewRealtimeStore(client, ns)
	bus := redisinfra.NewNotificationBus(client, ns)
	presence := redisinfra.NewUserPresence(client, ns, time.Minute)
	h := NewUserHandler(nil, store, nil, config.RealtimeConfig{
		MaxConnections: 2, PingInterval: time.Second, PongTimeout: 2 * time.Second, WriteTimeout: time.Second, QueueSize: 8, OutboundBytes: 4096,
	}, bus, presence, socketTestAccount{})
	router := gin.New()
	h.RegisterRoutes(router)
	server := httptest.NewServer(router)
	defer server.Close()
	channel := ns + ":notification:" + user
	for attempt := 0; attempt < 10; attempt++ {
		ticket := strings.ReplaceAll(uuid.NewString(), "-", "") + "synthetic00"
		if err := store.SaveTicket(ctx, ticket, "global", domain.Identity{UserID: user, ExpiresAt: time.Now().Add(time.Minute)}, time.Minute); err != nil {
			t.Fatal(err)
		}
		conn, _, err := ws.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/v1/ws?ticket="+ticket, nil)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var e domain.Envelope
		err = conn.ReadJSON(&e)
		if err != nil || e.Type != "user.presence" {
			conn.Close()
			t.Fatalf("online event %q: %v", e.Type, err)
		}
		if attempt == 9 {
			err = h.ShutdownContext(ctx)
		}
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		for h.LocalCount() != 0 {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(time.Millisecond):
			}
		}
		if n, err := presence.Count(ctx, user); err != nil || n != 0 {
			t.Fatalf("presence after close = %d, err=%v", n, err)
		}
		numsub, err := client.PubSubNumSub(ctx, channel).Result()
		if err != nil || numsub[channel] != 0 {
			t.Fatalf("subscriptions after close = %d, err=%v", numsub[channel], err)
		}
	}
}
