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
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/media"
)

func TestSignalFailureClosesOnlyItsPeer(t *testing.T) {
	for _, replace := range []bool{false, true} {
		name := "active"
		if replace {
			name = "replaced"
		}
		t.Run(name, func(t *testing.T) {
			m := newLifecycleManager(t)
			started, fail := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(fail) })
			t.Cleanup(release)
			publish := func(_ media.Binding, kind string, _ any) error {
				if kind == "media.policy" {
					close(started)
					<-fail
					return errors.New("delivery failed")
				}
				return nil
			}
			m.opts.Emit = publish
			binding := lifecycleBinding(uuid.NewString())
			first, err := m.Join(t.Context(), binding)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.SetPolicy(t.Context(), first.ConferenceID, first.ParticipantID, media.ParticipantPolicy{Version: 1}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("publish not started")
			}

			if !replace {
				release()
				waitForPeerRemoval(t, m, first.MediaPeerID)
				return
			}
			left := make(chan error, 1)
			go func() { left <- m.Leave(context.Background(), first.MediaPeerID) }()
			waitForPeerRemoval(t, m, first.MediaPeerID)
			second, err := m.Join(t.Context(), binding)
			if err != nil {
				t.Fatal(err)
			}
			if second.MediaPeerID == first.MediaPeerID {
				t.Fatal("expected a fresh media peer")
			}
			release()
			if err := <-left; err != nil {
				t.Fatal(err)
			}
			if _, active := m.PeerBinding(second.MediaPeerID); !active {
				t.Fatal("old delivery failure closed replacement media peer")
			}
		})
	}
}

func waitForPeerRemoval(t *testing.T, m *Manager, id string) {
	t.Helper()
	until := time.Now().Add(time.Second)
	for {
		if _, ok := m.PeerBinding(id); !ok {
			return
		}
		if time.Now().After(until) {
			t.Fatal("peer still registered")
		}
		time.Sleep(time.Millisecond)
	}
}
