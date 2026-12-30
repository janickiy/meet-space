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
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"
)

// TestEncryptedRequestNormalization проверяет кодирование и идентификацию повторных запросов
// отправки и правки зашифрованных сообщений.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptedRequestNormalization(t *testing.T) {
	frame := append([]byte{0, 1, 0, 2}, bytes.Repeat([]byte{0xf8}, MaxCiphertextBytes-4)...)
	valid := SendRequest{
		ClientRequestID: uuid.NewString(), Ciphertext: frame,
		E2EESessionID: uuid.NewString(), E2EEDeviceID: uuid.NewString(),
	}
	raw, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	var decoded SendRequest
	if err := json.Unmarshal(raw, &decoded); err != nil || !bytes.Equal(decoded.Ciphertext, frame) {
		t.Fatalf("base64 round trip: %v", err)
	}
	_, fingerprint, err := NormalizeSend(decoded)
	if err != nil {
		t.Fatal(err)
	}
	decoded.Ciphertext[31]++
	if _, changed, err := NormalizeSend(decoded); err != nil || fingerprint == changed {
		t.Fatalf("fingerprint must cover encrypted bytes: %v", err)
	}
	plain := SendRequest{ClientRequestID: valid.ClientRequestID, Text: "old"}
	legacy := fmt.Sprintf(`{"clientRequestId":"%s","text":"old"}`, valid.ClientRequestID)
	if _, got, err := NormalizeSend(plain); err != nil || got != fmt.Sprintf("%x", sha256.Sum256([]byte(legacy))) {
		t.Fatalf("legacy retry key changed: %v %s", err, got)
	}
	edit := EditRequest{Ciphertext: frame, E2EEDeviceID: valid.E2EEDeviceID, E2EESessionID: valid.E2EESessionID}
	if _, err := NormalizeEdit(edit); err == nil {
		t.Fatal("encrypted edit without the current version")
	}
	edit.ExpectedVersion = 1
	if _, err := NormalizeEdit(edit); err != nil {
		t.Fatal(err)
	}
	bad := valid
	bad.ReplyTo = "{" + uuid.NewString() + "}"
	if _, _, err := NormalizeSend(bad); err == nil {
		t.Fatal("server would change the authenticated reply ID")
	}
	for name, mutate := range map[string]func(*SendRequest){
		"mixed":          func(r *SendRequest) { r.Text = " " },
		"missing frame":  func(r *SendRequest) { r.Ciphertext = nil },
		"missing device": func(r *SendRequest) { r.E2EEDeviceID = "" },
		"zero session":   func(r *SendRequest) { r.E2EESessionID = uuid.Nil.String() },
		"invalid prefix": func(r *SendRequest) { r.Ciphertext = make([]byte, 128) },
		"truncated":      func(r *SendRequest) { r.Ciphertext = frame[:31] },
		"oversize":       func(r *SendRequest) { r.Ciphertext = append(frame, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			r := valid
			mutate(&r)
			if _, _, err := NormalizeSend(r); err == nil {
				t.Fatal("invalid send accepted")
			}
			if _, err := NormalizeEdit(EditRequest{
				Text: r.Text, Ciphertext: r.Ciphertext, E2EEDeviceID: r.E2EEDeviceID,
				E2EESessionID: r.E2EESessionID, ExpectedVersion: 1,
			}); err == nil {
				t.Fatal("invalid edit accepted")
			}
		})
	}
}

// TestCiphertextRequiresCanonicalBase64 проверяет требование канонической
// записи шифротекста в Base64.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCiphertextRequiresCanonicalBase64(t *testing.T) {
	for _, invalid := range []string{`null`, `""`, `[65]`, `"YQ"`, `"YQ==\n"`, `"YR=="`, `"***"`} {
		var data Ciphertext
		if err := json.Unmarshal([]byte(invalid), &data); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}
