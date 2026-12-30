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
	"github.com/janickiy/meet-space/internal/domain/users"
	"github.com/janickiy/meet-space/internal/infrastructure/providers"
	u "github.com/janickiy/meet-space/internal/usecase/integrations"
)

// TestCalendarSyncUsesOnePoolConnection проверяет синхронизацию календаря при
// единственном доступном соединении пула.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCalendarSyncUsesOnePoolConnection(t *testing.T) {
	db := auditDatabase(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	owner, meeting := uuid.NewString(), uuid.NewString()
	if err := db.Create(&users.User{ID: owner, Email: owner + "@example.invalid", PasswordHash: "fixture"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,scheduled_at) VALUES(?,?,'Calendar',?,'scheduled',now())", meeting, owner, uuid.NewString()[:32]).Error; err != nil {
		t.Fatal(err)
	}
	connectionID := uuid.NewString()
	if err := db.Exec("INSERT INTO calendar_connections(id,user_id,provider,status) VALUES(?,?,'mock','connected')", connectionID, owner).Error; err != nil {
		t.Fatal(err)
	}
	adapters, err := providers.NewIntegrations(providers.IntegrationConfig{Calendar: providers.AdapterConfig{Mode: "mock"}})
	if err != nil {
		t.Fatal(err)
	}
	service, err := u.NewService(NewIntegrationRepository(db), adapters, nil, u.Options{PublicURL: "https://example.invalid"})
	if err != nil {
		t.Fatal(err)
	}
	job := jobs.Job{ID: uuid.NewString(), LeaseToken: uuid.NewString(), Kind: "integrations.calendar", ConferenceID: meeting, Version: 1, Payload: []byte("{}")}
	if err := db.Exec(`INSERT INTO background_jobs(id,kind,entity_id,conference_id,dedup_key,state,lease_token,lease_until)
		VALUES(?,?,?,?,?,'processing',?,now()+interval '1 minute')`, job.ID, job.Kind, meeting, meeting, job.ID, job.LeaseToken).Error; err != nil {
		t.Fatal(err)
	}
	waits := pool.Stats().WaitCount
	for _, want := range []error{nil, jobs.ErrSkip} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := service.Handle(ctx, job)
		cancel()
		if !errors.Is(err, want) {
			t.Fatalf("calendar job version %d: got %v, want %v", job.Version, err, want)
		}
		job.Version++
	}
	if stats := pool.Stats(); stats.InUse != 0 || stats.WaitCount != waits {
		t.Fatalf("pool after calendar jobs: in use=%d new waits=%d", stats.InUse, stats.WaitCount-waits)
	}
	var synced int
	if err := db.Raw("SELECT count(*) FROM calendar_event_mappings WHERE conference_id=? AND connection_id=? AND sync_status='synced' AND source_version=1", meeting, connectionID).Scan(&synced).Error; err != nil || synced != 1 {
		t.Fatalf("committed mappings: count=%d error=%v", synced, err)
	}
	var held int
	if err := db.Raw("SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND pid=pg_backend_pid()").Scan(&held).Error; err != nil || held != 0 {
		t.Fatalf("calendar advisory locks after jobs: count=%d error=%v", held, err)
	}
}
