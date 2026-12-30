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
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/records"
	"github.com/janickiy/meet-space/internal/domain/settings"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ConferenceRecordingRepository сохраняет авторизованный жизненный цикл записи конференции и
// состояние исходящих команд через GORM.
type ConferenceRecordingRepository struct {
	db       *gorm.DB
	settings settings.Reader
}

// NewConferenceRecordingRepository создает репозиторий записей конференции с зависимостями и
// ограничениями, необходимыми для записи конференции.
//
// @Parameters:
//   - db: Database дескриптор, используемый для операции или транзакции.
//
// @returns:
//   - result1: Созданный или загруженный репозиторий записей конференции.
func NewConferenceRecordingRepository(db *gorm.DB) *ConferenceRecordingRepository {
	return &ConferenceRecordingRepository{db: db}
}

type RecordingOutbox = records.OutboxCommand

// Start запускает запись конференции и подготавливает ресурсы, необходимые для этой операции.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - segmentDuration: Запрошенная продолжительность сегмента записи.
//
// @returns:
//   - result1: Результирующая запись.
//   - result2: Указывает, выполняется ли задокументированное условие операции и произошло
//     ли успешное изменение ее условного состояния.
//   - result3: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRecordingRepository) Start(ctx context.Context, userID, conferenceID string, segmentDuration int) (records.Record, bool, error) {
	return r.StartMode(ctx, userID, conferenceID, segmentDuration, records.ModeComposite)
}

// StartMode запускает запись в выбранном режиме валидированной записи конференции.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - segmentDuration: Запрошенная продолжительность сегмента записи.
//   - mode: Проверенная операция или режим записи.
//
// @returns:
//   - result1: Результирующая запись.
//   - result2: Указывает, выполняется ли задокументированное условие операции и произошло
//     ли успешное изменение ее условного состояния.
//   - result3: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRecordingRepository) StartMode(ctx context.Context, userID, conferenceID string, segmentDuration int, mode string) (records.Record, bool, error) {
	if !records.ValidConferenceMode(mode) {
		return records.Record{}, false, apperrors.ErrInvalidInput
	}
	var record records.Record
	created := false
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			conference, err := findConference(tx, conferenceID, true)
			if err != nil {
				return err
			}
			if conference.MediaE2EE {
				return apperrors.New(apperrors.ErrForbidden, "encrypted conferences require client-side recording")
			}
			actor, err := findMembership(tx, conferenceID, userID)
			if err != nil {
				return membershipError(err)
			}
			if !actor.CanParticipate() {
				return apperrors.ErrForbidden
			}
			if err = requireRecordingAccount(tx, userID); err != nil {
				return err
			}
			if conference.Status != conferences.Active {
				return apperrors.New(apperrors.ErrConflict, "conference is not active")
			}
			if err = lockMediaPolicy(tx, conference); err != nil {
				return err
			}
			err = tx.Where("platform_conference_id = ? AND mode IN ('composite','audio_only','individual_tracks','screen_focus') AND status IN ?", conferenceID, activeRecordingStatuses()).Take(&record).Error
			if err == nil {
				return apperrors.New(apperrors.ErrConflict, "recording is already active")
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			record = records.Record{UUID: uuid.NewString(), ConferenceID: conferenceID, PlatformConferenceID: &conferenceID, RequestedBy: &userID, Mode: mode, SourceType: "conference", TransportType: "sfu", Status: records.StatusStarting, QualityMode: "auto", SegmentDurationSec: segmentDuration, NeedPreview: mode != records.ModeAudioOnly && mode != records.ModeIndividualTracks}
			if err = tx.Create(&record).Error; err != nil {
				return err
			}
			if err = enqueueRecording(tx, record.UUID, "record.start", ""); err != nil {
				return err
			}
			created = true
			return nil
		})
	return record, created, err
}

