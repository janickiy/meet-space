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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/personal"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type encryptionRouteRepo struct {
	personalapp.Repository
	accountErr error
}

// Account возвращает заданный результат проверки доступа к аккаунту для маршрутов шифрования.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
func (r *encryptionRouteRepo) Account(context.Context, string) error { return r.accountErr }

// EncryptionDevices возвращает пустой справочник устройств шифрования.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор текущей сессии.
func (r *encryptionRouteRepo) EncryptionDevices(context.Context, string, string) (personal.OwnDeviceDirectory, error) {
	return personal.OwnDeviceDirectory{RootKey: []byte{}, Devices: []personal.OwnDevice{}}, nil
}

// ListEncryptionSync возвращает пустую выборку данных синхронизации шифрования.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Вид записей синхронизации.
func (r *encryptionRouteRepo) ListEncryptionSync(context.Context, string, personal.SyncKind) ([]personal.SyncRecord, error) {
	return []personal.SyncRecord{}, nil
}

// TestEncryptionRoutes проверяет HTTP-маршруты управления устройствами и синхронизации шифрования.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptionRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	repo := &encryptionRouteRepo{}
	auth := httpmiddleware.Authenticate(reactionRouteTokens{userID: uuid.NewString()})
	limit := &reactionRouteLimiter{}
	RegisterPersonalRoutes(router, &personalapp.Handler{Repo: repo}, chatapp.NewHandler(nil).ForConversations(), auth, limit)

	// request проверяет статус и запрет кеширования ответа API шифрования, затем возвращает тело
	// ответа.
	//
	// @Parameters:
	//   - method: Метод HTTP.
	//   - path: Путь после префикса /api/v1.
	//   - body: Тело запроса.
	//   - authenticated: Нужно ли добавить заголовок Authorization.
	//   - want: Ожидаемый код HTTP.
	request := func(method, path, body string, authenticated bool, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, APIV1Prefix+path, strings.NewReader(body))
		if authenticated {
			req.Header.Set("Authorization", "Bearer synthetic")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s: got %d, want %d, response %s", method, path, res.Code, want, res.Body)
		}
		return res.Body.String()
	}
	device := "/e2ee/devices/" + uuid.NewString()
	conversation := "/conversations/" + uuid.NewString() + "/e2ee"
	record := "/e2ee/sync/backup/" + uuid.NewString()
	for _, route := range []struct{ method, path string }{
		{"GET", "/e2ee/sync/recovery"},
		{"GET", record},
		{"PUT", record},
		{"DELETE", record},
		{"GET", "/e2ee/devices"},
		{"POST", "/e2ee/devices"},
		{"POST", device + "/login"},
		{"POST", device + "/packages"},
		{"POST", device + "/revoke"},
		{"GET", conversation},
		{"POST", conversation + "/sessions"},
		{"GET", conversation + "/sessions/" + uuid.NewString() + "?deviceId=" + uuid.NewString()},
	} {
		request(route.method, route.path, "", false, http.StatusUnauthorized)
		repo.accountErr = apperrors.ErrForbidden
		request(route.method, route.path, "", true, http.StatusForbidden)
		repo.accountErr = nil
		limit.deny = true
		request(route.method, route.path, "", true, http.StatusTooManyRequests)
		limit.deny = false
	}
	if got := request("GET", "/e2ee/devices", "", true, http.StatusOK); got != `{"rootKey":"","devices":[]}` {
		t.Fatalf("unexpected empty directory: %s", got)
	}
	request("POST", "/e2ee/devices", `{"privateKey":"unexpected"}`, true, http.StatusBadRequest)
	request("POST", device+"/login", `{"lastLoginIp":"192.0.2.1"}`, true, http.StatusBadRequest)
	request("POST", conversation+"/sessions", `{"welcome":"`+strings.Repeat("a", 1<<20)+`"}`, true, http.StatusBadRequest)
	if got := request("GET", "/e2ee/sync/recovery", "", true, http.StatusOK); got != `{"items":[]}` {
		t.Fatalf("unexpected empty sync list: %s", got)
	}
	request("PUT", record, `{"privateKey":"unexpected"}`, true, http.StatusBadRequest)
	request("PUT", record, `{"data":"`+strings.Repeat("a", 1<<20)+`"}`, true, http.StatusBadRequest)
	request("DELETE", record, `{"data":"unexpected"}`, true, http.StatusBadRequest)
}
