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
	"strings"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"gorm.io/gorm"
)

// DecideAdmission запись о подтверждении или отклонении заявки на участие в конференц-зале.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - participantID: Идентификатор участника конференции.
//   - request: Валидированный запрос приложения или входящие параметры операции.
//
// @returns:
//   - result1: Полученный участник.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) DecideAdmission(ctx context.Context, conferenceID, userID, participantID string, request conferences.AdmissionRequest) (conferences.Participant, error) {
	var target conferences.Participant
	if err := request.Validate(); err != nil {
		return target, err
	}
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			c, err := findConference(tx, conferenceID, true)
			if err != nil {
				return err
			}
			if c.Status != conferences.Active {
				return apperrors.New(apperrors.ErrConflict, "conference is not active")
			}
			actor, err := findMembership(tx, conferenceID, userID)
			if err != nil {
				return membershipError(err)
			}
			if !actor.CanAdmit() {
				return apperrors.ErrForbidden
			}
			if err = tx.Where("id = ? AND conference_id = ?", participantID, conferenceID).Take(&target).Error; err != nil {
				return mapNotFound(err)
			}
			if target.Role == conferences.Owner || target.ID == actor.ID {
				return apperrors.ErrForbidden
			}
			wanted := conferences.AdmissionAdmitted
			if request.Decision == "reject" {
				wanted = conferences.AdmissionRejected
			}
			if target.AdmissionState == wanted {
				return nil
			}
			if target.AdmissionState != conferences.AdmissionWaiting || target.Status != conferences.Waiting {
				return apperrors.New(apperrors.ErrConflict, "participant is not waiting for admission")
			}
			now := time.Now().UTC()
			updates := map[string]any{"admission_state": wanted, "admission_decided_at": now, "admission_version": gorm.Expr("admission_version + 1"), "media_policy_version": gorm.Expr("media_policy_version + 1")}
			if wanted == conferences.AdmissionAdmitted {
				updates["status"], updates["joined_at"], updates["left_at"] = conferences.Joined, now, nil
			} else {
				updates["status"] = conferences.Rejected
				if target.JoinedAt != nil {
					updates["left_at"] = now
				}
			}
			if err = tx.Model(&target).Updates(updates).Error; err != nil {
				return err
			}
			return conferenceParticipantView(tx).Where("p.id = ?", target.ID).Take(&target).Error
		})
	return target, err
}

// UpdateSchedule сохраняет утвержденное расписание конференции и его обновленную версию для
// синхронизации.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - request: Валидированный запрос приложения или входящие параметры операции.
//
// @returns:
//   - result1: Результирующая конференция.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) UpdateSchedule(ctx context.Context, conferenceID, userID string, request conferences.ScheduleRequest) (conferences.Conference, error) {
	var c conferences.Conference
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			var err error
			c, err = findConference(tx, conferenceID, true)
			if err != nil {
				return err
			}
			if c.OwnerID != userID {
				return apperrors.ErrForbidden
			}
			if c.Status != conferences.Scheduled {
				return apperrors.New(apperrors.ErrConflict, "only a scheduled conference can be rescheduled")
			}
			if err = conferences.ValidateSchedule(&request.ScheduledAt, request.PlannedDurationMin, time.Now()); err != nil {
				return err
			}
			if err = tx.Model(&c).Updates(map[string]any{"scheduled_at": request.ScheduledAt.UTC(), "planned_duration_min": request.PlannedDurationMin}).Error; err != nil {
				return err
			}
			c, err = findConference(tx, conferenceID, false)
			return err
		})
	return c, err
}

// ParticipantsVisible возвращает только информацию об участниках, доступную для действующего
// аккаунта.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - limit: Максимальное количество результатов или операций в этом пакете.
//   - offset: Количество результатов, пропущенных до перехода на запрошенную страницу.
//
// @returns:
//   - result1: Собранные данные об участниках.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) ParticipantsVisible(ctx context.Context, id, userID string, limit, offset int) ([]conferences.Participant, error) {
	rows := []conferences.Participant{}
	actor, err := findMembership(r.db.WithContext(ctx), id, userID)
	if err != nil {
		return rows, membershipError(err)
	}
	if !actor.CanReadHistory() {
		return rows, apperrors.ErrForbidden
	}
	q := conferenceParticipantView(r.db.WithContext(ctx)).Where("p.conference_id = ?", id)
	if actor.Role != conferences.Owner && actor.Role != conferences.CoHost {
		q = q.Where("p.admission_state = 'admitted'")
	}
	err = q.Order("p.created_at ASC, p.id ASC").Limit(limit).Offset(offset).Find(&rows).Error
	return rows, err
}

const timelineDate = "COALESCE(conferences.finished_at, conferences.scheduled_at, conferences.created_at)"

