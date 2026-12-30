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

type mediaDeliverySocket struct {
	accepted bool
	received int
	stopped  string
}

// Offer подсчитывает события и сообщает, принято ли сообщение тестовым подключением.
//
// @Parameters:
//   - arg1: Входящее событие доставки.
func (s *mediaDeliverySocket) Offer(domain.Envelope) bool { s.received++; return s.accepted }

// Stop запоминает причину остановки тестового подключения.
//
// @Parameters:
//   - reason: Причина закрытия соединения.
func (s *mediaDeliverySocket) Stop(reason string) { s.stopped = reason }

// TestTargetedMediaDeliveryMatchesRegisteredSocket проверяет адресную доставку медиасобытия только
// соответствующему зарегистрированному подключению.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestTargetedMediaDeliveryMatchesRegisteredSocket(t *testing.T) {
	for _, tc := range []struct {
		name, room, connection, participant string
		ready, accepted                     bool
		first, second                       int
		reason                              string
	}{
		{"addressed", "one", "a", "P", true, true, 1, 0, ""},
		{"other room", "two", "a", "P", true, true, 0, 0, ""},
		{"unregistered", "one", "missing", "", true, true, 0, 0, ""},
		{"pending", "one", "a", "", false, true, 0, 0, ""},
		{"other participant", "one", "a", "Q", true, true, 0, 0, ""},
		{"slow socket", "one", "a", "", true, false, 1, 0, "slow_client"},
		{"room broadcast", "one", "", "", true, true, 1, 1, ""},
		{"connection without room filter", "", "a", "", true, true, 1, 0, ""},
		{"participant broadcast", "one", "", "Q", true, true, 0, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := &mediaDeliverySocket{accepted: tc.accepted}, &mediaDeliverySocket{accepted: true}
			h := &Hub{ctx: t.Context(), local: map[string]*localSocket{
				"a": {socket: a, ready: tc.ready, session: domain.Session{ConferenceID: "one", ParticipantID: "P", ConnectionID: "a"}},
				"b": {socket: b, ready: true, session: domain.Session{ConferenceID: "one", ParticipantID: "Q", ConnectionID: "b"}},
			}}
			event := domain.Event("media.ice", tc.room, nil)
			h.deliver(domain.Bus{Kind: "event", ConferenceID: tc.room, ConnectionID: tc.connection, ParticipantID: tc.participant, Event: &event})
			if a.received != tc.first || b.received != tc.second || a.stopped != tc.reason || b.stopped != "" {
				t.Fatalf("first=%+v second=%+v", a, b)
			}
		})
	}
}

// BenchmarkTargetedMediaDelivery измеряет стоимость адресной доставки медиасобытий при разном
// размере реестра подключений.
//
// @Parameters:
//   - b: Средства управления итерациями и измерения производительности.
func BenchmarkTargetedMediaDelivery(b *testing.B) {
	for _, count := range []int{1, 100, 1000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			h := &Hub{ctx: b.Context(), local: make(map[string]*localSocket, count)}
			sock := &mediaDeliverySocket{accepted: true}
			for i := range count {
				id := fmt.Sprint(i)
				h.local[id] = &localSocket{socket: sock, ready: true, session: domain.Session{ConferenceID: fmt.Sprint(i / 10), ConnectionID: id}}
			}
			event := domain.Event("media.ice", "0", nil)
			bus := domain.Bus{Kind: "event", ConferenceID: "0", ConnectionID: "0", Event: &event}
			b.ReportAllocs()
			for b.Loop() {
				h.deliver(bus)
			}
			if sock.received != b.N {
				b.Fatalf("delivered %d of %d", sock.received, b.N)
			}
		})
	}
}
