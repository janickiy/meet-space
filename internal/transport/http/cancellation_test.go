// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	authapp "github.com/janickiy/meet-space/internal/app/auth"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/ratelimit"
	"github.com/janickiy/meet-space/internal/operations"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type blockedList struct {
	personalapp.Repository
	started chan struct{}
}

// Account имитирует успешную проверку аккаунта для получения списка переписок.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
func (r *blockedList) Account(context.Context, string) error { return nil }

// ListFiltered сигнализирует о начале чтения переписок и моделирует отмену запроса.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - arg2: Идентификатор пользователя.
//   - arg3: Курсор страницы.
//   - arg4: Размер страницы.
//   - arg5: Фильтр переписок.
func (r *blockedList) ListFiltered(ctx context.Context, _, _ string, _ int, _ personal.ListFilter) (personal.Page, error) {
	close(r.started)
	select {
	case <-ctx.Done():
		return personal.Page{}, fmt.Errorf("query conversations: %w", ctx.Err())
	case <-time.After(5 * time.Second):
		return personal.Page{}, errors.New("query did not receive cancellation")
	}
}

type blockedProviders struct {
	started chan struct{}
}

// Enabled дожидается отмены контекста и возвращает ошибку чтения настроек входа.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
func (p *blockedProviders) Enabled(ctx context.Context) (bool, error) {
	close(p.started)
	<-ctx.Done()
	return false, fmt.Errorf("load provider settings: %w", ctx.Err())
}

// TestAuthProvidersClientDisconnect проверяет отмену чтения способов входа при
// разрыве соединения клиентом.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuthProvidersClientDisconnect(t *testing.T) {
	reader := &blockedProviders{started: make(chan struct{})}
	assertClientDisconnect(t, "/auth/providers", reader.started, func(router *gin.Engine) {
		router.GET(APIV1Prefix+"/auth/providers", authapp.NewHandler(nil).WithLDAPProviders(reader).Providers)
	})
}

// TestConversationListClientDisconnect проверяет отмену получения списка
// переписок при отключении клиента.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestConversationListClientDisconnect(t *testing.T) {
	repo := &blockedList{started: make(chan struct{})}
	assertClientDisconnect(t, "/conversations", repo.started, func(router *gin.Engine) {
		auth := httpmiddleware.Authenticate(reactionRouteTokens{userID: uuid.NewString()})
		RegisterPersonalRoutes(router, &personalapp.Handler{Repo: repo}, chatapp.NewHandler(nil).ForConversations(), auth, nil)
	})
}

// assertClientDisconnect обрывает реальное HTTP-соединение после начала обработки, воспроизводя
// отмену запроса при перезагрузке вкладки.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - path: Путь запрашиваемого ресурса.
//   - started: Сигнал начала обработки запроса.
//   - register: Функция регистрации проверяемого маршрута.
func assertClientDisconnect(t *testing.T, path string, started <-chan struct{}, register func(*gin.Engine)) {
	t.Helper()
	original := slog.Default()
	defer slog.SetDefault(original)
	ops := operations.New("test", "local", config.OperationsConfig{MetricsSecret: strings.Repeat("x", 32)}, nil)
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	router := NewRouter(ops.Middleware())
	register(router)
	server := httptest.NewServer(router)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+APIV1Prefix+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer synthetic")
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	res, err := server.Client().Do(req)
	if res != nil {
		res.Body.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected client cancellation, got %v", err)
	}
	server.Close() // Wait for the handler and both logging middlewares.
	if strings.Contains(logs.String(), "http.5xx") || !strings.Contains(logs.String(), `"status":499`) {
		t.Fatalf("unexpected server log: %s", logs.String())
	}
	metrics := httptest.NewRecorder()
	probe := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	probe.Header.Set("Authorization", "Bearer "+ops.Config.MetricsSecret)
	ops.Metrics(metrics, probe)
	if !strings.Contains(metrics.Body.String(), `recorder_http_requests_total{method="GET",route="`+APIV1Prefix+path+`",status="499"} 1`) {
		t.Fatal("client disconnect missing from request metrics")
	}
}

type interruptedLimiter struct{ err error }

// Allow имитирует ошибку обращения к Redis при проверке частоты запросов.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Ключ счётчика.
//   - arg3: Лимит запросов.
//   - arg4: Длительность окна.
func (l interruptedLimiter) Allow(context.Context, string, int, time.Duration) (ratelimit.Result, error) {
	return ratelimit.Result{}, fmt.Errorf("check redis rate limit: %w", l.err)
}

// TestRateLimitCancellation проверяет обработку отмены запроса во время
// обращения к ограничителю частоты.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRateLimitCancellation(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"canceled", context.Canceled, 499},
		{"redis failure", errors.New("redis unavailable"), 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(httpmiddleware.RateLimit(interruptedLimiter{tc.err}, httpmiddleware.RateLimitConfig{Enabled: true, Rules: []httpmiddleware.Rule{{Method: "GET", Path: "/list", Limit: 1, Key: func(*gin.Context) string { return "user" }}}}))
			r.GET("/list", func(*gin.Context) { t.Error("limiter failure reached handler") })
			req := httptest.NewRequest(http.MethodGet, "/list", nil)
			ctx, cancel := context.WithCancel(req.Context())
			cancel()
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req.WithContext(ctx))
			if rec.Code != tc.want || (tc.want == 499 && rec.Body.Len() != 0) {
				t.Fatalf("response: %d %q", rec.Code, rec.Body.String())
			}
		})
	}
}
