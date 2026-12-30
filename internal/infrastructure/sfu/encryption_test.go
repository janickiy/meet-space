// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package sfu

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/media"
)

// TestEncryptedRoomCannotMixModesOrSubscribeEgress проверяет запрет смешивания режимов и серверной
// подписки на поток зашифрованной комнаты.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptedRoomCannotMixModesOrSubscribeEgress(t *testing.T) {
	ctx := context.Background()
	manager := newLifecycleManager(t)
	protected, normal := uuid.NewString(), uuid.NewString()
	secure := lifecycleBinding(protected)
	secure.E2EE, secure.E2EEPeerID = true, uuid.NewString()
	if _, err := manager.Join(ctx, secure); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Join(ctx, lifecycleBinding(protected)); !errors.Is(err, media.ErrPolicy) {
		t.Fatalf("plaintext join: %v", err)
	}
	if _, err := manager.SubscribeRecording(ctx, protected, uuid.NewString()); !errors.Is(err, media.ErrPolicy) {
		t.Fatalf("egress: %v", err)
	}
	stream, err := manager.SubscribeRecording(ctx, normal, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	secure = lifecycleBinding(normal)
	secure.E2EE, secure.E2EEPeerID = true, uuid.NewString()
	if _, err := manager.Join(ctx, secure); !errors.Is(err, media.ErrPolicy) {
		t.Fatalf("encrypted join after egress: %v", err)
	}
	if _, err := manager.Join(ctx, lifecycleBinding(normal)); err != nil {
		t.Fatal(err)
	}
}
