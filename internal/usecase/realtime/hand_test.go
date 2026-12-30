// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	domain "github.com/janickiy/meet-space/internal/domain/realtime"
)

type handRoom struct {
	Repository
	Store
	status   conferences.Status
	roster   []conferences.Participant
	sessions []domain.Session
	targets  []string
	raised   bool
}

// AuthorizeClient проверяет данные подключения и возвращает участника с текущей ролью.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - room: Идентификатор конференции.
//   - user: Идентификатор пользователя.
//   - client: Идентификатор клиента.
func (r *handRoom) AuthorizeClient(_ context.Context, room, user, client string) (conferences.Participant, error) {
	if room != "room" || user != "user" || client != "client" {
		return conferences.Participant{}, apperrors.ErrForbidden
	}
	// Роль могла измениться между авторизацией и получением списка.
	return conferences.Participant{ID: "me", Role: conferences.Owner}, nil
}

// Roster возвращает состояние тестовой комнаты и список участников.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
func (r *handRoom) Roster(context.Context, string) (conferences.Status, []conferences.Participant, error) {
	return r.status, r.roster, nil
}

// Get возвращает первую сессию тестовой комнаты.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор сеанса.
func (r *handRoom) Get(context.Context, string) (domain.Session, error) { return r.sessions[0], nil }

// Active возвращает активные сеансы тестовой конференции.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
func (r *handRoom) Active(context.Context, string) ([]domain.Session, error) {
	return r.sessions, nil
}

// SetHand запоминает участников и новое состояние их рук.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Сеанс инициатора.
//   - targets: Идентификаторы участников.
//   - raised: Требуемое состояние рук.
func (r *handRoom) SetHand(_ context.Context, _ domain.Session, targets []string, raised bool) error {
	r.targets, r.raised = targets, raised
	return nil
}

// newHandRoom создаёт тестовую комнату с подключённым участником для проверки управления руками.
func newHandRoom() *handRoom {
	me := domain.Session{ID: "session", ParticipantID: "me", UserID: "user", ClientID: "client", ConnectionID: "a", ConferenceID: "room", Status: "connected"}
	return &handRoom{status: conferences.Active, sessions: []domain.Session{me}, roster: []conferences.Participant{
		{ID: "me", ConferenceID: "room", UserID: &me.UserID, Role: conferences.ParticipantRole, Status: conferences.Joined},
		{ID: "user", ConferenceID: "room", Role: conferences.ParticipantRole, Status: conferences.Joined},
		{ID: "guest", ConferenceID: "room", Role: conferences.Guest, Status: conferences.Joined},
		{ID: "co", ConferenceID: "room", Role: conferences.CoHost, Status: conferences.Joined},
		{ID: "waiting", ConferenceID: "room", Role: conferences.ParticipantRole, Status: conferences.Waiting},
		{ID: "left", ConferenceID: "room", Role: conferences.ParticipantRole, Status: conferences.Joined, ChatLeft: true},
		{ID: "kicked", ConferenceID: "room", Role: conferences.ParticipantRole, Status: conferences.Kicked},
	}}
}

// TestHandModeration проверяет разрешения участников и ведущих на поднятие и опускание рук.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestHandModeration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		role   conferences.Role
		change domain.HandChange
		want   []string
	}{
		{"guest raises own", conferences.Guest, domain.HandChange{Raised: true}, []string{"me"}},
		{"member lowers own", conferences.ParticipantRole, domain.HandChange{}, []string{"me"}},
		{"member cannot lower another", conferences.ParticipantRole, domain.HandChange{ParticipantID: "user"}, nil},
		{"member cannot lower all", conferences.ParticipantRole, domain.HandChange{All: true}, nil},
		{"owner cannot raise another", conferences.Owner, domain.HandChange{Raised: true, ParticipantID: "co"}, nil},
		{"owner lowers cohost", conferences.Owner, domain.HandChange{ParticipantID: "co"}, []string{"co"}},
		{"owner lowers all", conferences.Owner, domain.HandChange{All: true}, []string{"me", "user", "guest", "co"}},
		{"owner cannot target unknown", conferences.Owner, domain.HandChange{ParticipantID: "other"}, nil},
		{"owner cannot target waiting", conferences.Owner, domain.HandChange{ParticipantID: "waiting"}, nil},
		{"cohost cannot lower guest", conferences.CoHost, domain.HandChange{ParticipantID: "guest"}, nil},
		{"cohost cannot lower peer", conferences.CoHost, domain.HandChange{ParticipantID: "co"}, nil},
		{"cohost lowers member", conferences.CoHost, domain.HandChange{ParticipantID: "user"}, []string{"user"}},
		{"cohost lowers all", conferences.CoHost, domain.HandChange{All: true}, []string{"me", "user"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newHandRoom()
			r.roster[0].Role = tc.role
			h := Hub{repo: r, store: r}
			err := h.SetHand(t.Context(), r.sessions[0], tc.change)
			var wantErr error
			if tc.want == nil {
				wantErr = apperrors.ErrForbidden
			}
			if !errors.Is(err, wantErr) || !slices.Equal(r.targets, tc.want) || r.raised != (tc.want != nil && tc.change.Raised) {
				t.Fatalf("targets=%v raised=%v err=%v", r.targets, r.raised, err)
			}
		})
	}
}

