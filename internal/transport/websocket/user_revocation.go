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
	ws "github.com/gorilla/websocket"
	"time"
)

var errUserAuthenticationRevoked = errors.New("user authentication revoked")

// closeUserAuthentication явно закрывает сокет с признаком потери доступа, чтобы клиент сразу
// завершил сеанс.
//
// @Parameters:
//   - conn: WebSocket-соединение пользователя.
//   - timeout: предельное время отправки сообщения о закрытии.
func closeUserAuthentication(conn *ws.Conn, timeout time.Duration) {
	_ = conn.WriteControl(ws.CloseMessage, ws.FormatCloseMessage(4401, "authentication_revoked"), time.Now().Add(timeout))
}

// DisconnectUser отменяет локальные потоки пользователя. Остальные экземпляры повторно проверяют
// права в БД каждые пять секунд.
//
// @Parameters:
//   - userID: идентификатор пользователя, чьи подключения требуется закрыть.
func (h *UserHandler) DisconnectUser(userID string) {
	h.mu.Lock()
	var stops []context.CancelCauseFunc
	for conn, id := range h.clientUsers {
		if id == userID {
			if stop := h.clients[conn]; stop != nil {
				stops = append(stops, stop)
			}
		}
	}
	h.mu.Unlock()
	for _, stop := range stops {
		stop(errUserAuthenticationRevoked)
	}
}
