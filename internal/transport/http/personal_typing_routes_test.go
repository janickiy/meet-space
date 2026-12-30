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

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/realtime"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	personalusecase "github.com/janickiy/meet-space/internal/usecase/personal"
)

type typingRoutes struct {
	personalapp.Repository
	accountErr error
	peer       string
	actor, id  string
	target     string
	events     []realtime.Envelope
}

// Account возвращает результат проверки аккаунта для отправки статуса набора.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
func (r *typingRoutes) Account(context.Context, string) error { return r.accountErr }

// TypingPeer запоминает инициатора и переписку и возвращает адресата статуса набора.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - actor: Идентификатор отправителя.
//   - id: Идентификатор переписки.
func (r *typingRoutes) TypingPeer(_ context.Context, actor, id string) (string, error) {
	r.actor, r.id = actor, id
	return r.peer, nil
}

// Publish запоминает адресата и добавляет событие в тестовую очередь.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - target: Идентификатор получателя.
//   - event: Событие о наборе текста.
func (r *typingRoutes) Publish(_ context.Context, target string, event realtime.Envelope) error {
	r.target = target
	r.events = append(r.events, event)
	return nil
}

// TestTypingRoute проверяет доставку статуса набора только собеседнику автора запроса.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestTypingRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	actor, id := uuid.NewString(), uuid.NewString()
	repo := &typingRoutes{peer: uuid.NewString()}
	handler := &personalapp.Handler{Repo: repo, Events: &personalusecase.Events{Bus: repo}}
	limiter := &reactionRouteLimiter{}
	RegisterPersonalRoutes(router, handler, chatapp.NewHandler(nil).ForConversations(),
		httpmiddleware.Authenticate(reactionRouteTokens{userID: actor}), limiter)

	// post отправляет событие набора текста и проверяет код, правила кеширования и пустое тело
	// ответа 204.
	//
	// @Parameters:
	//   - conversation: Идентификатор чата.
	//   - body: Тело запроса.
	//   - authenticated: Нужно ли добавить заголовок Authorization.
	//   - want: Ожидаемый код HTTP.
	post := func(conversation, body string, authenticated bool, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, APIV1Prefix+"/conversations/"+conversation+"/typing", strings.NewReader(body))
		if authenticated {
			req.Header.Set("Authorization", "Bearer synthetic")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want || res.Header().Get("Cache-Control") != "private, no-store" ||
			(want == http.StatusNoContent && res.Body.Len() != 0) {
			t.Fatalf("unexpected response %d %q, want %d", res.Code, res.Body, want)
		}
	}
	const start = `{"typing":true}`
	post(id, start, false, 401)
	repo.accountErr = apperrors.ErrForbidden
	post(id, start, true, 403)
	repo.accountErr = nil
	limiter.deny = true
	post(id, start, true, 429)
	limiter.deny = false
	post("invalid", start, true, 422)
	for _, invalid := range []string{`{}`, `{"typing":null}`} {
		post(id, invalid, true, 422)
	}
	for _, invalid := range []string{`{"typing":"true"}`, `{"typing":true,"text":"draft"}`, `{"typing":true,"userId":"someone"}`, start + start} {
		post(id, invalid, true, 400)
	}
	if repo.actor != "" || len(repo.events) != 0 {
		t.Fatal("invalid request reached the peer lookup or bus")
	}
	for i, body := range []string{start, `{"typing":false}`} {
		post(id, body, true, 204)
		if repo.actor != actor || repo.id != id || len(repo.events) != i+1 || repo.target != repo.peer {
			t.Fatal("typing must target only the authenticated sender's own peer")
		}
		event := repo.events[i]
		want := map[string]any{"type": "direct", "conversationId": id, "userId": actor, "typing": i == 0}
		var data map[string]any
		if event.Type != "conversation.typing" || event.ConferenceID != "" || json.Unmarshal(event.Data, &data) != nil || !reflect.DeepEqual(data, want) {
			t.Fatalf("unexpected typing event %+v", event)
		}
	}
	repo.peer = ""
	post(id, start, true, 204)
	if len(repo.events) != 2 {
		t.Fatal("unavailable direct chat received typing hints")
	}
}
