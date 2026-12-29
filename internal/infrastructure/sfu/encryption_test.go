package sfu

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/media"
)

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