// Stop останавливает активную операцию записи конференции и освобождает принадлежащие ей
// ресурсы.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - recordID: Внешняя запись UUID.
//
// @returns:
//   - result1: Результирующая запись.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRecordingRepository) Stop(ctx context.Context, userID, conferenceID, recordID string) (records.Record, error) {
	var record records.Record
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			conference, err := findConference(tx, conferenceID, true)
			if err != nil {
				return err
			}
			actor, err := findMembership(tx, conferenceID, userID)
			if err != nil {
				return membershipError(err)
			}
			if !actor.CanReadHistory() {
				return apperrors.ErrForbidden
			}
			if err = requireRecordingAccount(tx, userID); err != nil {
				return err
			}
			if err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uuid = ? AND platform_conference_id = ? AND mode IN ('composite','audio_only','individual_tracks','screen_focus')", recordID, conferenceID).Take(&record).Error; err != nil {
				return mapNotFound(err)
			}
			owner := conference.OwnerID == userID && actor.Role == conferences.Owner
			if !owner && (record.RequestedBy == nil || *record.RequestedBy != userID) {
				return apperrors.ErrForbidden
			}
			reason := "participant_requested"
			if owner {
				reason = "owner_requested"
			}
			if records.IsTerminalStatus(record.Status) || record.Status == records.StatusFinalizing || record.Status == records.StatusUploading {
				return nil
			}
			if record.Status != records.StatusStopping {
				if err = tx.Model(&record).Updates(map[string]any{"status": records.StatusStopping, "stopped_at": time.Now().UTC(), "ended_reason": reason}).Error; err != nil {
					return err
				}
			}
			return enqueueRecording(tx, record.UUID, "record.stop", reason)
		})
	return record, err
}

// requireRecordingAccount отклоняет идентификационные данные гостей перед операциями записи
// только с использованием учетной записи.
//
// @Parameters:
//   - tx: Текущая транзакция в базе данных.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func requireRecordingAccount(tx *gorm.DB, userID string) error {
	var user users.User
	err := tx.Select("id", "guest_conference_id").Where("id = ?", userID).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.ErrForbidden
	}
	if err != nil {
		return err
	}
	if user.GuestConferenceID != nil {
		return apperrors.ErrForbidden
	}
	return nil
}

// Accessible загружает запись только в рамках полномочий действующего аккаунта в рамках
// конференции.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - recordID: Внешняя запись UUID.
//
// @returns:
//   - result1: Результирующая запись.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRecordingRepository) Accessible(ctx context.Context, userID, conferenceID, recordID string) (records.Record, error) {
	if err := authorizeRecordingRead(r.db.WithContext(ctx), userID, conferenceID); err != nil {
		return records.Record{}, err
	}
	var record records.Record
	err := r.db.WithContext(ctx).Scopes(r.availableRecordings).Where("uuid = ? AND platform_conference_id = ? AND mode IN ('composite','audio_only','individual_tracks','screen_focus')", recordID, conferenceID).Take(&record).Error
	return record, mapNotFound(err)
}

// List возвращает ограниченную страницу записей конференции с использованием заданных
// параметров разбивки на страницы и фильтров.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - limit: Максимальное количество результатов или операций в этом пакете.
//   - offset: Количество результатов, пропущенных до перехода на запрошенную страницу.
//
// @returns:
//   - result1: Собранные значения записей.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRecordingRepository) List(ctx context.Context, userID, conferenceID string, limit, offset int) ([]records.Record, error) {
	if err := authorizeRecordingRead(r.db.WithContext(ctx), userID, conferenceID); err != nil {
		return nil, err
	}
	items := []records.Record{}
	err := r.db.WithContext(ctx).Scopes(r.availableRecordings).Where("platform_conference_id = ? AND mode IN ('composite','audio_only','individual_tracks','screen_focus')", conferenceID).Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&items).Error
	return items, err
}

