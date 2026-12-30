// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package users

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestQRStartAndProof проверяет каноническую форму запроса входа по QR-коду, привязку к источнику и
// защиту от повторного подтверждения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestQRStartAndProof(t *testing.T) {
	const origin = "https://chat.example.invalid"
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	start := QRStart{ID: uuid.NewString(), PublicKey: pub, Offer: "YQ=="}
	body := strings.Join([]string{origin, start.ID, base64.StdEncoding.EncodeToString(pub), start.Offer}, "\n")
	start.Signature = ed25519.Sign(priv, []byte("meetspace/qr-start/v1\n"+body))
	if err := start.Verify(origin); err != nil {
		t.Fatal(err)
	}
	if start.Verify(origin+":8443") == nil {
		t.Fatal("origin substitution")
	}
	for _, offer := range []string{"", "YQ", "YQ==\n", "YQ\r==", "YQ=!", strings.Repeat("a", 2052)} {
		bad := start
		bad.Offer = offer
		if bad.Verify(origin) == nil || validQROpaque(offer, 2048) {
			t.Fatal("non-canonical offer")
		}
	}
	for _, id := range []string{"", uuid.Nil.String(), "{" + start.ID + "}", strings.ReplaceAll(start.ID, "-", "")} {
		if ValidQRID(id) {
			t.Fatal("ambiguous request ID")
		}
	}
	q := QRRequest{QRStart: start, Nonce: uuid.NewString()}
	proof := QRProof{ID: start.ID, Signature: ed25519.Sign(priv, []byte("meetspace/qr-preview/v1\n"+body+"\n"+q.Nonce))}
	if q.VerifyProof(origin, proof, false) != nil || q.VerifyProof(origin, proof, true) == nil {
		t.Fatal("invalid proof binding")
	}
	q.Nonce = uuid.NewString()
	if q.VerifyProof(origin, proof, false) == nil {
		t.Fatal("proof replay")
	}
}
