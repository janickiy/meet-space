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
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/domain/chat"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type safetyRouteRepository struct {
	blocked bool
	reports []chat.SafetyReportRequest
}

// BlockedByCaller возвращает заданный признак блокировки собеседника.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор инициатора запроса.
//   - arg3: Идентификатор собеседника.
func (r *safetyRouteRepository) BlockedByCaller(context.Context, string, string) (bool, error) {
	return r.blocked, nil
}

// SetUserBlock сохраняет тестовое состояние блокировки собеседника.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор инициатора.
//   - arg3: Идентификатор собеседника.
//   - blocked: Требуемое состояние блокировки.
func (r *safetyRouteRepository) SetUserBlock(_ context.Context, _, _ string, blocked bool) error {
	r.blocked = blocked
	return nil
}

// SubmitSafetyReport сохраняет поданную жалобу в тестовом списке.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор заявителя.
//   - report: Содержание жалобы.
func (r *safetyRouteRepository) SubmitSafetyReport(_ context.Context, _ string, report chat.SafetyReportRequest) error {
	r.reports = append(r.reports, report)
	return nil
}

// TestChatSafetyRouteContract проверяет HTTP-запросы блокировки собеседника и подачи жалобы.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestChatSafetyRouteContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	actor, target, scope := uuid.NewString(), uuid.NewString(), uuid.NewString()
	router := gin.New()
	repo := &safetyRouteRepository{}
	auth := middleware.Authenticate(reactionRouteTokens{userID: actor})
	account := &personalapp.Handler{Repo: reactionRouteAccounts{}}
	RegisterChatSafetyRoutes(router, &chatapp.SafetyHandler{Repo: repo}, auth, account.AccountOnly, nil)

	// request выполняет запрос к разделу безопасности чата и сверяет код ответа.
	//
	// @Parameters:
	//   - method: Метод HTTP.
	//   - suffix: Продолжение пути после /safety.
	//   - body: Тело запроса.
	//   - authenticated: Нужно ли добавить заголовок Authorization.
	//   - want: Ожидаемый код HTTP.
	request := func(method, suffix, body string, authenticated bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, APIV1Prefix+"/safety"+suffix, strings.NewReader(body))
		if authenticated {
			req.Header.Set("Authorization", "Bearer synthetic")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: got %d %s, want %d", method, suffix, res.Code, res.Body, want)
		}
		return res
	}
	block := "/blocks/" + target
	request(http.MethodPut, block, "", false, http.StatusUnauthorized)
	request(http.MethodPut, "/blocks/"+actor, "", true, http.StatusUnprocessableEntity)
	for _, test := range []struct {
		method  string
		blocked bool
	}{{http.MethodGet, false}, {http.MethodPut, true}, {http.MethodGet, true}, {http.MethodDelete, false}} {
		res := request(test.method, block, "", true, http.StatusOK)
		var data struct {
			Status  string
			Blocked *bool
		}
		if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil || data.Status != "success" || data.Blocked == nil || *data.Blocked != test.blocked {
			t.Fatalf("unexpected block response: %s (%v)", res.Body, err)
		}
	}
	for _, body := range []string{
		`{"userId":"` + target + `","reason":"Спам"}`,
		`{"userId":"` + target + `","conversationId":"` + scope + `","conferenceId":"` + scope + `","reason":"Спам"}`,
		`{"userId":"` + target + `","conversationId":"` + scope + `","reason":"   "}`,
		`{"userId":"` + target + `","conversationId":"` + scope + `","reason":"` + strings.Repeat("а", 501) + `"}`,
		`{"userId":"` + target + `","conversationId":"` + scope + `","reason":"С\u0000пам"}`,
	} {
		request(http.MethodPost, "/reports", body, true, http.StatusUnprocessableEntity)
	}
	msg := uuid.NewString()
	request(http.MethodPost, "/reports", `{"userId":"`+target+`","conferenceId":"`+scope+`","messageId":"`+msg+`","reason":" Спам "}`, true, http.StatusOK)
	if len(repo.reports) != 1 || repo.reports[0].ConversationID != "" || repo.reports[0].ConferenceID != scope ||
		repo.reports[0].UserID != target || repo.reports[0].Reason != "Спам" || repo.reports[0].MessageID == nil || *repo.reports[0].MessageID != msg {
		t.Fatalf("unexpected reports: %+v", repo.reports)
	}
}
