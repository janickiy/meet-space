// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package security

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/media"
)

// TestMediaTicketBindingAndExpiry проверяет привязку и срок действия билета медиаподключения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestMediaTicketBindingAndExpiry(t *testing.T) {
	const ttl = 45 * time.Second
	for _, tc := range []struct {
		name      string
		remaining time.Duration
	}{
		{"ticket lifetime", time.Hour},
		{"authorization lifetime", 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tickets, err := NewMediaTickets(strings.Repeat("a", 32), ttl)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Unix(1_800_000_000, 0).UTC()
			tickets.now = func() time.Time { return now }
			binding := media.Binding{
				ConferenceID: uuid.NewString(), ParticipantID: uuid.NewString(), UserID: uuid.NewString(),
				SessionID: uuid.NewString(), ConnectionID: uuid.NewString(), AuthorizationExpiresAt: now.Add(tc.remaining),
			}
			route := media.Route{WorkerID: "test-worker", Endpoint: "http://worker.invalid", LeaseID: uuid.NewString()}
			ticket, err := tickets.Issue(binding, route)
			if err != nil {
				t.Fatal(err)
			}
			now = now.Add(min(ttl, tc.remaining) - time.Second)
			gotBinding, gotRoute, err := tickets.Verify(ticket)
			if err != nil || gotBinding != binding || gotRoute != route {
				t.Fatal("valid ticket did not preserve the media session and route")
			}
			now = now.Add(time.Second)
			gotBinding, gotRoute, err = tickets.Verify(ticket)
			if !errors.Is(err, media.ErrUnauthorized) || gotBinding != (media.Binding{}) || gotRoute != (media.Route{}) {
				t.Fatal("expired ticket returned usable authorization")
			}
		})
	}
}
