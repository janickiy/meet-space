// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package calls

import (
	"context"
	"testing"
	"time"

	domain "github.com/janickiy/meet-space/internal/domain/calls"
)

type expiryRepository struct {
	Repository
	snapshot, locked domain.Call
}

func (r expiryRepository) Active(context.Context, string) (*domain.Call, error) {
	return &r.snapshot, nil
}

func (r expiryRepository) Change(_ context.Context, _, id, action, _ string) (domain.Call, bool, error) {
	if id != r.snapshot.ID || action != "expire" {
		return domain.Call{}, false, context.Canceled
	}
	return r.locked, !r.locked.Active(), nil
}

func TestActiveUsesLockedCallAfterExpiryCheck(t *testing.T) {
	past, future := time.Now().Add(-time.Minute), time.Now().Add(time.Minute)
	// Пока сервис проверял старый снимок, другая транзакция могла принять вызов или продлить аренду.
	ringing := domain.Call{ID: "call", Status: "ringing", ExpiresAt: past}
	stale := domain.Call{ID: "call", Status: "accepted", CallerLeaseUntil: &past, CalleeLeaseUntil: &future}
	active := domain.Call{ID: "call", Status: "accepted", CallerLeaseUntil: &future, CalleeLeaseUntil: &future}
	for _, tc := range []struct {
		name             string
		snapshot, locked domain.Call
		wantActive       bool
	}{
		{"accepted", ringing, active, true},
		{"renewed", stale, active, true},
		{"expired", ringing, domain.Call{ID: "call", Status: "missed"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := Service{Repo: expiryRepository{snapshot: tc.snapshot, locked: tc.locked}}
			got, err := svc.Active(t.Context(), "caller")
			if err != nil || (got != nil) != tc.wantActive || (got != nil && *got != tc.locked) {
				t.Fatalf("Active() = %+v, %v, want active=%v with locked state", got, err, tc.wantActive)
			}
		})
	}
}
