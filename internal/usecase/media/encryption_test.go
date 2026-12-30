// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package media

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/config"
	domain "github.com/janickiy/meet-space/internal/domain/media"
	"github.com/janickiy/meet-space/internal/domain/realtime"
)

type encryptedJoinFixture struct {
	joinICEFixture
	peer           string
	ticket, worker domain.Binding
}

// MediaPolicy возвращает политику участника без медиаограничений.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
//   - arg3: Идентификатор участника.
func (f *encryptedJoinFixture) MediaPolicy(context.Context, string, string) (domain.ParticipantPolicy, error) {
	return domain.ParticipantPolicy{}, nil
}

// LockMediaEncryption сверяет признак шифрования и идентификатор
// медиаподключения с ожидаемой привязкой.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - b: Привязка подключения к участнику и устройству.
func (f *encryptedJoinFixture) LockMediaEncryption(_ context.Context, b domain.Binding) error {
	if !b.E2EE || b.E2EEPeerID != f.peer {
		return domain.ErrPolicy
	}
	return nil
}

// Issue запоминает привязку подключения и возвращает тестовый медиабилет.
//
// @Parameters:
//   - b: Привязка участника к подключению.
//   - arg2: Маршрут медиаворкера.
func (f *encryptedJoinFixture) Issue(b domain.Binding, _ domain.Route) (string, error) {
	f.ticket = b
	return "bound", nil
}

// Call запоминает привязку в команде медиаворкера и возвращает подготовленный ответ.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Адрес медиаворкера.
//   - cmd: Команда подключения.
func (f *encryptedJoinFixture) Call(_ context.Context, _ string, cmd domain.Command) (domain.Result, error) {
	f.worker = cmd.Binding
	return f.result, nil
}

// TestEncryptedMediaJoinRequiresSignedPeerBinding проверяет обязательную подписанную привязку
// участника для входа в зашифрованную комнату.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptedMediaJoinRequiresSignedPeerBinding(t *testing.T) {
	f := &encryptedJoinFixture{peer: uuid.NewString()}
	f.result = domain.Result{WorkerID: "worker", MediaPeerID: uuid.NewString(), MaxPeers: 2,
		VideoCapture: domain.VideoCaptureTarget{MaxWidth: 640, MaxHeight: 480, MaxFrameRate: 15}}
	c := NewController(f, f, f, f, f, config.MediaConfig{OperationTimeout: time.Second}, config.RealtimeConfig{})
	c.SetPolicyProvider(f)
	session := realtime.Session{ID: uuid.NewString(), ConferenceID: uuid.NewString(), ParticipantID: uuid.NewString(), UserID: uuid.NewString(), ConnectionID: uuid.NewString()}

	// join обрабатывает запрос на подключение к медиасессии и возвращает ошибку обработчика.
	//
	// @Parameters:
	//   - data: Данные события media.join.
	join := func(data any) error {
		return c.Handle(t.Context(), session, time.Now().Add(time.Hour), realtime.Event("media.join", session.ConferenceID, data))
	}
	if err := join(struct{}{}); !errors.Is(err, domain.ErrPolicy) {
		t.Fatalf("plaintext join: %v", err)
	}
	if err := join(map[string]any{"e2ee": true}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("no peer id: %v", err)
	}
	if err := join(map[string]any{"e2ee": true, "e2eePeerId": uuid.NewString()}); !errors.Is(err, domain.ErrPolicy) {
		t.Fatalf("unregistered peer: %v", err)
	}
	if f.worker.ConnectionID != "" || f.ticket.ConnectionID != "" {
		t.Fatal("unapproved join reached media worker")
	}
	if err := join(map[string]any{"e2ee": true, "e2eePeerId": f.peer}); err != nil {
		t.Fatal(err)
	}
	if !f.worker.E2EE || f.worker.E2EEPeerID != f.peer || f.worker != f.ticket || f.worker.ConnectionID != session.ConnectionID {
		t.Fatal("E2EE binding lost between ticket and worker")
	}
}
