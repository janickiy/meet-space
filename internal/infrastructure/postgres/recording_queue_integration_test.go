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
	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/records"
	"github.com/janickiy/meet-space/internal/usecase/recorder"
	"github.com/janickiy/meet-space/internal/usecase/recordings"
	"gorm.io/gorm"
)

// TestRecordingQueueWorkerSettlesStopDuringDrain проверяет завершение команды остановки записи при
// выключении обработчика очереди.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingQueueWorkerSettlesStopDuringDrain(t *testing.T) {
	db := auditDatabase(t)
	seedActiveLeases(t, db, 1)
	var rec records.Record
	if err := db.First(&rec).Error; err != nil {
		t.Fatal(err)
	}
	// Другая реплика уже пишет эту конференцию и увидит stopping при опросе.
	if err := db.Model(&rec).Update("status", records.StatusRecording).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return stopConferenceRecordings(tx, rec.ConferenceID)
	}); err != nil {
		t.Fatal(err)
	}
	ctx, drain := context.WithTimeout(t.Context(), 3*time.Second)
	defer drain()
	var event string
	repo := NewRecordRepository(db)
	composites := recorder.NewCompositeService(recorder.CompositeOptions{
		Repository: repo, Config: config.CompositeConfig{MaxActive: 1, LeaseTTL: time.Minute},
		Publish: func(_ context.Context, _ records.Record, kind string) error {
			event = kind
			drain()
			return nil
		},
	})
	worker := recorder.NewWorkerService(repo, composites)
	queue := NewConferenceRecordingRepository(db)
	recordings.NewCommandDispatcher(queue, worker.HandleCommand, composites.CanStart).Run(ctx)
	var cmd RecordingOutbox
	if err := db.Where("record_id = ?", rec.UUID).Take(&cmd).Error; err != nil {
		t.Fatal(err)
	}
	if event != "recording.stopping" || cmd.PublishedAt == nil || cmd.ClaimToken != nil || cmd.Attempts != 1 {
		t.Fatalf("stop during drain: event=%q command=%+v", event, cmd)
	}
	current, err := repo.FindByUUID(t.Context(), rec.UUID)
	if err != nil || current.Status != records.StatusStopping || current.RecorderToken == nil || *current.RecorderToken != *rec.RecorderToken {
		t.Fatalf("stop changed recording ownership: %+v, %v", current, err)
	}
}

// TestRecordingQueueOrdersCommandsAcrossWorkers проверяет соблюдение порядка команд
// записи несколькими обработчиками.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingQueueOrdersCommandsAcrossWorkers(t *testing.T) {
	db := auditDatabase(t)
	ctx := t.Context()
	repo := NewConferenceRecordingRepository(db)
	if err := repo.CheckQueue(ctx); err != nil {
		t.Fatal(err)
	}
	owner, meeting := uuid.NewString(), uuid.NewString()
	if err := db.Exec("INSERT INTO users (id,email,password_hash) VALUES (?, ?, 'fixture')", owner, owner+"@example.invalid").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO conferences(id,owner_id,kind,title,invite_code,status,started_at)
		VALUES (?,?,'meeting','test',?,'active',now())`, meeting, owner, uuid.NewString()[:32]).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,admission_state,joined_at)
		VALUES (?,?,?,'Owner','owner','joined','admitted',now())`, uuid.NewString(), meeting, owner).Error; err != nil {
		t.Fatal(err)
	}
	record, created, err := repo.Start(ctx, owner, meeting, 5)
	if err != nil || !created {
		t.Fatalf("start recording: %v, %v", created, err)
	}
	for range 2 {
		if _, err := repo.Stop(ctx, owner, meeting, record.UUID); err != nil {
			t.Fatal(err)
		}
	}
	other := NewConferenceRecordingRepository(db)

	// assertBlocked проверяет, что второй обработчик не может получить команду записи.
	assertBlocked := func() {
		t.Helper()
		if cmd, err := other.ClaimCommand(ctx, true); !errors.Is(err, apperrors.ErrNotFound) {
			t.Fatalf("unexpected delivery: %+v, %v", cmd, err)
		}
	}

	// expire имитирует истечение срока аренды команды записи.
	//
	// @Parameters:
	//   - id: Идентификатор команды в таблице recording_outbox.
	expire := func(id int64) {
		t.Helper()
		if err := db.Exec("UPDATE recording_outbox SET claimed_until = clock_timestamp() - interval '1 second' WHERE id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.ClaimCommand(ctx, false); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("busy worker claimed a start or bypassed it: %v", err)
	}
	first, err := repo.ClaimCommand(ctx, true)
	if err != nil || first.CommandType != "record.start" || first.RecordID != record.UUID || first.Attempts != 1 || first.ClaimToken == nil {
		t.Fatalf("start command: %+v, %v", first, err)
	}
	assertBlocked()
	expire(first.ID)
	if err := repo.CompleteCommand(ctx, first); !errors.Is(err, records.ErrRecordStateChanged) {
		t.Fatalf("expired worker acknowledged a command: %v", err)
	}
	next, err := other.ClaimCommand(ctx, true)
	if err != nil || next.ID != first.ID || next.Attempts != 2 || next.ClaimToken == nil || *next.ClaimToken == *first.ClaimToken {
		t.Fatalf("reclaim: %+v, %v", next, err)
	}
	for _, err := range []error{repo.CompleteCommand(ctx, first), repo.FailCommand(ctx, first), repo.RetryCommand(ctx, first, time.Minute)} {
		if !errors.Is(err, records.ErrRecordStateChanged) {
			t.Fatalf("stale worker changed another lease: %v", err)
		}
	}
	if err := other.RetryCommand(ctx, next, time.Minute); err != nil {
		t.Fatal(err)
	}
	assertBlocked()
	recorder := NewRecordRepository(db)
	if rows, err := recorder.ListActiveComposite(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("recovery bypassed queued commands: %v, %v", rows, err)
	}
	expire(next.ID)
	retry, err := repo.ClaimCommand(ctx, true)
	if err != nil || retry.ID != first.ID || retry.Attempts != 3 {
		t.Fatalf("retry: %+v, %v", retry, err)
	}
	if err := repo.CompleteCommand(ctx, retry); err != nil {
		t.Fatal(err)
	}
	stop, err := other.ClaimCommand(ctx, false)
	if err != nil || stop.CommandType != "record.stop" || stop.RecordID != record.UUID || stop.Reason != "owner_requested" {
		t.Fatalf("stop command: %+v, %v", stop, err)
	}
	if err := other.CompleteCommand(ctx, stop); err != nil {
		t.Fatal(err)
	}
	assertBlocked()
	if rows, err := recorder.ListActiveComposite(ctx); err != nil || len(rows) != 1 || rows[0].UUID != record.UUID {
		t.Fatalf("unowned recording no longer recoverable: %v, %v", rows, err)
	}
}

