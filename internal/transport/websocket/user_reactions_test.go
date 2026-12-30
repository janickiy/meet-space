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

	"github.com/google/uuid"
	domain "github.com/janickiy/meet-space/internal/domain/realtime"
)

type reactionDeliveryGuard struct {
	AccountChecker
	args    [3]string
	allowed bool
}

// WithConversationMessageDelivery запоминает адресата и вызывает доставку
// только для разрешённых сообщений.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - id: Идентификатор переписки.
//   - user: Идентификатор получателя.
//   - messageID: Идентификатор сообщения.
//   - deliver: Функция доставки события.
func (g *reactionDeliveryGuard) WithConversationMessageDelivery(_ context.Context, id, user, messageID string, deliver func(bool, int64) error) (bool, error) {
	g.args = [3]string{id, user, messageID}
	if !g.allowed {
		return false, nil
	}
	return true, deliver(true, 10)
}

// TestUserReactionInvalidationUsesMessageVisibility проверяет учёт видимости сообщения при
// оповещении об изменении реакций.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestUserReactionInvalidationUsesMessageVisibility(t *testing.T) {
	conversationID, user, messageID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	payload := map[string]any{"conversationId": conversationID, "messageId": messageID, "selected": true}
	event, err := json.Marshal(domain.Event(domain.MessageReactionsUpdated, "", payload))
	if err != nil {
		t.Fatal(err)
	}
	guard := &reactionDeliveryGuard{}
	h := &UserHandler{accounts: guard}
	var delivered []byte

	// write сохраняет отправленное клиенту событие для проверки доставки реакции.
	//
	// @Parameters:
	//   - raw: Сериализованное событие WebSocket.
	write := func(raw []byte) error { delivered = raw; return nil }
	if err := h.deliver(context.Background(), user, event, write); err != nil || delivered != nil || guard.args != ([3]string{conversationID, user, messageID}) {
		t.Fatalf("invalidation bypassed message scope or used wrong scope: %s %v %v", delivered, guard.args, err)
	}
	guard.allowed = true
	if err := h.deliver(context.Background(), user, event, write); err != nil {
		t.Fatal(err)
	}
	var outbound domain.Envelope
	if err := json.Unmarshal(delivered, &outbound); err != nil || outbound.Type != domain.MessageReactionsUpdated {
		t.Fatalf("missing invalidation: %s %v", delivered, err)
	}
	var fields map[string]string
	want := map[string]string{"conversationId": conversationID, "messageId": messageID}
	if err := json.Unmarshal(outbound.Data, &fields); err != nil || !reflect.DeepEqual(fields, want) {
		t.Fatalf("unexpected invalidation payload: %s %v", outbound.Data, err)
	}
}
