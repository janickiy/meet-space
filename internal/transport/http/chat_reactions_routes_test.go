// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/ratelimit"
	"github.com/janickiy/meet-space/internal/domain/realtime"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	chatusecase "github.com/janickiy/meet-space/internal/usecase/chat"
)

type reactionRouteTokens struct{ userID string }

// Verify возвращает заданный идентификатор пользователя для тестового токена.
//
// @Parameters:
//   - arg1: Проверяемый токен доступа.
func (v reactionRouteTokens) Verify(string) (string, error) { return v.userID, nil }

type reactionRouteAccounts struct{ personalapp.Repository }

// Account имитирует доступность аккаунта для теста маршрутов чата.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
func (reactionRouteAccounts) Account(context.Context, string) error { return nil }

type reactionRouteStorage struct{ chatusecase.Storage }

// CheckAttachmentPrivacy имитирует положительную проверку приватности вложений чата.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (reactionRouteStorage) CheckAttachmentPrivacy(context.Context) error { return nil }

type reactionRouteRepo struct {
	chatusecase.Repository
	args  [4]string
	calls int
	err   error
}

// SetReaction сохраняет параметры изменения реакции и имитирует результат операции.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - userID: Идентификатор пользователя.
//   - scopeID: Идентификатор чата.
//   - messageID: Идентификатор сообщения.
//   - emoji: Символ реакции или пустая строка для удаления.
func (r *reactionRouteRepo) SetReaction(_ context.Context, userID, scopeID, messageID, emoji string) ([]chat.MessageReaction, error) {
	r.calls++
	r.args = [4]string{userID, scopeID, messageID, emoji}
	if r.err != nil || emoji == "" {
		return nil, r.err
	}
	return []chat.MessageReaction{{Emoji: emoji, Count: 2, Selected: true}}, nil
}

type reactionRouteEvents struct {
	chatusecase.Events
	args  [2]string
	calls int
}

// BroadcastMessageReactionsUpdated фиксирует рассылку уведомления об изменении реакций.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - scopeID: Идентификатор чата.
//   - messageID: Идентификатор сообщения.
func (e *reactionRouteEvents) BroadcastMessageReactionsUpdated(_ context.Context, scopeID, messageID string) error {
	e.calls++
	e.args = [2]string{scopeID, messageID}
	return nil
}

type reactionRouteLimiter struct{ deny bool }

// Allow имитирует разрешение или отклонение запроса ограничителем частоты.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Ключ счётчика.
//   - arg3: Лимит запросов.
//   - arg4: Длительность окна.
func (l *reactionRouteLimiter) Allow(context.Context, string, int, time.Duration) (ratelimit.Result, error) {
	return ratelimit.Result{Allowed: !l.deny}, nil
}

// TestChatRateLimitKey проверяет привязку лимита к пользователю и каноническому UUID чата.
//
// @Parameters:
//   - t: объект теста для проверки ключей ограничения запросов.
func TestChatRateLimitKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	userID := uuid.NewString()
	router.GET("/:id", httpmiddleware.Authenticate(reactionRouteTokens{userID: userID}), func(c *gin.Context) {
		c.String(http.StatusOK, "%s", chatRateLimitKey(c))
	})
	const id = "839b09e1-9af0-42ec-aac1-ed535670e759"
	for _, tt := range []struct{ path, want string }{
		{strings.ToUpper(id), userID + ":" + id},
		{uuid.Nil.String(), ""},
		{"invalid", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, "/"+tt.path, nil)
		req.Header.Set("Authorization", "Bearer synthetic")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != http.StatusOK || res.Body.String() != tt.want {
			t.Errorf("id %q, status %d, key %q, want %q", tt.path, res.Code, res.Body.String(), tt.want)
		}
	}
}

