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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/mediacrypto"
	"github.com/janickiy/meet-space/internal/domain/media"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type routeDirectory struct {
	mediacrypto.Directory
	actor string
}

// MediaEncryption сохраняет инициатора запроса и возвращает пустое состояние шифрования медиа.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - user: Идентификатор пользователя.
//   - room: Идентификатор комнаты.
func (d *routeDirectory) MediaEncryption(_ context.Context, user, room string) (media.EncryptionState, error) {
	d.actor = user
	return media.EncryptionState{Roster: []media.EncryptedPeer{}, Envelopes: []media.Envelope{}}, nil
}

type routeParts struct {
	mediacrypto.Recordings
	body []byte
}

// PutPart сохраняет двоичное содержимое части зашифрованной записи.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - user: Идентификатор отправителя.
//   - room: Идентификатор комнаты.
//   - id: Идентификатор записи.
//   - part: Номер части.
//   - data: Зашифрованные данные.
func (p *routeParts) PutPart(_ context.Context, user, room, id string, part int, data []byte) error {
	p.body = data
	return nil
}

// GetPart возвращает ранее сохранённую часть записи.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - user: Идентификатор пользователя.
//   - room: Идентификатор комнаты.
//   - id: Идентификатор записи.
//   - part: Номер части.
func (p *routeParts) GetPart(_ context.Context, user, room, id string, part int) ([]byte, error) {
	return p.body, nil
}

// TestMediaEncryptionHTTP проверяет доступ к настройкам шифрования медиа и двоичный
// формат передачи частей записей.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestMediaEncryptionHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	directory, storage := &routeDirectory{}, &routeParts{}
	auth := middleware.Authenticate(recordingLibraryTokens{})
	RegisterMediaEncryptionRoutes(router, &mediacrypto.Handler{Directory: directory, Recordings: storage}, auth, nil)

	// request отправляет запрос к API шифрования медиапотоков с указанным типом содержимого.
	//
	// @Parameters:
	//   - method: Метод HTTP.
	//   - path: Путь после префикса /api/v1.
	//   - token: Токен доступа или пустая строка для запроса без токена.
	//   - content: Значение заголовка Content-Type.
	//   - body: Байты тела запроса.
	request := func(method, path, token, content string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", content)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	const base = "/conferences/guest-meeting/e2ee"
	if got := request("GET", base, "", "", nil); got.Code != http.StatusUnauthorized || directory.actor != "" {
		t.Fatal("missing authentication accepted")
	}
	if got := request("GET", base, "synthetic-guest", "", nil); got.Code != http.StatusOK || directory.actor != "guest" || !strings.Contains(got.Body.String(), `"roster":[]`) {
		t.Fatalf("guest policy: %s", got.Body.String())
	}
	if got := request("GET", "/e2ee/recordings", "synthetic-guest", "", nil); got.Code != http.StatusForbidden {
		t.Fatal("guest accessed global list")
	}
	const valid = "synthetic-valid"
	if got := request("PUT", base, valid, "application/json", []byte("{}")); got.Code != http.StatusUnprocessableEntity {
		t.Fatal("absent mode silently turned off encryption")
	}
	path := base + "/recordings/item/parts/0"
	const binary = "application/octet-stream"
	part := bytes.Repeat([]byte{0, 255}, 32)
	if got := request("PUT", path, valid, "text/plain", part); got.Code != http.StatusUnprocessableEntity {
		t.Fatal("accepted text upload")
	}
	if got := request("PUT", path, valid, binary, part); got.Code != http.StatusNoContent || !bytes.Equal(part, storage.body) {
		t.Fatalf("binary upload: %d", got.Code)
	}
	got := request("GET", path, valid, "", nil)
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != binary || !bytes.Equal(got.Body.Bytes(), part) || got.Header().Get("Cache-Control") != "private, no-store" || got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("binary download lacked private response or changed bytes")
	}
}
