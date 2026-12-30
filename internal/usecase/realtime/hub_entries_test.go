// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package realtime

import (
	"fmt"
	"testing"

	domain "github.com/janickiy/meet-space/internal/domain/realtime"
)

// entriesFixture создаёт узел с заданным числом локальных подключений для
// проверки отбора по комнате.
//
// @Parameters:
//   - n: Количество подключений.
func entriesFixture(n int) *Hub {
	h := &Hub{local: make(map[string]*localSocket, n)}
	for i := range n {
		room := "other"
		if i < 2 {
			room = "target"
		}
		h.local[fmt.Sprint(i)] = &localSocket{session: domain.Session{ConferenceID: room}, ready: true}
	}
	return h
}

// TestEntriesOnlyIncludesReadySocketsInRoom проверяет выбор только готовых
// подключений указанной комнаты.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEntriesOnlyIncludesReadySocketsInRoom(t *testing.T) {
	h := entriesFixture(100)
	h.local["pending"] = &localSocket{session: domain.Session{ConferenceID: "target"}}
	if got := h.entries("target"); len(got) != 2 {
		t.Fatalf("room snapshot has %d entries, want 2", len(got))
	}
	if got := h.entries("absent"); len(got) != 0 {
		t.Fatalf("unknown room has %d entries", len(got))
	}
	if got := h.entries(""); len(got) != 100 {
		t.Fatalf("global snapshot has %d entries, want 100", len(got))
	}
}

// BenchmarkEntriesSmallRoom измеряет стоимость поиска подключений небольшой комнаты при
// разном общем числе клиентов.
//
// @Parameters:
//   - b: Средства управления итерациями и измерения производительности.
func BenchmarkEntriesSmallRoom(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			h := entriesFixture(n)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if got := h.entries("target"); len(got) != 2 {
					b.Fatal(len(got))
				}
			}
		})
	}
}

// TestDisconnectUser проверяет отзыв сеансов пользователя в разных комнатах
// без отключения других участников и ещё не готовых соединений.
//
// @Parameters:
//   - t: объект теста для проверки причин закрытия сокетов.
func TestDisconnectUser(t *testing.T) {
	h := entriesFixture(4)
	for id, entry := range h.local {
		entry.socket = &mediaDeliverySocket{}
		entry.session.UserID = "alice"
		if id == "1" {
			entry.session.UserID = "bob"
		}
		entry.ready = id != "3"
	}
	h.DisconnectUser("alice")
	for id, entry := range h.local {
		want := ""
		if id == "0" || id == "2" {
			want = "authentication_revoked"
		}
		if got := entry.socket.(*mediaDeliverySocket).stopped; got != want {
			t.Errorf("socket %s stopped with %q, want %q", id, got, want)
		}
	}
}

// BenchmarkDisconnectUser измеряет отзыв двух сеансов среди остальных подключений.
//
// @Parameters:
//   - b: счётчик итераций и выделенной памяти.
func BenchmarkDisconnectUser(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			h := entriesFixture(n)
			for _, entry := range h.local {
				entry.socket = &mediaDeliverySocket{}
				entry.session.UserID = entry.session.ConferenceID
			}
			b.ReportAllocs()
			for b.Loop() {
				h.DisconnectUser("target")
			}
		})
	}
}
