// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package websocket

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	domain "github.com/janickiy/meet-space/internal/domain/realtime"
	usecase "github.com/janickiy/meet-space/internal/usecase/realtime"
)

type handBackend struct {
	usecase.Repository
	usecase.Store
	live    domain.Session
	player  conferences.Participant
	targets []string
	raised  bool
	err     error
}

// Authorize возвращает тестового участника для действий с поднятыми руками.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
//   - arg3: Идентификатор пользователя.
func (b *handBackend) Authorize(context.Context, string, string) (conferences.Participant, error) {
	return b.player, nil
}

// Roster возвращает активную конференцию с одним тестовым участником.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
func (b *handBackend) Roster(context.Context, string) (conferences.Status, []conferences.Participant, error) {
	return conferences.Active, []conferences.Participant{b.player}, nil
}

// Get возвращает тестовую активную сессию подключения.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор подключения.
func (b *handBackend) Get(context.Context, string) (domain.Session, error) { return b.live, nil }

// SetHand сверяет сеанс и запоминает команду изменения состояния рук.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - session: Сеанс отправителя.
//   - targets: Идентификаторы участников.
//   - raised: Требуемое состояние рук.
func (b *handBackend) SetHand(_ context.Context, session domain.Session, targets []string, raised bool) error {
	if session != b.live {
		return apperrors.ErrForbidden
	}
	b.targets, b.raised = targets, raised
	return b.err
}

// Stale имитирует отсутствие устаревших сессий.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Порог последней активности.
//   - arg3: Курсор страницы.
func (*handBackend) Stale(context.Context, time.Time, string) ([]domain.Session, error) {
	return nil, nil
}

// Prune имитирует успешную очистку устаревших подключений.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (*handBackend) Prune(context.Context) error { return nil }

// Subscribe создаёт тестовую подписку без входящих событий.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (*handBackend) Subscribe(context.Context) (domain.Subscription, error) {
	return handSubscription{}, nil
}

type handSubscription struct{}

// Receive дожидается отмены подписки вместо получения события.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
func (handSubscription) Receive(ctx context.Context) (domain.Bus, error) {
	<-ctx.Done()
	return domain.Bus{}, ctx.Err()
}

// Close имитирует успешное закрытие подписки.
func (handSubscription) Close() error { return nil }

// TestHandSetProtocol проверяет разбор команды поднятия руки, ответы сервера и
// защиту от устаревших сессий.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestHandSetProtocol(t *testing.T) {
	c := queueClient()
	defer c.Stop("test")
	c.session = domain.Session{ID: uuid.NewString(), ConferenceID: uuid.NewString(), ParticipantID: uuid.NewString(), UserID: uuid.NewString(), ConnectionID: uuid.NewString(), Status: "connected"}
	c.expiresAt = time.Now().Add(time.Hour)
	b := &handBackend{live: c.session, player: conferences.Participant{ID: c.session.ParticipantID, ConferenceID: c.session.ConferenceID, UserID: &c.session.UserID, Role: conferences.ParticipantRole, Status: conferences.Joined}}
	hub, err := usecase.NewHub(b, b, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Shutdown()
	c.handler.hub = hub

	// send отправляет команду изменения состояния поднятой руки и сверяет единственный ответ с
	// запросом.
	//
	// @Parameters:
	//   - room: Идентификатор конференции в команде.
	//   - payload: Данные команды в формате JSON.
	//   - kind: Ожидаемый тип ответа.
	//   - expected: Ожидаемые данные ответа в формате JSON.
	send := func(room, payload, kind, expected string) {
		t.Helper()
		b.targets = nil
		request := domain.Event("hand.set", room, json.RawMessage(payload))
		raw, err := json.Marshal(request)
		if err != nil || !c.handleMessage(raw) || len(c.out) != 1 {
			t.Fatalf("no single response to %s: %v", payload, err)
		}
		response := <-c.out
		if response.Type != kind || response.ConferenceID != c.session.ConferenceID || response.ReplyTo != request.ID || string(response.Data) != expected {
			t.Fatalf("%s: %s %s replyTo=%q", payload, response.Type, response.Data, response.ReplyTo)
		}
	}
	room := c.session.ConferenceID
	for _, invalid := range []string{
		`{}`, `null`, `[]`, `{"raised":null}`, `{"raised":1}`, `{"raised":"false"}`,
		`{"raised":true,"raised":false}`, `{"Raised":true}`, `{"raised":true,"all":false,"all":false}`,
		`{"raised":true,"all":true}`, `{"raised":false,"all":null}`, `{"raised":false,"all":1}`,
		`{"raised":false,"participantId":null}`, `{"raised":false,"participantId":"bad"}`,
		`{"raised":false,"participantId":"00000000-0000-0000-0000-000000000000"}`,
		`{"raised":false,"all":true,"participantId":"` + c.session.ParticipantID + `"}`,
		`{"raised":true,"handRaisedAt":1}`, `{"raised":true,"senderParticipantId":"other"}`,
	} {
		send(room, invalid, "error", `{"code":"invalid_hand"}`)
		if b.targets != nil {
			t.Fatalf("invalid request reached presence store: %s", invalid)
		}
	}
	send(uuid.NewString(), `{"raised":true}`, "error", `{"code":"invalid_envelope"}`)
	send(room, `{"raised":false,"all":true}`, "error", `{"code":"hand_forbidden"}`)
	send(room, `{"raised":true}`, "ack", `{"type":"hand.set"}`)
	if !b.raised || !slices.Equal(b.targets, []string{c.session.ParticipantID}) {
		t.Fatalf("unexpected raise: %v %v", b.raised, b.targets)
	}
	send(room, `{"raised":false,"participantId":"`+c.session.ParticipantID+`"}`, "ack", `{"type":"hand.set"}`)
	if b.raised || !slices.Equal(b.targets, []string{c.session.ParticipantID}) {
		t.Fatalf("unexpected lower: %v %v", b.raised, b.targets)
	}
	b.err = apperrors.ErrUnavailable
	send(room, `{"raised":true}`, "error", `{"code":"hand_unavailable"}`)
	b.live.ID = uuid.NewString()
	send(room, `{"raised":true}`, "error", `{"code":"hand_forbidden"}`)
	if b.targets != nil {
		t.Fatal("stale session reached presence store")
	}
}
