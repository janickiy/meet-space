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
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/realtime"
)

type typingDeliveryGuard struct {
	AccountChecker
	actor, conversation, peer string
}

// TypingPeer возвращает собеседника только для заданной пары автора и переписки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - actor: Идентификатор автора набираемого сообщения.
//   - conversation: Идентификатор переписки.
func (g typingDeliveryGuard) TypingPeer(_ context.Context, actor, conversation string) (string, error) {
	if actor == g.actor && conversation == g.conversation {
		return g.peer, nil
	}
	return "", nil
}

// TestUserTypingRechecksPeerAndDropsStaleHints проверяет повторный выбор получателя и отбрасывание
// устаревших событий набора текста.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestUserTypingRechecksPeerAndDropsStaleHints(t *testing.T) {
	actor, peer, id := uuid.NewString(), uuid.NewString(), uuid.NewString()
	guard := &typingDeliveryGuard{actor: actor, peer: peer, conversation: id}
	h := &UserHandler{accounts: guard}

	// send передаёт событие набора текста обработчику и возвращает данные, доставленные
	// получателю.
	//
	// @Parameters:
	//   - user: Идентификатор получателя.
	//   - event: Событие, переданное на доставку.
	send := func(user string, event realtime.Envelope) map[string]any {
		t.Helper()
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		err = h.deliver(context.Background(), user, raw, func(out []byte) error {
			var envelope realtime.Envelope
			if err := json.Unmarshal(out, &envelope); err != nil {
				return err
			}
			return json.Unmarshal(envelope.Data, &data)
		})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	payload := map[string]any{"type": "direct", "userId": actor, "conversationId": id, "typing": false, "text": "not forwarded"}
	event := realtime.Event(realtime.ConversationTyping, "", payload)
	delete(payload, "text")
	if got := send(peer, event); !reflect.DeepEqual(got, payload) {
		t.Fatalf("unexpected payload %v", got)
	}
	if send(actor, event) != nil || send(uuid.NewString(), event) != nil {
		t.Fatal("typing leaked to a different account")
	}
	old := event
	old.Timestamp = old.Timestamp.Add(-time.Minute)
	if send(peer, old) != nil {
		t.Fatal("stale event delivered")
	}
	guard.peer = ""
	if send(peer, event) != nil {
		t.Fatal("event sent after block")
	}
	h.accounts = nil
	if send(peer, event) != nil {
		t.Fatal("event sent without access check")
	}
}