// TestChatReactionRoutes проверяет маршруты изменения реакций, переданные
// параметры и рассылку событий.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestChatReactionRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &reactionRouteRepo{}
	events := &reactionRouteEvents{}
	limiter := &reactionRouteLimiter{}
	service, err := chatusecase.NewService(context.Background(), repo, reactionRouteStorage{}, events)
	if err != nil {
		t.Fatal(err)
	}
	userID, scopeID, messageID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	router := gin.New()
	auth := httpmiddleware.Authenticate(reactionRouteTokens{userID: userID})
	RegisterChatRoutes(router, chatapp.NewHandler(service), auth, limiter)
	RegisterPersonalRoutes(router, &personalapp.Handler{Repo: reactionRouteAccounts{}}, chatapp.NewHandler(service).ForConversations(), auth, limiter)
	for _, namespace := range []string{"conferences", "conversations"} {
		t.Run(namespace, func(t *testing.T) {
			// request отправляет запрос на изменение реакции к тестовому сообщению.
			//
			// @Parameters:
			//   - authenticated: Нужно ли добавить заголовок Authorization.
			//   - body: Тело запроса.
			request := func(authenticated bool, body string) *httptest.ResponseRecorder {
				path := APIV1Prefix + "/" + namespace + "/" + scopeID + "/messages/" + messageID + "/reaction"
				req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
				if authenticated {
					req.Header.Set("Authorization", "Bearer synthetic")
				}
				res := httptest.NewRecorder()
				router.ServeHTTP(res, req)
				return res
			}

			// checkSuccess сверяет ответ на изменение реакции, параметры записи в базу и адресацию
			// события.
			//
			// @Parameters:
			//   - body: Тело запроса.
			//   - emoji: Ожидаемая реакция в вызове репозитория.
			//   - want: Ожидаемый список реакций в ответе.
			checkSuccess := func(body, emoji string, want []chat.MessageReaction) {
				t.Helper()
				res := request(true, body)
				var payload struct {
					Status string
					Items  []chat.MessageReaction
				}
				if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || res.Code != http.StatusOK || payload.Status != "ok" || !reflect.DeepEqual(payload.Items, want) {
					t.Fatalf("reaction response %d %s, decode error %v", res.Code, res.Body, err)
				}
				if repo.args != ([4]string{userID, scopeID, messageID, emoji}) || events.args != ([2]string{scopeID, messageID}) {
					t.Fatalf("wrong persistence or event scope %v %v", repo.args, events.args)
				}
			}
			beforeRepo, beforeEvents := repo.calls, events.calls
			for _, tt := range []struct {
				name, body  string
				auth, limit bool
				repoErr     error
				status      int
			}{
				{name: "unauthenticated", body: `{"emoji":"👍"}`, status: http.StatusUnauthorized},
				{name: "rate limited", body: `{"emoji":"👍"}`, auth: true, limit: true, status: http.StatusTooManyRequests},
				{name: "omitted", body: `{}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "empty", body: `{"emoji":""}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "wrong type", body: `{"emoji":false}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "unsupported", body: `{"emoji":"👏"}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "not visible", body: `{"emoji":"👍"}`, auth: true, repoErr: apperrors.ErrNotFound, status: http.StatusNotFound},
			} {
				t.Run(tt.name, func(t *testing.T) {
					limiter.deny, repo.err = tt.limit, tt.repoErr
					res := request(tt.auth, tt.body)
					if res.Code != tt.status ||
						res.Header().Get("Cache-Control") != "private, no-store" ||
						res.Header().Get("X-Content-Type-Options") != "nosniff" ||
						res.Header().Get("Pragma") != "" {
						t.Fatalf("status %d, want %d, headers %v", res.Code, tt.status, res.Header())
					}
				})
			}
			if repo.calls != beforeRepo+1 || events.calls != beforeEvents {
				t.Fatalf("rejected requests reached persistence or emitted invalidation: %d, %d", repo.calls-beforeRepo, events.calls-beforeEvents)
			}
			repo.err = nil
			checkSuccess(`{"emoji":"❤️"}`, "❤️", []chat.MessageReaction{{Emoji: "❤️", Count: 2, Selected: true}})
			checkSuccess(`{"emoji":null}`, "", []chat.MessageReaction{})
			if !realtime.LowPriorityEvent(realtime.MessageReactionsUpdated) || events.calls != beforeEvents+2 {
				t.Fatal("successful requests failed to trigger a chat invalidation")
			}
		})
	}
}