// TestRecordingQueueSkipsLockedRecordAndQuarantinesFailure проверяет пропуск заблокированной записи
// и изоляцию ошибочной команды.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingQueueSkipsLockedRecordAndQuarantinesFailure(t *testing.T) {
	db := auditDatabase(t)
	seedActiveLeases(t, db, 2)
	var ids []string
	if err := db.Model(&records.Record{}).Order("id").Pluck("uuid", &ids).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := enqueueRecording(db, id, "record.start", ""); err != nil {
			t.Fatal(err)
		}
		if err := enqueueRecording(db, id, "record.stop", "conference_finished"); err != nil {
			t.Fatal(err)
		}
	}
	repo := NewConferenceRecordingRepository(db)
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT id FROM recording_outbox ORDER BY id LIMIT 1 FOR UPDATE").Error; err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		cmd, err := repo.ClaimCommand(ctx, true)
		if err != nil || cmd.RecordID != ids[1] || cmd.CommandType != "record.start" {
			t.Fatalf("other worker did not skip locked recording: %+v, %v", cmd, err)
		}
		if err := repo.FailCommand(ctx, cmd); err != nil {
			return err
		}
		var failed RecordingOutbox
		if err := db.First(&failed, cmd.ID).Error; err != nil || failed.FailedAt == nil || failed.PublishedAt != nil || failed.ClaimToken != nil {
			t.Fatalf("quarantine: %+v, %v", failed, err)
		}
		stop, err := repo.ClaimCommand(ctx, true)
		if err != nil || stop.RecordID != ids[1] || stop.CommandType != "record.stop" {
			t.Fatalf("later command blocked: %+v, %v", stop, err)
		}
		return repo.CompleteCommand(ctx, stop)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRecordingQueueUpgradeReplaysOnlyUnfinishedTransitions проверяет повторное выполнение только
// незавершённых переходов при обновлении очереди записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingQueueUpgradeReplaysOnlyUnfinishedTransitions(t *testing.T) {
	db := auditDatabase(t, 0)
	if err := RunMigrations(db, copyTableMigrations(t, 108)); err != nil {
		t.Fatal(err)
	}
	repo := NewConferenceRecordingRepository(db)
	if err := repo.CheckQueue(t.Context()); err == nil {
		t.Fatal("worker reported ready before queue migration")
	}
	cases := []struct {
		status, command           string
		owned, published, pending bool
	}{
		{"starting", "record.start", false, true, true},
		{"starting", "record.start", true, true, false},
		{"recording", "record.start", false, true, false},
		{"stopping", "record.start", false, true, false},
		{"stopping", "record.stop", true, true, true},
		{"ready", "record.stop", false, true, false},
		{"failed", "record.start", false, true, false},
		{"starting", "record.start", false, false, true},
	}
	seedActiveLeases(t, db, len(cases))
	var ids []string
	if err := db.Model(&records.Record{}).Order("id").Pluck("uuid", &ids).Error; err != nil {
		t.Fatal(err)
	}
	for i, tc := range cases {
		if err := db.Exec(`UPDATE record SET status = ?, recorder_token = CASE WHEN ? THEN recorder_token END,
			recorder_lease_until = CASE WHEN ? THEN recorder_lease_until END WHERE uuid = ?`, tc.status, tc.owned, tc.owned, ids[i]).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`INSERT INTO recording_outbox(record_id,command_type,published_at,claim_token)
			VALUES (?,?,CASE WHEN ? THEN now() END,gen_random_uuid())`, ids[i], tc.command, tc.published).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := RunMigrations(db, tableMigrationDirectory()); err != nil {
		t.Fatal(err)
	}
	if err := repo.CheckQueue(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, tc := range cases {
		var row RecordingOutbox
		if err := db.Where("record_id = ?", ids[i]).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		if (row.PublishedAt == nil) != tc.pending || row.Attempts != 0 || (tc.published && tc.pending && row.ClaimToken != nil) {
			t.Fatalf("wrong migration result for %+v: %+v", tc, row)
		}
	}
}