// Timeline возвращает разбитую на страницы хронологию предстоящих, текущих и прошедших
// конференций для аккаунта.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - query: Текст для поиска или валидированные фильтры запросов.
//
// @returns:
//   - result1: Собранные данные о конференции.
//   - result2: Общее число подходящих конференций при пагинации по смещению.
//   - result3: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Timeline(ctx context.Context, userID string, query conferences.TimelineQuery) ([]conferences.Conference, int64, error) {
	if err := query.Validate(); err != nil {
		return nil, 0, err
	}
	rows := []conferences.Conference{}
	var total int64
	direction, comparison := "DESC", "<"
	if query.Sort == "oldest" {
		direction, comparison = "ASC", ">"
	}
	order := timelineDate + " " + direction + ", conferences.id " + direction
	db := r.db.WithContext(ctx)
	if query.Offset != nil {
		err := db.Transaction(func(tx *gorm.DB) error {
			filtered := filteredConferenceTimeline(tx, userID, query)
			if err := filtered.Session(&gorm.Session{}).Count(&total).Error; err != nil {
				return err
			}
			if int64(*query.Offset) >= total {
				return nil
			}
			return filtered.Select("conferences.*").Order(order).Offset(*query.Offset).Limit(query.Limit).Find(&rows).Error
		}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		return rows, total, err
	}
	filtered := filteredConferenceTimeline(db, userID, query)
	cursor, err := conferences.DecodeTimelineCursor(query.Cursor)
	if err != nil {
		return nil, 0, err
	}
	if cursor != nil {
		filtered = filtered.Where("("+timelineDate+", conferences.id) "+comparison+" (?, ?)", cursor.At, cursor.ID)
	}
	err = filtered.Select("conferences.*").Order(order).Limit(query.Limit + 1).Find(&rows).Error
	return rows, 0, err
}

// filteredConferenceTimeline строит запрос ленты доступных пользователю встреч с заданными
// фильтрами.
//
// @Parameters:
//   - db: исходный запрос GORM.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - query: условия отбора и сортировки встреч.
func filteredConferenceTimeline(db *gorm.DB, userID string, query conferences.TimelineQuery) *gorm.DB {
	q := db.Model(&conferences.Conference{}).
		Where("conferences.kind = 'meeting'").
		Joins("JOIN conference_participants p ON p.conference_id = conferences.id AND p.user_id = ?", userID).
		Where("p.admission_state IN ('admitted','waiting')").
		Where("NOT EXISTS (SELECT 1 FROM conference_chat_preferences cp WHERE cp.conference_id=conferences.id AND cp.user_id=? AND cp.left_at IS NOT NULL)", userID)
	switch query.View {
	case "upcoming":
		q = q.Where("conferences.status IN ('created','scheduled')")
	case "active":
		q = q.Where("conferences.status = 'active'")
	case "past":
		q = q.Where("conferences.status IN ('finished','cancelled') AND p.admission_state = 'admitted' AND p.status IN ('joined','left')")
	}
	if query.Scope == "owned" {
		q = q.Where("conferences.owner_id = ?", userID)
	}
	if query.Scope == "participating" {
		q = q.Where("conferences.owner_id <> ?", userID)
	}
	if query.Status != "" {
		q = q.Where("conferences.status = ?", query.Status)
	}
	if query.From != nil {
		q = q.Where(timelineDate+" >= ?", *query.From)
	}
	if query.To != nil {
		q = q.Where(timelineDate+" <= ?", *query.To)
	}
	if search := strings.TrimSpace(query.Search); search != "" {
		q = q.Where("strpos(lower(conferences.title), lower(?)) > 0", search)
	}
	return q
}

// History формирует авторизованное представление о завершенной конференции с историей
// участников и краткими описаниями записей.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - conferenceID: Идентификатор конференции, ограничивающий область действия операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//
// @returns:
//   - result1: Результирующее представление об истории.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) History(ctx context.Context, conferenceID, userID string) (conferences.HistoryView, error) {
	var result conferences.HistoryView
	days, err := retentionDays(ctx, r.settings)
	if err != nil {
		return result, err
	}
	// Блокировка общего жизненного цикла конференции предотвращает изменение доступа при
	// удалении, завершении или допуске участников, пока формируется ограниченный моментальный
	// снимок истории.
	err = r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			c, err := findConference(tx, conferenceID, true)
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
			if c.Status != conferences.Finished && c.Status != conferences.Cancelled {
				return apperrors.New(apperrors.ErrConflict, "conference history is available after closure")
			}
			owner, err := findMembership(tx, conferenceID, c.OwnerID)
			if err != nil {
				return err
			}
			result.Conference, result.Owner = c.View(), conferences.HistoryOwner{ID: c.OwnerID, DisplayName: owner.DisplayName}
			result.ChatAvailable, result.ChatReadOnly = true, true
			if c.StartedAt != nil && c.FinishedAt != nil {
				seconds := max(int64(c.FinishedAt.Sub(*c.StartedAt).Seconds()), 0)
				result.DurationSec = &seconds
			}
			q := conferenceParticipantView(tx).Where("p.conference_id = ?", conferenceID)
			if actor.Role != conferences.Owner && actor.Role != conferences.CoHost {
				q = q.Where("p.admission_state = 'admitted'")
			}
			if err = q.Count(&result.ParticipantCount).Error; err != nil {
				return err
			}
			rows := []conferences.Participant{}
			if err = q.Order("p.created_at ASC, p.id ASC").Limit(100).Find(&rows).Error; err != nil {
				return err
			}
			result.Participants = make([]conferences.ParticipantView, 0, len(rows))
			for _, p := range rows {
				result.Participants = append(result.Participants, p.View())
			}
			result.ParticipantsTruncated = result.ParticipantCount > int64(len(rows))
			return tx.Table("record").Scopes(func(q *gorm.DB) *gorm.DB { return availableRecordingDays(q, days) }).Select(`COUNT(*) AS total,
			COUNT(*) FILTER (WHERE status IN ('ready','partial_ready')) AS ready,
			COUNT(*) FILTER (WHERE status IN ('starting','recording','degraded','stopping','finalizing','uploading')) AS processing,
			COUNT(*) FILTER (WHERE status IN ('failed','cancelled')) AS failed`).
				Where("platform_conference_id = ? AND mode IN ('composite','audio_only','individual_tracks','screen_focus')", conferenceID).Scan(&result.Recordings).Error
		})
	return result, err
}
