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
	"github.com/pion/interceptor"
	pion "github.com/pion/webrtc/v4"
)

type pauseAdmission struct {
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

// NewInterceptor приостанавливает первое создание перехватчика WebRTC до сигнала продолжения.
//
// @Parameters:
//   - arg1: Идентификатор медиаподключения.
func (f *pauseAdmission) NewInterceptor(string) (interceptor.Interceptor, error) {
	f.once.Do(func() { close(f.started); <-f.resume })
	return &interceptor.NoOp{}, nil
}

// TestCloseConferenceWaitsForPendingPeerCreation проверяет ожидание создаваемого
// подключения при закрытии конференции.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCloseConferenceWaitsForPendingPeerCreation(t *testing.T) {
	m := newLifecycleManager(t)
	factory := &pauseAdmission{started: make(chan struct{}), resume: make(chan struct{})}
	release := sync.OnceFunc(func() { close(factory.resume) })
	t.Cleanup(release)
	registry := &interceptor.Registry{}
	registry.Add(factory)
	m.api = pion.NewAPI(pion.WithInterceptorRegistry(registry))
	binding := lifecycleBinding(uuid.NewString())
	result := make(chan error, 1)
	go func() { _, err := m.Join(t.Context(), binding); result <- err }()
	select {
	case <-factory.started:
	case <-time.After(time.Second):
		t.Fatal("Pion construction did not start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if err := m.CloseConference(ctx, binding.ConferenceID); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("room ended with pending construction: %v", err)
	}
	release()
	if err := <-result; !errors.Is(err, media.ErrUnavailable) {
		t.Errorf("old join crossed the end of the conference: %v", err)
	}
	if err := m.CloseConference(t.Context(), binding.ConferenceID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Join(t.Context(), binding); err != nil {
		t.Fatalf("new conference: %v", err)
	}
}
