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

// joinWithPendingDelivery подключает участника и удерживает обработчик на доставке события
// политики до явного освобождения.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - m: Менеджер подключений SFU.
func joinWithPendingDelivery(t *testing.T, m *Manager) (media.PeerView, func()) {
	t.Helper()
	entered, unblock := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	t.Cleanup(release)
	m.opts.Emit = func(_ media.Binding, kind string, _ any) error {
		if kind == "media.policy" {
			close(entered)
			<-unblock
		}
		return nil
	}
	binding := lifecycleBinding(uuid.NewString())
	view, err := m.Join(t.Context(), binding)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetPolicy(t.Context(), view.ConferenceID, view.ParticipantID, media.ParticipantPolicy{Version: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("policy event was not delivered")
	}
	return view, release
}

// TestLeaveHonorsDeadlineWhileDeliveryFinishes проверяет соблюдение срока выхода при
// незавершённой доставке события.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestLeaveHonorsDeadlineWhileDeliveryFinishes(t *testing.T) {
	m := newLifecycleManager(t)
	view, release := joinWithPendingDelivery(t, m)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	left := make(chan error, 1)
	go func() { left <- m.Leave(ctx, view.MediaPeerID) }()
	select {
	case err := <-left:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Leave: %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("Leave kept waiting after its deadline")
	}
	if _, ok := m.PeerBinding(view.MediaPeerID); ok {
		t.Fatal("peer still registered")
	}
	release()
	if err := m.Leave(t.Context(), view.MediaPeerID); err != nil {
		t.Fatal(err)
	}
}

// TestCloseConferenceWaitsForDetachedPeer проверяет ожидание завершения работы уже отсоединённого
// участника при закрытии комнаты.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCloseConferenceWaitsForDetachedPeer(t *testing.T) {
	m := newLifecycleManager(t)
	view, release := joinWithPendingDelivery(t, m)
	left := make(chan error, 1)
	go func() { left <- m.Leave(t.Context(), view.MediaPeerID) }()
	waitForPeerRemoval(t, m, view.MediaPeerID)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if err := m.CloseConference(ctx, view.ConferenceID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close returned while the detached peer was still delivering: %v", err)
	}
	if _, err := m.Join(t.Context(), lifecycleBinding(view.ConferenceID)); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("join while conference is closing: %v", err)
	}
	release()
	if err := <-left; err != nil {
		t.Fatal(err)
	}
	if err := m.CloseConference(t.Context(), view.ConferenceID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Join(t.Context(), lifecycleBinding(view.ConferenceID)); err != nil {
		t.Fatal(err)
	}
}

// TestPolicyReconciliationOnlyPublishesChanges проверяет публикацию только изменившихся
// параметров политики комнаты.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPolicyReconciliationOnlyPublishesChanges(t *testing.T) {
	m := newLifecycleManager(t)
	var mu sync.Mutex
	var versions []int64
	m.opts.Emit = func(_ media.Binding, kind string, data any) error {
		if kind == "media.policy" {
			v := data.(map[string]any)["policy"].(media.ParticipantPolicy).Version
			mu.Lock()
			versions = append(versions, v)
			mu.Unlock()
		}
		return nil
	}
	view, err := m.Join(t.Context(), lifecycleBinding(uuid.NewString()))
	if err != nil {
		t.Fatal(err)
	}

	// apply применяет ограничения к тестовому участнику конференции.
	//
	// @Parameters:
	//   - policy: Новые правила для медиапотоков участника.
	apply := func(policy media.ParticipantPolicy) error {
		return m.SetPolicy(t.Context(), view.ConferenceID, view.ParticipantID, policy)
	}
	v1 := media.ParticipantPolicy{Version: 1}
	for range 20 {
		if err := apply(v1); err != nil {
			t.Fatal(err)
		}
	}
	v2 := media.ParticipantPolicy{Version: 2, MicrophoneBlocked: true}
	if err := apply(v2); err != nil {
		t.Fatal(err)
	}
	if err := apply(v1); err != nil {
		t.Fatal(err)
	}
	if err := apply(media.ParticipantPolicy{Version: 2}); !errors.Is(err, media.ErrNegotiation) {
		t.Fatalf("conflicting policy with same version: %v", err)
	}
	limit := time.Now().Add(time.Second)
	for {
		mu.Lock()
		n := len(versions)
		finished := n > 0 && versions[n-1] == 2
		mu.Unlock()
		if finished {
			if n != 2 {
				t.Fatalf("policy events = %d, want 2", n)
			}
			break
		}
		if time.Now().After(limit) {
			t.Fatalf("missing policy update")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestDetachedPeerCannotReclaimScreenSlot проверяет, что отсоединённый участник не может
// повторно занять слот показа экрана.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDetachedPeerCannotReclaimScreenSlot(t *testing.T) {
	m := newLifecycleManager(t)
	room := uuid.NewString()
	old, err := m.Join(t.Context(), lifecycleBinding(room))
	if err != nil {
		t.Fatal(err)
	}
	next, err := m.Join(t.Context(), lifecycleBinding(room))
	if err != nil {
		t.Fatal(err)
	}
	// OfferSources уже получил ссылку peer. После Leave от него может дойти
	// попытка резервирования экрана, прежде чем Pion отклонит старый SDP.
	p, err := m.get(old.MediaPeerID)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Leave(t.Context(), old.MediaPeerID); err != nil {
		t.Fatal(err)
	}
	sources := map[string]media.Source{"1": media.SourceVideoScreen}
	if err := p.reserveSources(sources); !errors.Is(err, media.ErrPeerNotFound) {
		t.Errorf("screen reservation of retired peer: %v", err)
	}
	current, err := m.get(next.MediaPeerID)
	if err != nil {
		t.Fatal(err)
	}
	if err := current.reserveSources(sources); err != nil {
		t.Fatalf("screen reservation of active peer: %v", err)
	}
}
