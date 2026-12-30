// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/media"
	"github.com/janickiy/meet-space/internal/domain/settings"
	"gorm.io/gorm"
)

type MediaRecordingRepository struct {
	db       *gorm.DB
	storage  media.EncryptedStorage
	settings settings.Reader
}

// NewMediaRecordingRepository создаёт репозиторий записей с зашифрованными частями в объектном
// хранилище.
//
// @Parameters:
//   - db: подключение к PostgreSQL через GORM.
//   - storage: хранилище зашифрованных частей записи.
func NewMediaRecordingRepository(db *gorm.DB, storage media.EncryptedStorage) *MediaRecordingRepository {
	return &MediaRecordingRepository{db: db, storage: storage}
}

// WithSettings подключает источник действующих правил хранения записей до начала обработки
// запросов.
//
// @Parameters:
//   - reader: источник политики хранения записей.
func (r *MediaRecordingRepository) WithSettings(reader settings.Reader) *MediaRecordingRepository {
	r.settings = reader
	return r
}

const staleRecordingSQL = `status='recording' AND updated_at<=statement_timestamp()-interval '120 seconds'`
const availableMediaRecordingSQL = ` AND r.updated_at>statement_timestamp()-(? * interval '1 day')`
const recordingAccessSQL = ` FROM media_e2ee_recordings r
    JOIN conferences c ON c.id=r.conference_id
    JOIN conference_participants p ON p.conference_id=r.conference_id
    JOIN users u ON u.id=p.user_id
    WHERE p.user_id=? AND p.status IN ('joined','left') AND p.admission_state='admitted'
        AND c.kind='meeting' AND c.media_e2ee AND ` + mediaAccountSQL + `
        AND NOT EXISTS (SELECT 1 FROM conference_chat_preferences pref
            WHERE pref.conference_id=r.conference_id AND pref.user_id=p.user_id AND pref.left_at IS NOT NULL)`

// List возвращает доступные пользователю зашифрованные записи конференции.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - room: идентификатор конференции или комнаты звонка.
func (r *MediaRecordingRepository) List(ctx context.Context, user, room string) ([]media.EncryptedRecording, error) {
	out := []media.EncryptedRecording{}
	if room != "" && !media.ValidID(room) {
		return out, apperrors.ErrInvalidInput
	}
	days, err := retentionDays(ctx, r.settings)
	if err != nil {
		return out, err
	}
	query := `SELECT r.id,r.conference_id,c.title,r.user_id,r.device_id,r.root_key,r.public_key,r.certificate,
        r.data,r.signature,r.size,r.parts,r.created_at,CASE WHEN r.status='recording' AND
        r.updated_at<=statement_timestamp()-interval '120 seconds' THEN 'interrupted' ELSE r.status END AS status` +
		recordingAccessSQL + " AND r.status<>'deleting'" + availableMediaRecordingSQL
	args := []any{user, days}
	if room != "" {
		query += ` AND r.conference_id=? AND (r.data<>? OR
			(r.status='recording' AND c.status='active' AND r.updated_at>statement_timestamp()-interval '120 seconds'))`
		args = append(args, room, []byte(media.LocalRecordingMarker))
	} else {
		query += " AND r.data<>?"
		args = append(args, []byte(media.LocalRecordingMarker))
	}
	err = r.db.WithContext(ctx).Raw(query+" ORDER BY r.created_at DESC,r.id LIMIT 100", args...).Scan(&out).Error
	return out, err
}

type recordingRow struct {
	media.EncryptedRecording
	ObjectID string
	Stale    bool
}

