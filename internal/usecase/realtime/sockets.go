// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package realtime

import domain "github.com/janickiy/meet-space/internal/domain/realtime"

// Socket определяет заменяемый контракт зависимости для физических сеансов и доставки событий в
// режиме реального времени.
type Socket interface {
	// Offer помещает событие в ограниченную очередь сокета в соответствии с его приоритетом и
	// сообщает, было ли оно принято.
	//
	// @Parameters:
	//   - arg1: Доверенное событие для публикации или обработки.
	//
	// @returns:
	//   - result1: Указывает, выполняется ли задокументированное условие операции и
	//   произошло ли успешное изменение ее условного состояния.
	Offer(domain.Envelope) bool
	// Stop останавливает работу активного физического сеанса и освобождает принадлежащие ему
	// ресурсы.
	//
	// @Parameters:
	//   - arg1: Ограниченный код причины, отправляемый при закрытии сокета.
	Stop(string)
}

// localSocket привязывает локальный транспорт к физическому сеансу и состоянию его жизненного
// цикла.
type localSocket struct {
	session domain.Session
	socket  Socket
	ready   bool
}

// entries копирует записи локальных сокетов, удерживая блокировку реестра.
//
// @Parameters:
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//
// @returns:
//   - result1: Собранные значения локальных сокетов.
func (h *Hub) entries(conferenceID string) []*localSocket {
	h.mu.Lock()
	defer h.mu.Unlock()
	capacity := 0
	if conferenceID == "" {
		capacity = len(h.local)
	}
	// Событие одной комнаты не резервирует память под сокеты всех конференций.
	rows := make([]*localSocket, 0, capacity)
	for _, entry := range h.local {
		if entry.ready && (conferenceID == "" || entry.session.ConferenceID == conferenceID) {
			rows = append(rows, entry)
		}
	}
	return rows
}

// allSocketsLocked снимает копию реестра под блокировкой h.mu. При остановке
// сервера или потере брокера закрываются и ещё не готовые подключения.
func (h *Hub) allSocketsLocked() []*localSocket {
	entries := make([]*localSocket, 0, len(h.local))
	for _, entry := range h.local {
		entries = append(entries, entry)
	}
	return entries
}

// stopLocalSockets завершает выбранные соединения после освобождения h.mu.
//
// @Parameters:
//   - entries: снимок подключений, которые нужно закрыть.
//   - reason: причина закрытия для клиента.
func stopLocalSockets(entries []*localSocket, reason string) {
	for _, entry := range entries {
		entry.socket.Stop(reason)
	}
}

// DisconnectUser завершает сокеты конференций на данном экземпляре API со штатной очисткой медиа.
// Остальные экземпляры обнаруживают отзыв при следующей проверке сеанса.
//
// @Parameters:
//   - userID: идентификатор пользователя, чьи подключения требуется закрыть.
func (h *Hub) DisconnectUser(userID string) {
	// Копируем только сокеты владельца отозванного сеанса.
	h.mu.Lock()
	var entries []*localSocket
	for _, entry := range h.local {
		if entry.ready && entry.session.UserID == userID {
			entries = append(entries, entry)
		}
	}
	h.mu.Unlock()
	stopLocalSockets(entries, "authentication_revoked")
}

// stopSockets запрещает регистрацию новых сокетов и закрывает все текущие.
//
// @Parameters:
//   - reason: причина завершения соединений.
func (h *Hub) stopSockets(reason string) {
	h.mu.Lock()
	h.closing = true
	entries := h.allSocketsLocked()
	h.mu.Unlock()
	stopLocalSockets(entries, reason)
}

// LocalCount возвращает число зарегистрированных на этом сервере сокетов.
func (h *Hub) LocalCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.local)
}
