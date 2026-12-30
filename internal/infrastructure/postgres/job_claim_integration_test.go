// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/jobs"
)

// TestClaimSkipsLockedFutureAndCurrentlyLeasedJobs проверяет пропуск заблокированных, отложенных и
// арендованных заданий при выборе из очереди.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestClaimSkipsLockedFutureAndCurrentlyLeasedJobs(t *testing.T) {
	db := auditDatabase(t)
	ctx := t.Context()
	const kind = "integrations.event"
	due := time.Now().Add(-time.Hour)
	future := due.Add(2 * time.Hour)
	locked, expired, active, scheduled := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, row := range []struct {
		id          string
		availableAt time.Time
	}{
		{locked, due.Add(-time.Minute)},
		{expired, due},
		{active, due.Add(time.Minute)},
		{scheduled, future},
	} {
		if err := db.Exec(`INSERT INTO background_jobs(id,kind,entity_id,conference_id,available_at,dedup_key)
			VALUES (?,?,?,gen_random_uuid(),?,?)`, row.id, kind, row.id, row.availableAt, row.id).Error; err != nil {
			t.Fatal(err)
		}
	}
	oldToken := uuid.NewString()
	for id, leaseUntil := range map[string]time.Time{expired: due, active: future} {
		if err := db.Exec(`UPDATE background_jobs SET state='processing',attempts=1,lease_token=?,lease_until=?
			WHERE id=?`, oldToken, leaseUntil, id).Error; err != nil {
			t.Fatal(err)
		}
	}
	tx := db.Begin()
	defer tx.Rollback()
	if err := tx.Exec("SELECT id FROM background_jobs WHERE id=? FOR UPDATE", locked).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewJobRepository(db)
	claimCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	job, ok, err := repo.Claim(claimCtx, kind, time.Minute)
	if err != nil || !ok || job.ID != expired || job.Attempts != 2 || job.LeaseToken == "" || job.LeaseToken == oldToken {
		t.Fatalf("unexpected recovery claim: id=%q attempts=%d ok=%v error=%v", job.ID, job.Attempts, ok, err)
	}
	if _, ok, err := repo.Claim(claimCtx, kind, time.Minute); err != nil || ok {
		t.Fatalf("claimed an ineligible job: ok=%v error=%v", ok, err)
	}
	if err := repo.Finish(ctx, jobs.Job{ID: expired, LeaseToken: oldToken}, "done", "", nil); !errors.Is(err, jobs.ErrLeaseLost) {
		t.Fatalf("the old owner finished the reclaimed job: %v", err)
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	job, ok, err = repo.Claim(claimCtx, kind, time.Minute)
	if err != nil || !ok || job.ID != locked {
		t.Fatalf("unlocked job was not claimed: id=%q ok=%v error=%v", job.ID, ok, err)
	}
}