// lockedRecording блокирует запись на время проверки доступа и изменения её частей.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - room: идентификатор конференции или комнаты звонка.
//   - id: идентификатор записи конференции.
func lockedRecording(tx *gorm.DB, user, room, id string) (recordingRow, error) {
	var row recordingRow
	if !media.ValidID(id) || !media.ValidID(room) {
		return row, apperrors.ErrInvalidInput
	}
	// A browser may flush its last chunk after the conference has ended.
	// New uploads cannot keep the recording open indefinitely after leaving.
	result := tx.Raw(`SELECT r.*,c.title,(
			r.updated_at<=statement_timestamp()-interval '120 seconds'
			OR c.finished_at<=statement_timestamp()-interval '120 seconds'
			OR (p.status='left' AND p.left_at<=statement_timestamp()-interval '120 seconds')
		) IS TRUE AS stale`+
		recordingAccessSQL+` AND r.conference_id=? AND r.id=? AND r.user_id=? FOR UPDATE OF r`, user, room, id, user).Scan(&row)
	if result.Error != nil {
		return row, result.Error
	}
	if result.RowsAffected != 1 {
		return row, apperrors.ErrNotFound
	}
	return row, nil
}

// Start открывает зашифрованную запись конференции для загрузки частей.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - room: идентификатор конференции или комнаты звонка.
//   - h: подписанный заголовок записи.
func (r *MediaRecordingRepository) Start(ctx context.Context, user, room string, h media.RecordingHeader) (media.EncryptedRecording, error) {
	var result media.EncryptedRecording
	if !media.ValidID(room) || !media.ValidID(h.ID) {
		return result, apperrors.ErrInvalidInput
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := findMediaRoom(tx, room, true)
		if err != nil {
			return err
		}
		if c.Kind != "meeting" || !c.MediaE2EE || c.OwnerID != user || c.Status != conferences.Active {
			return apperrors.ErrForbidden
		}
		d, err := mediaDevice(tx, user, h.DeviceID)
		if err != nil {
			return err
		}
		if !d.VerifyRecording(room, h, false) {
			return apperrors.ErrForbidden
		}
		var active bool
		if err = tx.Raw("SELECT EXISTS(SELECT 1"+activeMediaPeersSQL+" AND e.user_id=? AND e.device_id=?)", room, user, d.DeviceID).Row().Scan(&active); err != nil {
			return err
		}
		if !active {
			return apperrors.ErrForbidden
		}
		if err = tx.Exec("UPDATE media_e2ee_recordings SET status='interrupted' WHERE conference_id=? AND "+staleRecordingSQL, room).Error; err != nil {
			return err
		}
		insert := tx.Exec(`INSERT INTO media_e2ee_recordings
            (id,conference_id,user_id,device_id,root_key,public_key,certificate,data,signature)
            VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
			h.ID, room, user, d.DeviceID, d.RootKey, d.PublicKey, d.Certificate, h.Data, h.Signature)
		if insert.Error != nil {
			return insert.Error
		}
		row, err := lockedRecording(tx, user, room, h.ID)
		if err == apperrors.ErrNotFound {
			return apperrors.ErrConflict
		}
		if err != nil {
			return err
		}
		if row.Status != "recording" || row.Stale || !bytes.Equal(row.Signature, h.Signature) || !bytes.Equal(row.Data, h.Data) {
			return apperrors.ErrConflict
		}
		result = row.EncryptedRecording
		if insert.RowsAffected == 0 && string(row.Data) == media.LocalRecordingMarker {
			// A browser-only recorder has no parts to refresh its lease.
			// Every heartbeat repeats the signed start and all admission checks.
			return tx.Exec("UPDATE media_e2ee_recordings SET updated_at=clock_timestamp() WHERE id=?", h.ID).Error
		}
		return nil
	})
	return result, err
}

// Finish завершает зашифрованную запись по подписанному описанию её частей.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - room: идентификатор конференции или комнаты звонка.
//   - h: подписанный заголовок записи.
func (r *MediaRecordingRepository) Finish(ctx context.Context, user, room string, h media.RecordingHeader) (media.EncryptedRecording, error) {
	var result media.EncryptedRecording
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedRecording(tx, user, room, h.ID)
		if err != nil {
			return err
		}
		if string(row.Data) == media.LocalRecordingMarker || string(h.Data) == media.LocalRecordingMarker {
			return apperrors.ErrForbidden
		}
		device, err := mediaDevice(tx, user, row.DeviceID)
		if err != nil {
			return err
		}
		if !device.VerifyRecording(room, h, true) {
			return apperrors.ErrForbidden
		}
		if row.Parts != h.Parts {
			return apperrors.ErrConflict
		}
		if row.Status == "ready" && bytes.Equal(h.Signature, row.Signature) {
			result = row.EncryptedRecording
			return nil
		}
		if row.Status != "recording" || row.Stale {
			return apperrors.ErrConflict
		}
		if err = tx.Exec(`UPDATE media_e2ee_recordings SET status='ready',data=?,signature=?,
            updated_at=clock_timestamp() WHERE id=?`, h.Data, h.Signature, h.ID).Error; err != nil {
			return err
		}
		result = row.EncryptedRecording
		result.Data, result.Signature, result.Status = h.Data, h.Signature, "ready"
		return nil
	})
	return result, err
}

// partPrefix строит префикс объектов одной зашифрованной записи.
//
// @Parameters:
//   - objectID: идентификатор набора объектов зашифрованной записи.
func partPrefix(objectID string) string { return "e2ee-recordings/" + objectID + "/" }

// partKey формирует ключ объекта для части зашифрованной записи.
//
// @Parameters:
//   - objectID: идентификатор набора объектов зашифрованной записи.
//   - part: порядковый номер части записи, начиная с нуля.
func partKey(objectID string, part int) string {
	return fmt.Sprintf("%s%05d.bin", partPrefix(objectID), part)
}

// PutPart сохраняет зашифрованную часть записи по порядковому номеру.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - room: идентификатор конференции или комнаты звонка.
//   - id: идентификатор записи конференции.
//   - part: порядковый номер части записи, начиная с нуля.
//   - data: зашифрованные байты части записи.
func (r *MediaRecordingRepository) PutPart(ctx context.Context, user, room, id string, part int, data []byte) error {
	if part < 0 || part >= media.MaxRecordingParts || len(data) < 16 || len(data) > media.MaxRecordingPartSize {
		return apperrors.ErrInvalidInput
	}
	digest := sha256.Sum256(data)
	// Serialize writes on the recording row, never the room. A lost response
	// can be retried, but the same index can never replace accepted ciphertext.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedRecording(tx, user, room, id)
		if err != nil {
			return err
		}
		if string(row.Data) == media.LocalRecordingMarker {
			return apperrors.ErrForbidden
		}
		if row.Status != "recording" || row.Stale || part > row.Parts {
			return apperrors.ErrConflict
		}
		if _, err = mediaDevice(tx, user, row.DeviceID); err != nil {
			return err
		}
		if part < row.Parts {
			var match bool
			if err = tx.Raw("SELECT digest=? FROM media_e2ee_parts WHERE recording_id=? AND part=?", digest[:], id, part).Row().Scan(&match); err != nil {
				return err
			}
			if !match {
				return apperrors.ErrConflict
			}
			return nil
		}
		if row.Size+int64(len(data)) > media.MaxRecordingSize {
			return apperrors.ErrConflict
		}
		if err = r.storage.PutEncryptedPart(ctx, partKey(row.ObjectID, part), data); err != nil {
			return apperrors.ErrUnavailable
		}
		if err = tx.Exec("INSERT INTO media_e2ee_parts(recording_id,part,digest) VALUES(?,?,?)", id, part, digest[:]).Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE media_e2ee_recordings SET size=size+?,parts=parts+1,updated_at=clock_timestamp() WHERE id=?", len(data), id).Error
	})
}

// GetPart читает доступную пользователю часть зашифрованной записи.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - room: идентификатор конференции или комнаты звонка.
//   - id: идентификатор записи конференции.
//   - part: порядковый номер части записи, начиная с нуля.
func (r *MediaRecordingRepository) GetPart(ctx context.Context, user, room, id string, part int) ([]byte, error) {
	if !media.ValidID(id) || !media.ValidID(room) || part < 0 || part >= media.MaxRecordingParts {
		return nil, apperrors.ErrInvalidInput
	}
	days, err := retentionDays(ctx, r.settings)
	if err != nil {
		return nil, err
	}
	var row struct {
		ObjectID string
		Digest   []byte
	}
	result := r.db.WithContext(ctx).Raw(`SELECT r.object_id,
        (SELECT digest FROM media_e2ee_parts WHERE recording_id=r.id AND part=?) AS digest`+
		recordingAccessSQL+` AND r.conference_id=? AND r.id=? AND r.status='ready' AND r.parts>? AND r.data<>?`+
		availableMediaRecordingSQL, part, user, room, id, part, []byte(media.LocalRecordingMarker), days).Scan(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, apperrors.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	data, err := r.storage.ReadEncryptedPart(ctx, partKey(row.ObjectID, part))
	if err != nil {
		return nil, apperrors.ErrUnavailable
	}
	digest := sha256.Sum256(data)
	if !bytes.Equal(row.Digest, digest[:]) {
		return nil, apperrors.ErrUnavailable
	}
	return data, nil
}

// Delete удаляет зашифрованную запись после проверки прав.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - room: идентификатор конференции или комнаты звонка.
//   - id: идентификатор записи конференции.
func (r *MediaRecordingRepository) Delete(ctx context.Context, user, room, id string) error {
	var objectID string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedRecording(tx, user, room, id)
		if err != nil {
			return err
		}
		if string(row.Data) == media.LocalRecordingMarker {
			return tx.Exec("DELETE FROM media_e2ee_recordings WHERE id=?", id).Error
		}
		objectID = row.ObjectID
		return tx.Exec("UPDATE media_e2ee_recordings SET status='deleting',updated_at=clock_timestamp() WHERE id=?", id).Error
	})
	if err != nil || objectID == "" {
		return err
	}
	return r.remove(ctx, id, objectID)
}

// remove удаляет файлы записи вне транзакции и завершает удаление метаданных.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - id: идентификатор записи конференции.
//   - objectID: идентификатор набора объектов зашифрованной записи.
func (r *MediaRecordingRepository) remove(ctx context.Context, id, objectID string) error {
	// S3 may need many requests. Release the database connection while it
	// removes the prefix, and permit retry without exposing half-deleted parts.
	if err := r.storage.RemovePrefix(ctx, partPrefix(objectID)); err != nil {
		return apperrors.ErrUnavailable
	}
	return r.db.WithContext(ctx).Exec("DELETE FROM media_e2ee_recordings WHERE id=? AND object_id=? AND status='deleting'", id, objectID).Error
}

// Expire удаляет просроченные зашифрованные записи по общей политике хранения. Повторная обработка
// состояния deleting после сбоя не восстанавливает доступ к частично удалённым файлам.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (r *MediaRecordingRepository) Expire(ctx context.Context) error {
	// Local-only indicators have no corresponding storage objects.
	if err := r.db.WithContext(ctx).Exec(`DELETE FROM media_e2ee_recordings
		WHERE data=? AND (status<>'recording' OR updated_at<=statement_timestamp()-interval '120 seconds')`,
		[]byte(media.LocalRecordingMarker)).Error; err != nil {
		return err
	}
	days, err := retentionDays(ctx, r.settings)
	if err != nil {
		return err
	}
	for range 20 {
		var item struct {
			ID       string
			ObjectID string
		}
		res := r.db.WithContext(ctx).Raw(`WITH next AS (
            SELECT id FROM media_e2ee_recordings
            WHERE (status='deleting' AND updated_at<=statement_timestamp()-interval '2 minutes')
                OR updated_at<=statement_timestamp()-(? * interval '1 day')
            ORDER BY updated_at,id LIMIT 1 FOR UPDATE SKIP LOCKED
        ) UPDATE media_e2ee_recordings r SET status='deleting',updated_at=clock_timestamp()
            FROM next WHERE r.id=next.id RETURNING r.id,r.object_id`, days).Scan(&item)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		if err = r.remove(ctx, item.ID, item.ObjectID); err != nil {
			return err
		}
	}
	return nil
}
