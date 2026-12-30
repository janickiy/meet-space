// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package chat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

// MaxCiphertextBytes bounds a binary RFC 9420 frame, including protected file metadata.
const MaxCiphertextBytes = 48 << 10

// Ciphertext accepts only canonical, padded base64 on the JSON API.
type Ciphertext []byte

// HideReplyPreview скрывает цитату из недоступной истории. В зашифрованном чате сохраняет UUID
// исходного сообщения, поскольку он участвует в проверке подлинности ответа.
func (m *Message) HideReplyPreview() {
	m.ReplyPreview = nil
	if m.Ciphertext == nil {
		m.ReplyTo = nil
	}
}

// UnmarshalJSON разбирает строку Base64 с шифротекстом и проверяет ограничения формата.
//
// @Parameters:
//   - raw: строка шифротекста в формате JSON.
func (c *Ciphertext) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || len(s) == 0 ||
		len(s) > base64.StdEncoding.EncodedLen(MaxCiphertextBytes) || strings.ContainsAny(s, "\r\n") {
		return apperrors.ErrInvalidInput
	}
	data, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return apperrors.ErrInvalidInput
	}
	*c = data
	return nil
}

// messageUUID проверяет UUID, запрещая изменение его представления в подписанных данных.
//
// @Parameters:
//   - value: идентификатор сообщения для проверки.
//   - protected: требуется ли сохранить исходную запись UUID без изменений.
func messageUUID(value string, protected bool) (string, error) {
	canonical, err := UUID(value)
	if err != nil {
		return "", err
	}
	if protected && canonical != value {
		return "", apperrors.New(apperrors.ErrInvalidInput, "expected a canonical message metadata ID")
	}
	return canonical, nil
}

// validateEnvelope проверяет только открытые поля сообщения. Подлинность и содержимое кадра MLS
// проверяет получатель.
//
// @Parameters:
//   - text: открытая часть сообщения.
//   - ciphertext: бинарный кадр зашифрованного сообщения.
//   - sessionID: идентификатор сеанса шифрования переписки.
//   - deviceID: идентификатор устройства участника.
func validateEnvelope(text string, ciphertext Ciphertext, sessionID, deviceID string) error {
	if ciphertext == nil && sessionID == "" && deviceID == "" {
		return nil
	}
	if text != "" || len(ciphertext) < 32 || len(ciphertext) > MaxCiphertextBytes ||
		!bytes.HasPrefix(ciphertext, []byte{0, 1, 0, 2}) {
		return apperrors.New(apperrors.ErrInvalidInput, "expected an MLS 1.0 private message without plaintext")
	}
	for _, id := range []string{sessionID, deviceID} {
		if _, err := messageUUID(id, true); err != nil {
			return err
		}
	}
	return nil
}

// NormalizeEdit проверяет поля редактируемого сообщения в зависимости от режима шифрования.
//
// @Parameters:
//   - request: новые данные сообщения и поля шифрования.
func NormalizeEdit(request EditRequest) (EditRequest, error) {
	if err := validateEnvelope(request.Text, request.Ciphertext, request.E2EESessionID, request.E2EEDeviceID); err != nil {
		return request, err
	}
	if request.Ciphertext != nil && request.ExpectedVersion < 1 {
		return request, apperrors.New(apperrors.ErrInvalidInput, "encrypted edits require the current message version")
	}
	text, err := NormalizeText(request.Text, true)
	request.Text = text
	return request, err
}