// TestHandRequiresActiveMembership проверяет требование активного членства и допуска в конференцию
// для изменения состояния руки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestHandRequiresActiveMembership(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*handRoom)
	}{
		{"finished", func(r *handRoom) { r.status = conferences.Finished }},
		{"left", func(r *handRoom) { r.roster[0].ChatLeft = true }},
		{"kicked", func(r *handRoom) { r.roster[0].Status = conferences.Kicked }},
		{"different room", func(r *handRoom) { r.roster[0].ConferenceID = "elsewhere" }},
		{"other user", func(r *handRoom) { r.roster[0].UserID = nil }},
		{"different connection", func(r *handRoom) { r.sessions[0].ConnectionID = "replaced" }},
		{"offline", func(r *handRoom) { r.sessions[0].Status = "disconnected" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newHandRoom()
			session := r.sessions[0]
			tc.edit(r)
			h := Hub{repo: r, store: r}
			if h.SetHand(t.Context(), session, domain.HandChange{Raised: true}) == nil || r.targets != nil {
				t.Fatal("ineligible session changed hand")
			}
		})
	}
}

type handSocket struct{ events []domain.Envelope }

// Offer добавляет событие в буфер тестового подключения.
//
// @Parameters:
//   - e: Событие с состоянием комнаты.
func (s *handSocket) Offer(e domain.Envelope) bool {
	s.events = append(s.events, e)
	return true
}

// Stop имитирует остановку тестового подключения без дополнительных действий.
//
// @Parameters:
//   - arg1: Причина остановки.
func (s *handSocket) Stop(string) {}

// TestHandStateAcrossHubs проверяет распространение очереди поднятых рук между узлами конференции.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestHandStateAcrossHubs(t *testing.T) {
	room := newHandRoom()
	room.sessions = append(room.sessions,
		domain.Session{ParticipantID: "user", ConnectionID: "b", ConferenceID: "room", HandRaisedAt: 1234},
		domain.Session{ParticipantID: "user", ConnectionID: "c", ConferenceID: "room", HandRaisedAt: 1235},
		domain.Session{ParticipantID: "waiting", ConnectionID: "d", ConferenceID: "room", HandRaisedAt: 1236})
	for _, session := range room.sessions[:2] {
		socket := &handSocket{}
		h := Hub{repo: room, store: room, ctx: t.Context(), local: map[string]*localSocket{
			session.ConnectionID: {session: session, ready: true, socket: socket},
		}}
		h.deliver(domain.Bus{Kind: "changed", ConferenceID: "other"})
		h.deliver(domain.Bus{Kind: "changed", ConferenceID: "room"})
		if len(socket.events) != 1 || socket.events[0].Type != "conference.state" {
			t.Fatalf("unexpected events: %+v", socket.events)
		}
		var state domain.State
		if err := json.Unmarshal(socket.events[0].Data, &state); err != nil {
			t.Fatal(err)
		}
		if state.ConnectionID != session.ConnectionID || state.ParticipantID != session.ParticipantID {
			t.Fatal("state was addressed to another session")
		}
		raised := 0
		for _, p := range state.Participants {
			if p.ID == "waiting" {
				t.Fatal("waiting room leaked")
			}
			if p.HandRaisedAt != 0 {
				raised++
				if p.ID != "user" || !p.Online || p.Connections != 2 || p.HandRaisedAt != 1234 {
					t.Fatalf("wrong hand: %+v", p)
				}
			}
		}
		if raised != 1 {
			t.Fatalf("expected one raised hand, got %d", raised)
		}
	}
	room.sessions = room.sessions[:1]
	h := Hub{repo: room, store: room}
	state, err := h.state(t.Context(), room.sessions[0])
	if err != nil || state.Participants[1].Online || state.Participants[1].HandRaisedAt != 0 {
		t.Fatalf("offline hand: %+v, %v", state, err)
	}
}
