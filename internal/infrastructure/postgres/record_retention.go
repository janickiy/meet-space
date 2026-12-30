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
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/records"
	"github.com/janickiy/meet-space/internal/domain/settings"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Срок хранения начинается с момента завершения, включая время обработки и загрузки.  Для исторических
// записей терминалов без ended_at используется последняя зафиксированная временная метка
// терминала.
const expiredRecordingBefore = `status IN ('ready','partial_ready','failed','cancelled')
	AND COALESCE(ended_at,stopped_at,updated_at,created_at) <= `
const expiredRecording = expiredRecordingBefore + `clock_timestamp() - (? * INTERVAL '1 day')`

// retentionDays получает действующий срок хранения записей в днях.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - reader: источник политики хранения записей.
func retentionDays(ctx context.Context, reader settings.Reader) (int, error) {
	if reader == nil {
		return settings.DefaultRecordingRetentionDays, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	value, err := reader.Snapshot(ctx)
	if err != nil || value.RecordingRetentionDays < 1 || value.RecordingRetentionDays > 3650 {
		return 0, apperrors.ErrUnavailable
	}
	return value.RecordingRetentionDays, nil
}

// retentionScope добавляет ограничение по сроку хранения или передаёт ошибку настроек через запрос
// GORM.
//
// @Parameters:
//   - db: исходный запрос GORM.
//   - reader: источник политики хранения записей.
func retentionScope(db *gorm.DB, reader settings.Reader) *gorm.DB {
	days, err := retentionDays(db.Statement.Context, reader)
	if err != nil {
		db.AddError(err)
		return db
	}
	return availableRecordingDays(db, days)
}

// ExpireNextRecording блокирует строку посредством идемпотентного удаления объекта.  Маркер
// удаления и ссылки на артефакты фиксируются только после успешного сохранения.  В случае сбоя
// процесса или частичного сбоя при сохранении запись можно будет восстановить.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - attempted: Идентификаторы, которые уже были использованы при повторном извлечении.
//   - remove: Обратный вызов, удаляющий объекты хранения, принадлежащие авторизованной записи.
//
// @returns:
//   - result1: Возвращает количество, размер или числовое значение.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *RecordRepository) ExpireNextRecording(ctx context.Context, attempted []int64, remove func(context.Context, records.Record) error) (int64, error) {
	days, err := retentionDays(ctx, r.settings)
	if err != nil {
		return 0, err
	}
	var id int64
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var record records.Record
		query := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("deleted_at IS NULL AND ("+expiredRecording+")", days).
			Where("recorder_lease_until IS NULL OR recorder_lease_until <= clock_timestamp()")
		if len(attempted) > 0 {
			query = query.Where("id NOT IN ?", attempted)
		}
		err := query.Order("COALESCE(ended_at,stopped_at,updated_at,created_at), id").Take(&record).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		id = record.ID
		return removeRecordingArtifacts(ctx, tx, record, remove)
	})
	return id, err
}

// removeRecordingArtifacts удаляет метаданные артефакта базы данных для удаляемой записи.
//
// Вызывающая сторона удерживает блокировку строки записи. Удаление из хранилища является
// идемпотентной операцией, поэтому в случае частичного сбоя или неудачной фиксации можно
// безопасно повторить попытку удаления по любому из путей.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - tx: Текущая транзакция в базе данных.
//   - record: Запись и сохраненные метаданные ее жизненного цикла.
//   - remove: Обратный вызов, удаляющий объекты хранения, принадлежащие авторизованной записи.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func removeRecordingArtifacts(ctx context.Context, tx *gorm.DB, record records.Record, remove func(context.Context, records.Record) error) error {
	if err := remove(ctx, record); err != nil {
		return err
	}
	if err := tx.Where("record_id = ?", record.ID).Delete(&records.RecordFile{}).Error; err != nil {
		return err
	}
	if err := tx.Where("record_id = ?", record.ID).Delete(&records.RecordSegment{}).Error; err != nil {
		return err
	}
	return tx.Model(&records.Record{}).Where("id = ?", record.ID).Updates(map[string]any{
		"deleted_at": gorm.Expr("clock_timestamp()"), "storage_object_key": nil,
		"preview_object_key": nil, "size_bytes": nil,
	}).Error
}

// availableRecordingDays ограничивает выборку записями за указанный срок хранения.
//
// @Parameters:
//   - db: исходный запрос GORM.
//   - days: срок хранения записей в днях.
func availableRecordingDays(db *gorm.DB, days int) *gorm.DB {
	return db.Where("deleted_at IS NULL AND NOT ("+expiredRecording+")", days)
}