// ListPlayable получает количество и страницу записей из одного снимка данных.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - conferenceID: идентификатор конференции.
//   - page: фильтры, порядок и границы страницы записей.
func (r *ConferenceRecordingRepository) ListPlayable(ctx context.Context, userID, conferenceID string, page records.PlayablePageQuery) ([]records.Record, int64, error) {
	items := []records.Record{}
	// Настройки читаются через тот же пул. Внутри транзакции свободного подключения может не быть.
	days, err := retentionDays(ctx, r.settings)
	if err != nil {
		return items, 0, err
	}
	var total int64
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := authorizeRecordingRead(tx, userID, conferenceID); err != nil {
			return err
		}
		query := tx.Model(&records.Record{}).
			Where("platform_conference_id = ? AND mode IN ('composite','audio_only','individual_tracks','screen_focus')", conferenceID).
			Where("deleted_at IS NULL AND NOT ("+expiredRecordingBefore+"transaction_timestamp() - (? * INTERVAL '1 day'))", days).
			Where("status = ?", records.StatusReady).
			Where(`EXISTS (SELECT 1 FROM record_file f WHERE f.record_id = record.id
				AND f.file_type IN ? AND f.object_key ~ '[^[:space:]]')`, []string{records.FileTypeFinalMP4, records.FileTypeFinalAudio})
		if page.From != nil {
			query = query.Where("COALESCE(started_at, created_at) >= ?", *page.From)
		}
		if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
			return err
		}
		order := "created_at DESC, id DESC"
		if page.OldestFirst {
			order = "created_at ASC, id ASC"
		}
		return query.Order(order).Limit(page.Limit).Offset(page.Offset).Find(&items).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return items, total, err
}

// authorizeRecordingRead проверяет, может ли действующий аккаунт прочитать запрошенную запись.
//
// @Parameters:
//   - db: База данных или транзакция для проверки доступа.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func authorizeRecordingRead(db *gorm.DB, userID, conferenceID string) error {
	if _, err := findConference(db, conferenceID, false); err != nil {
		return err
	}
	participant, err := findMembership(db, conferenceID, userID)
	if err != nil {
		return membershipError(err)
	}
	if !participant.CanReadHistory() {
		return apperrors.ErrForbidden
	}
	return nil
}

// activeRecordingStatuses возвращает сохраненные состояния, которые по-прежнему относятся к
// активной записи.
//
// @returns:
//   - result1: Собранные строковые значения.
func activeRecordingStatuses() []string {
	return []string{records.StatusStarting, records.StatusRecording, records.StatusDegraded, records.StatusStopping, records.StatusFinalizing, records.StatusUploading}
}

// enqueueRecording добавляет команду жизненного цикла записи в очередь той же транзакцией.
//
// @Parameters:
//   - tx: Текущая транзакция в базе данных.
//   - recordID: Внешняя запись UUID.
//   - command: Подтвержденная команда внутренней записи или передачи медиаданных.
//   - reason: Ограниченный жизненный цикл или причина сбоя.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func enqueueRecording(tx *gorm.DB, recordID, command, reason string) error {
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&RecordingOutbox{RecordID: recordID, CommandType: command, Reason: reason}).Error
}

// stopConferenceRecordings помечает активные записи конференции как подлежащие остановке и
// помещает их команды в очередь.
//
// @Parameters:
//   - tx: Текущая транзакция в базе данных.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func stopConferenceRecordings(tx *gorm.DB, conferenceID string) error {
	var rows []records.Record
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("platform_conference_id = ? AND mode IN ('composite','audio_only','individual_tracks','screen_focus') AND status IN ?", conferenceID, []string{records.StatusStarting, records.StatusRecording, records.StatusDegraded, records.StatusStopping}).Find(&rows).Error; err != nil {
		return err
	}
	for _, record := range rows {
		if record.Status != records.StatusStopping {
			if err := tx.Model(&record).Updates(map[string]any{"status": records.StatusStopping, "stopped_at": time.Now().UTC(), "ended_reason": "conference_finished"}).Error; err != nil {
				return err
			}
		}
		if err := enqueueRecording(tx, record.UUID, "record.stop", "conference_finished"); err != nil {
			return err
		}
	}
	return nil
}

// WithSettings подключает источник действующих правил хранения записей до начала обработки
// запросов.
//
// @Parameters:
//   - reader: источник политики хранения записей.
func (r *ConferenceRecordingRepository) WithSettings(reader settings.Reader) *ConferenceRecordingRepository {
	r.settings = reader
	return r
}

// availableRecordings ограничивает запрос записями, доступными с учётом срока хранения.
//
// @Parameters:
//   - db: исходный запрос GORM.
func (r *ConferenceRecordingRepository) availableRecordings(db *gorm.DB) *gorm.DB {
	return retentionScope(db, r.settings)
}
