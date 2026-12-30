// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package websocket

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/chat"
	domain "github.com/janickiy/meet-space/internal/domain/realtime"
)

// TestEncryptedConversationDeliveryRequiresMessageAccess проверяет контроль доступа к сообщению и
// состав данных при доставке событий зашифрованной переписки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptedConversationDeliveryRequiresMessageAccess(t *testing.T) {
	user, reply, device, session := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	message := chat.Message{
		ID: uuid.NewString(), ConversationID: uuid.NewString(), ClientRequestID: uuid.NewString(),
		Ciphertext:   append([]byte{0, 1, 0, 2}, bytes.Repeat([]byte{0xff}, chat.MaxCiphertextBytes-4)...),
		E2EEDeviceID: &device, E2EESessionID: &session, ReplyTo: &reply,
		ReplyPreview: &chat.ReplyPreview{ID: reply, Text: "cleared history", Sequence: 5},
	}
	event, err := json.Marshal(domain.Event("message.created", "", map[string]any{
		"conversationId": message.ConversationID, "type": "direct", "message": message,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var delivered []byte

	// write сохраняет отправленное клиенту событие для проверки доставки зашифрованного сообщения.
	//
	// @Parameters:
	//   - raw: Сериализованное событие WebSocket.
	write := func(raw []byte) error { delivered = raw; return nil }
	h := &UserHandler{}
	guard := &reactionDeliveryGuard{}
	for _, accounts := range []AccountChecker{nil, guard} {
		h.accounts = accounts
		if err := h.deliver(context.Background(), user, event, write); err != nil || delivered != nil {
			t.Fatalf("payload delivered without authorization: %v", err)
		}
	}
	guard.allowed = true
	if err := h.deliver(context.Background(), user, event, write); err != nil {
		t.Fatal(err)
	}
	var outbound domain.Envelope
	if err := json.Unmarshal(delivered, &outbound); err != nil {
		t.Fatal(err)
	}
	var data struct{ Message chat.Message }
	if err := json.Unmarshal(outbound.Data, &data); err != nil {
		t.Fatal(err)
	}
	m := data.Message
	if m.ReplyPreview != nil || m.ReplyTo == nil || *m.ReplyTo != reply ||
		m.ClientRequestID != message.ClientRequestID || !bytes.Equal(m.Ciphertext, message.Ciphertext) ||
		m.E2EEDeviceID == nil || *m.E2EEDeviceID != device || m.E2EESessionID == nil || *m.E2EESessionID != session {
		t.Fatal("missing encrypted metadata or exposed historical content")
	}
}
