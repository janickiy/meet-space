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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/records"
	"gorm.io/gorm"
)

// TestLeaseRecoveryBatchCanReachTheFirstAvailableRecording проверяет поиск первой доступной записи
// при заполненной арендованными записями выборке.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestLeaseRecoveryBatchCanReachTheFirstAvailableRecording(t *testing.T) {
	db := auditDatabase(t)
	seedActiveLeases(t, db, 101)
	var last records.Record
	if err := db.Order("id DESC").First(&last).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE record SET created_at=clock_timestamp(), recorder_lease_until=clock_timestamp()- interval '1 minute' WHERE id=?`, last.ID).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRecordRepository(db)
	rows, err := repo.ListActiveComposite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != last.ID {
		t.Fatalf("recovery selected %d rows, expected only the 101st expired lease", len(rows))
	}
	token := uuid.NewString()
	ok, err := repo.ClaimComposite(t.Context(), last, token, "recovered", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim expired lease: %v, %v", ok, err)
	}
}

// seedActiveLeases создаёт записи с действующей арендой обработки.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - db: Подключение к тестовой базе PostgreSQL.
//   - count: Количество записей.
func seedActiveLeases(t *testing.T, db *gorm.DB, count int) {
	t.Helper()
	owner := uuid.NewString()
	if err := db.Exec("INSERT INTO users (id,email,password_hash) VALUES (?, ?, 'fixture')", owner, owner+"@example.invalid").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO conferences(id,owner_id,kind,title,invite_code,status,started_at)
 SELECT gen_random_uuid(),?,'meeting','test',md5(i::text),'active',clock_timestamp() FROM generate_series(1,?) AS i`, owner, count).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO record(uuid,conference_id,platform_conference_id,mode,source_type,transport_type,status,quality_mode,recorder_token,recorder_lease_until,created_at)
 SELECT gen_random_uuid(),id,id,'composite','conference','sfu','finalizing','manual',gen_random_uuid(),clock_timestamp()+interval '10 minutes',clock_timestamp()-interval '1 hour' FROM conferences`).Error; err != nil {
		t.Fatal(err)
	}
}

// TestRecordingClaimRejectsStaleStateOrOwner проверяет отклонение захвата записи при
// изменении состояния или владельца.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingClaimRejectsStaleStateOrOwner(t *testing.T) {
	db := auditDatabase(t)
	seedActiveLeases(t, db, 1)
	if err := db.Exec("UPDATE record SET status='recording',recorder_lease_until=clock_timestamp()-interval '1 minute'").Error; err != nil {
		t.Fatal(err)
	}
	var current records.Record
	if err := db.First(&current).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRecordRepository(db)
	for _, stage := range []string{"state", "owner"} {
		stale := current
		if stage == "state" {
			stale.Status = records.StatusStarting
		} else {
			stale.RecorderToken = nil
		}
		claimed, err := repo.ClaimComposite(t.Context(), stale, uuid.NewString(), "test", time.Minute)
		if err != nil || claimed {
			t.Fatalf("claimed using stale %s: %v, %v", stage, claimed, err)
		}
	}
}

// TestArtifactVerificationWaitsForPublicationCommit проверяет, что решение о компенсации ожидает
// завершения транзакции публикации ссылки на файл.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestArtifactVerificationWaitsForPublicationCommit(t *testing.T) {
	db := auditDatabase(t)
	seedActiveLeases(t, db, 1)
	record := records.Record{}
	if err := db.First(&record).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRecordRepository(db)
	const key = "recordings/synthetic/generation/final.mp4"
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Model(&record).Update("storage_object_key", key).Error; err != nil {
		t.Fatal(err)
	}
	waiting, cancel := context.WithTimeout(t.Context(), 75*time.Millisecond)
	_, err := repo.CompositeArtifactsCommitted(waiting, record.UUID, key)
	cancel()
	if err == nil {
		t.Fatal("checked visibility before publication transaction finished")
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{key, "other-attempt.mp4"} {
		got, err := repo.CompositeArtifactsCommitted(t.Context(), record.UUID, expected)
		if err != nil || got != (expected == key) {
			t.Fatalf("generation committed=%v, error=%v", got, err)
		}
	}
}
