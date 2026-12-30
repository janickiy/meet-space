// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package redis

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/realtime"
)

// handSession создаёт сеанс участника для проверки поднятых рук.
//
// @Parameters:
//   - room: Идентификатор конференции.
func handSession(room string) realtime.Session {
	return realtime.Session{
		ID: uuid.NewString(), ConnectionID: uuid.NewString(), ConferenceID: room,
		ParticipantID: uuid.NewString(), UserID: uuid.NewString(), LastSeenAt: time.Now().UTC(),
	}
}

// TestRealtimeHandQueueAcrossTabs проверяет общую очередь поднятых рук в нескольких вкладках.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRealtimeHandQueueAcrossTabs(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	store := NewRealtimeStore(client, prefix)
	room := uuid.NewString()
	a, b := handSession(room), handSession(room)
	tab, outside := handSession(room), handSession(uuid.NewString())
	tab.ParticipantID, tab.UserID = a.ParticipantID, a.UserID
	outside.ParticipantID, outside.UserID = b.ParticipantID, b.UserID

	// must останавливает тест при ошибке операции с хранилищем сессий или подпиской.
	//
	// @Parameters:
	//   - err: Ошибка выполненной операции.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// raisedAt находит активное подключение в конференции и возвращает время поднятия руки.
	//
	// @Parameters:
	//   - s: Сессия с идентификаторами конференции и подключения.
	raisedAt := func(s realtime.Session) int64 {
		t.Helper()
		active, err := store.Active(ctx, s.ConferenceID)
		must(err)
		for _, session := range active {
			if session.ConnectionID == s.ConnectionID {
				return session.HandRaisedAt
			}
		}
		t.Fatalf("missing connection %s", s.ConnectionID)
		return 0
	}
	for _, s := range []realtime.Session{a, b, outside} {
		must(store.Register(ctx, s, time.Minute))
	}
	must(store.SetHand(ctx, outside, []string{outside.ParticipantID}, true))
	sub, err := store.Subscribe(ctx)
	must(err)
	defer sub.Close()

	// expect получает следующее событие подписки, проверяет его тип и принадлежность к
	// конференции.
	//
	// @Parameters:
	//   - kind: Ожидаемый тип события.
	expect := func(kind string) {
		t.Helper()
		event, err := sub.Receive(ctx)
		must(err)
		if event.Kind != kind || event.ConferenceID != room {
			t.Fatalf("expected %s in %s, got %+v", kind, room, event)
		}
	}

	// Два одновременных запроса и последующий повтор дают одно событие.
	result := make(chan error, 2)
	for range 2 {
		go func() { result <- store.SetHand(ctx, a, []string{a.ParticipantID}, true) }()
	}
	must(<-result)
	must(<-result)
	first := raisedAt(a)
	must(store.SetHand(ctx, a, []string{a.ParticipantID}, true))
	must(store.Register(ctx, tab, time.Minute))
	must(store.Touch(ctx, tab.ConnectionID, time.Now().UTC(), time.Minute))
	expect("changed")
	expect("connected")
	if first <= 0 || raisedAt(a) != first || raisedAt(tab) != first || raisedAt(b) != 0 {
		t.Fatal("duplicate raise, join or heartbeat changed queue position")
	}
	must(store.Unregister(ctx, a.ConnectionID))
	expect("disconnected")
	must(store.SetHand(ctx, b, []string{b.ParticipantID}, true))
	expect("changed")
	if raisedAt(tab) != first || raisedAt(b) <= first {
		t.Fatal("lost queue order after closing the first tab")
	}
	must(store.SetHand(ctx, tab, []string{tab.ParticipantID}, false))
	must(store.SetHand(ctx, tab, []string{tab.ParticipantID}, true))
	expect("changed")
	expect("changed")
	if raisedAt(tab) <= raisedAt(b) {
		t.Fatal("raising again must put participant last")
	}

	a.ID, a.ConnectionID = uuid.NewString(), uuid.NewString()
	must(store.Register(ctx, a, time.Minute))
	expect("connected")
	targets := []string{a.ParticipantID, b.ParticipantID}
	must(store.SetHand(ctx, b, targets, false))
	must(store.SetHand(ctx, b, targets, false))
	must(store.Publish(ctx, realtime.Bus{Kind: "barrier", ConferenceID: room}))
	expect("changed")
	expect("barrier")
	if raisedAt(a) != 0 || raisedAt(tab) != 0 || raisedAt(b) != 0 || raisedAt(outside) == 0 {
		t.Fatal("lower all must affect all tabs in this room only")
	}
	for _, s := range []realtime.Session{a, b, tab, outside} {
		must(store.Unregister(ctx, s.ConnectionID))
	}
	keys, _, err := client.Scan(ctx, 0, prefix+":*", 1000).Result()
	must(err)
	if len(keys) != 0 {
		t.Fatalf("keys remained after last leave: %v", keys)
	}
}

// TestRealtimeHandRequiresLiveSessionAndRetainsTTL проверяет требование активного сеанса и
// сохранение срока его действия при поднятии руки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRealtimeHandRequiresLiveSessionAndRetainsTTL(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	store := NewRealtimeStore(client, prefix)
	s := handSession(uuid.NewString())
	if err := store.Register(ctx, s, 400*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"session", "room", "user", "participant"} {
		fake := s
		switch field {
		case "session":
			fake.ID = uuid.NewString()
		case "room":
			fake.ConferenceID = uuid.NewString()
		case "user":
			fake.UserID = uuid.NewString()
		case "participant":
			fake.ParticipantID = uuid.NewString()
		}
		if err := store.SetHand(ctx, fake, []string{s.ParticipantID}, false); !errors.Is(err, apperrors.ErrForbidden) {
			t.Fatalf("forged %s: %v", field, err)
		}
	}
	if err := store.SetHand(ctx, s, []string{uuid.NewString()}, true); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("raise for another participant: %v", err)
	}
	key := prefix + ":route:" + s.ConnectionID
	before, err := client.PTTL(ctx, key).Result()
	if err != nil || before <= 0 {
		t.Fatalf("before ttl=%s err=%v", before, err)
	}
	if err := store.SetHand(ctx, s, []string{s.ParticipantID}, true); err != nil {
		t.Fatal(err)
	}
	after, err := client.PTTL(ctx, key).Result()
	if err != nil || after <= 0 || after > before {
		t.Fatalf("after ttl=%s, before=%s err=%v", after, before, err)
	}
	time.Sleep(after + 30*time.Millisecond)
	if err := store.SetHand(ctx, s, []string{s.ParticipantID}, false); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("expired session: %v", err)
	}
	s.ID, s.ConnectionID = uuid.NewString(), uuid.NewString()
	s.LastSeenAt, s.HandRaisedAt = time.Now().UTC(), 123
	if err := store.Register(ctx, s, time.Minute); err != nil {
		t.Fatal(err)
	}
	active, err := store.Active(ctx, s.ConferenceID)
	if err != nil || len(active) != 1 || active[0].HandRaisedAt != 0 {
		t.Fatalf("rejoin after expiry: active=%v err=%v", active, err)
	}
	if err := store.Unregister(ctx, s.ConnectionID); err != nil {
		t.Fatal(err)
	}
}
