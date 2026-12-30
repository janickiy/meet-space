// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package chatapp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/chat"
)

// TestPersonalMessageBodyLimit проверяет лимит тела личного сообщения с учётом Base64 и отдельное
// ограничение для конференций.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPersonalMessageBodyLimit(t *testing.T) {
	body, err := json.Marshal(chat.SendRequest{Ciphertext: make([]byte, chat.MaxCiphertextBytes)})
	if err != nil {
		t.Fatal(err)
	}

	// bind проверяет, сможет ли обработчик разобрать JSON запроса на отправку сообщения.
	//
	// @Parameters:
	//   - handler: Обработчик с проверяемыми ограничениями.
	//   - payload: Тело POST-запроса.
	bind := func(handler *Handler, payload []byte) bool {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		return handler.bindMessage(c, &chat.SendRequest{})
	}
	personal := NewHandler(nil).ForConversations()
	if !bind(personal, body) {
		t.Fatal("the maximum base64 envelope must fit")
	}
	if bind(NewHandler(nil), body) {
		t.Fatal("conference body limit changed")
	}
	if bind(personal, append(body, bytes.Repeat([]byte(" "), 4096)...)) {
		t.Fatal("excessive message size accepted")
	}
	if bind(personal, []byte(`{"unrecognized":1}`)) {
		t.Fatal("unknown field accepted")
	}
}
