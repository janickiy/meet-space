// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package personal

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

// TestEncryptionSyncValidation проверяет идентификаторы, версии и
// подтверждения запросов синхронизации.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptionSyncValidation(t *testing.T) {
	id := uuid.NewString()
	proof := SyncProof{DeviceID: uuid.NewString(), Revision: 1, Signature: make([]byte, ed25519.SignatureSize)}
	if err := proof.Validate(SyncBackup, id); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", uuid.Nil.String(), "not-a-uuid", "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA"} {
		if err := proof.Validate(SyncPair, bad); !errors.Is(err, apperrors.ErrInvalidInput) {
			t.Fatalf("accepted noncanonical ID %q", bad)
		}
	}
	if err := proof.Validate("unknown", id); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("accepted invalid kind")
	}
	for _, revision := range []int64{-1, 0, 1 << 53} {
		proof.Revision = revision
		if err := proof.Validate(SyncChunk, id); !errors.Is(err, apperrors.ErrInvalidInput) {
			t.Fatalf("accepted invalid revision %d", revision)
		}
	}
	for _, encoded := range []string{"", "Zg", "Zg=", "Zg==\n", "Zg\r==", "Zh==", "_A=="} {
		if _, err := (SyncWrite{Data: encoded}).Decode(SyncRecovery); !errors.Is(err, apperrors.ErrInvalidInput) {
			t.Fatalf("accepted invalid base64 %q", encoded)
		}
	}
	for kind, maxBytes := range map[SyncKind]int{SyncPair: 8 << 10, SyncRecovery: 8 << 10, SyncBackup: 640 << 10, SyncChunk: 640 << 10, SyncTransfer: 640 << 10} {
		for _, size := range []int{maxBytes, maxBytes + 1} {
			w := SyncWrite{Data: base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", size)))}
			data, err := w.Decode(kind)
			if size == maxBytes && (err != nil || len(data) != size) || size > maxBytes && !errors.Is(err, apperrors.ErrInvalidInput) {
				t.Fatalf("invalid size check for %s %d: %v", kind, size, err)
			}
		}
	}
}
