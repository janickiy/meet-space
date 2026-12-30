// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package notificationsapp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/realtime"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	goredis "github.com/redis/go-redis/v9"
)

type streamRecorder struct{ *httptest.ResponseRecorder }

// SetWriteDeadline имитирует успешную установку срока записи для потока уведомлений.
//
// @Parameters:
//   - arg1: Крайний срок записи ответа.
func (streamRecorder) SetWriteDeadline(time.Time) error { return nil }

// TestNotificationStreamSkipsLargeChatEvents проверяет пропуск крупных
// событий чата в потоке уведомлений.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestNotificationStreamSkipsLargeChatEvents(t *testing.T) {
	large, err := json.Marshal(realtime.Event("message.created", "", map[string]any{
		"message": chat.Message{Text: strings.Repeat("я", chat.MaxTextRunes)},
	}))
	if err != nil || len(large) <= 8192 {
		t.Fatalf("expected chat payload over 8192 bytes, got %d: %v", len(large), err)
	}
	read, err := json.Marshal(realtime.Event("notification.read", "", map[string]string{"id": "test"}))
	if err != nil {
		t.Fatal(err)
	}
	messages := make(chan *goredis.Message, 2)
	messages <- &goredis.Message{Payload: string(large)}
	messages <- &goredis.Message{Payload: string(read)}
	close(messages)
	recorder := streamRecorder{httptest.NewRecorder()}
	c, _ := gin.CreateTestContext(recorder)
	stream := &eventStreams{}
	stream.pump(context.Background(), c.Writer, streamIdentity{userID: "test"}, messages)
	if got, want := recorder.Body.String(), ": connected\n\ndata: "+string(read)+"\n\n"; got != want {
		t.Fatalf("expected only the following notification on the same connection, got %d bytes, want %d", len(got), len(want))
	}
}

type legacyStreamVerifier struct {
	Verifier
	persistentVerifier
	revoked bool
}

// Verify возвращает тестовый аккаунт для проверки прежнего формата токенов.
//
// @Parameters:
//   - arg1: Токен доступа.
func (*legacyStreamVerifier) Verify(string) (string, error) { return "account", nil }

// VerifyAuthorization моделирует авторизацию на одну минуту без идентификатора сессии.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Токен доступа.
func (*legacyStreamVerifier) VerifyAuthorization(context.Context, string) (string, string, string, time.Time, error) {
	return "account", "", "", time.Now().Add(time.Minute), nil
}

// AuthorizeLegacyToken проверяет аккаунт, хеш токена и флаг отзыва тестовой авторизации.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - userID: Идентификатор пользователя.
//   - digest: Контрольная сумма старого токена.
func (v *legacyStreamVerifier) AuthorizeLegacyToken(_ context.Context, userID, digest string) error {
	if userID != "account" || digest != fmt.Sprintf("%x", sha256.Sum256([]byte("test-credential"))) || v.revoked {
		return apperrors.ErrUnauthorized
	}
	return nil
}

// TestNotificationStreamRechecksIssuingLegacyToken проверяет повторную авторизацию потока
// уведомлений по исходному токену старого формата.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestNotificationStreamRechecksIssuingLegacyToken(t *testing.T) {
	verifier := &legacyStreamVerifier{}
	stream := eventStreams{tokens: verifier}
	router := gin.New()
	var id streamIdentity
	router.GET("/events", httpmiddleware.Authenticate(verifier), func(c *gin.Context) {
		var err error
		id, err = stream.authorize(c)
		if err != nil {
			t.Fatal(err)
		}
	})
	r := httptest.NewRequest(http.MethodGet, "/events", nil)
	r.Header.Set("Authorization", "Bearer test-credential")
	router.ServeHTTP(httptest.NewRecorder(), r)
	if id.userID != "account" || !stream.active(t.Context(), id) {
		t.Fatal("active stream authorization missing")
	}
	verifier.revoked = true
	if stream.active(t.Context(), id) {
		t.Fatal("stream retained revoked token authorization")
	}
}
