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
	"strings"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/records"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type recordSegmentQueryLog struct {
	logger.Interface
	calls int
}

// Trace подсчитывает SQL-запросы к сегментам записей.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Время начала запроса.
//   - sql: Функция получения SQL и числа строк.
//   - arg4: Ошибка выполнения.
func (l *recordSegmentQueryLog) Trace(_ context.Context, _ time.Time, sql func() (string, int64), _ error) {
	query, _ := sql()
	if strings.Contains(query, `"record_segment"`) {
		l.calls++
	}
}

// TestCompositePublicationWritesSegmentsInBatches проверяет пакетную запись сегментов при
// публикации составной записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCompositePublicationWritesSegmentsInBatches(t *testing.T) {
	db := auditDatabase(t)
	record := seedCompositePublication(t, db)
	ctx := t.Context()
	duration := 1000
	existing := records.RecordSegment{RecordID: record.ID, SeqNo: 0, Status: "writing", DurationMS: &duration}
	if err := db.Create(&existing).Error; err != nil {
		t.Fatal(err)
	}

	const distinctSegments = 257
	segments := make([]records.RecordSegment, distinctSegments, distinctSegments+1)
	for i := 1; i < len(segments); i++ {
		segments[i] = records.RecordSegment{SeqNo: i - 1, Status: "closed"}
	}
	segments[0] = records.RecordSegment{SeqNo: 0, Status: "closed"}
	name := "updated.mp4"
	segments[1].FileName = &name
	segments = append(segments, records.RecordSegment{SeqNo: distinctSegments - 1, Status: "closed"})
	queries := &recordSegmentQueryLog{Interface: logger.Discard}
	repo := NewRecordRepository(db.Session(&gorm.Session{Logger: queries}))
	final := records.RecordFile{FileType: records.FileTypeFinalMP4, Bucket: "fixture", ObjectKey: "final.mp4", MimeType: "video/mp4"}
	if err := repo.SaveCompositeArtifacts(ctx, record.UUID, *record.RecorderToken, final, nil, segments); err != nil {
		t.Fatal(err)
	}
	if queries.calls > 3 {
		t.Errorf("segment publication issued %d SQL queries for %d segments", queries.calls, distinctSegments)
	}
	var persisted []records.RecordSegment
	if err := db.Where("record_id = ?", record.ID).Order("seq_no").Find(&persisted).Error; err != nil {
		t.Fatal(err)
	}
	if len(persisted) != distinctSegments {
		t.Fatalf("published %d segments, want %d", len(persisted), distinctSegments)
	}
	if row := persisted[0]; row.ID != existing.ID || row.Status != "closed" || row.DurationMS != nil || row.FileName == nil || *row.FileName != name {
		t.Fatalf("upsert did not preserve the ID and replace the contents: %+v", row)
	}
}

// TestCompositePublicationRollsBackEarlierSegmentBatch проверяет откат предыдущей партии
// сегментов при ошибке публикации.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCompositePublicationRollsBackEarlierSegmentBatch(t *testing.T) {
	db := auditDatabase(t)
	record := seedCompositePublication(t, db)
	segments := make([]records.RecordSegment, 257)
	for seq := range segments {
		segments[seq] = records.RecordSegment{SeqNo: seq, Status: "closed"}
	}
	segments[len(segments)-1].Status = "invalid"
	final := records.RecordFile{FileType: records.FileTypeFinalMP4, Bucket: "fixture", ObjectKey: "final.mp4", MimeType: "video/mp4"}
	repo := NewRecordRepository(db)
	err := repo.SaveCompositeArtifacts(t.Context(), record.UUID, *record.RecorderToken, final, nil, segments)
	if err == nil || errors.Is(err, records.ErrRecordStateChanged) {
		t.Fatalf("expected the last segment insert to fail: %v", err)
	}
	for _, table := range []string{"record_file", "record_segment"} {
		var count int64
		if err := db.Table(table).Where("record_id = ?", record.ID).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("partial publication in %s: %d rows, %v", table, count, err)
		}
	}
	current, err := repo.FindByUUID(t.Context(), record.UUID)
	if err != nil || current.Status != records.StatusUploading || current.StorageObjectKey != nil {
		t.Fatalf("failed publication changed the recording: status=%q, error=%v", current.Status, err)
	}
}

// seedCompositePublication подготавливает арендованную запись на стадии
// загрузки для проверки публикации.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - db: Подключение к тестовой базе PostgreSQL.
func seedCompositePublication(t *testing.T, db *gorm.DB) records.Record {
	t.Helper()
	seedActiveLeases(t, db, 1)
	if err := db.Exec("UPDATE record SET status = 'uploading'").Error; err != nil {
		t.Fatal(err)
	}
	var record records.Record
	if err := db.First(&record).Error; err != nil {
		t.Fatal(err)
	}
	return record
}
