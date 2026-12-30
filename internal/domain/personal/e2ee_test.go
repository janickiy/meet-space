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

// TestDeviceCertificate проверяет подпись сертификата устройства и его привязку к аккаунту.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDeviceCertificate(t *testing.T) {
	root, secret, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	userID, deviceID := uuid.NewString(), uuid.NewString()
	transcript := "meetspace/device/v1\n" + userID + "\n" + deviceID + "\n" + base64.StdEncoding.EncodeToString(key)
	reg := DeviceRegistration{
		RootKey: root, DeviceID: deviceID, Label: "Ноутбук", PublicKey: key,
		Certificate: ed25519.Sign(secret, []byte(transcript)),
		Packages:    []KeyPackage{{ID: uuid.NewString(), Data: []byte("public package")}},
	}
	if err := reg.Verify(userID); err != nil {
		t.Fatal(err)
	}
	if err := reg.Verify(uuid.NewString()); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("reused device certificate for a different account: %v", err)
	}
	for _, mutate := range []func(*DeviceRegistration){
		func(r *DeviceRegistration) { r.RootKey = key },
		func(r *DeviceRegistration) { r.PublicKey = root },
		func(r *DeviceRegistration) { r.DeviceID = uuid.NewString() },
		func(r *DeviceRegistration) { r.Certificate = ed25519.Sign(signer, []byte(transcript)) },
	} {
		changed := reg
		mutate(&changed)
		if err := changed.Verify(userID); !errors.Is(err, apperrors.ErrForbidden) {
			t.Fatalf("accepted modified certificate: %v", err)
		}
	}
	for _, label := range []string{"", " ", "\tname", "a\nb", "a\u202eb", strings.Repeat("я", 65)} {
		reg.Label = label
		if err := reg.Verify(userID); !errors.Is(err, apperrors.ErrInvalidInput) {
			t.Fatalf("accepted invalid device label %q: %v", label, err)
		}
	}
	revocation := []byte("meetspace/revoke/v1\n" + userID + "\n" + deviceID)
	if err := VerifyDeviceRevocation(userID, deviceID, root, ed25519.Sign(signer, revocation)); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("device key authorized revocation: %v", err)
	}
}

// TestSignedPackageBatch проверяет подпись и порядок пакетов ключей устройства.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSignedPackageBatch(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	user, device := uuid.NewString(), uuid.NewString()
	a := KeyPackage{ID: uuid.NewString(), Data: []byte{1}}
	b := KeyPackage{ID: uuid.NewString(), Data: []byte{2, 3}}
	msg := "meetspace/packages/v1\n" + user + "\n" + device + "\n" + a.ID + ":AQ==\n" + b.ID + ":AgM="
	batch := PackageBatch{Packages: []KeyPackage{a, b}, Signature: ed25519.Sign(private, []byte(msg))}
	if err := batch.Verify(user, device, public); err != nil {
		t.Fatal(err)
	}
	batch.Packages = []KeyPackage{b, a}
	if err := batch.Verify(user, device, public); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("accepted reordered batch: %v", err)
	}
	for _, packages := range [][]KeyPackage{
		nil, {a, a}, make([]KeyPackage, MaxE2EEBatch+1),
		{{ID: uuid.Nil.String(), Data: []byte{1}}}, {{ID: a.ID, Data: make([]byte, 4097)}},
	} {
		batch.Packages = packages
		if err := batch.Verify(user, device, public); !errors.Is(err, apperrors.ErrInvalidInput) {
			t.Fatalf("invalid batch: %v", err)
		}
	}
}
