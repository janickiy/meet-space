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
	"crypto/subtle"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/settings"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ConferenceRepository сохраняет информацию о жизненном цикле конференции и членстве участников
// с помощью GORM.
type ConferenceRepository struct {
	db       *gorm.DB
	settings settings.Reader
}

// NewConferenceRepository создает репозиторий конференций с зависимостями и ограничениями,
// необходимыми для проведения конференции.
//
// @Parameters:
//   - db: Database дескриптор, используемый для операции или транзакции.
//
// @returns:
//   - result1: Созданный или загруженный репозиторий конференций.
func NewConferenceRepository(db *gorm.DB) *ConferenceRepository { return &ConferenceRepository{db: db} }

// Create создает и сохраняет новую конференцию для действующей учетной записи.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - conference: Conference запись и проверенные метаданные о жизненном цикле.
//   - owner: Учетная запись, участник или работник, которому принадлежит ресурс.
//
// @returns:
//   - result1: Результирующая конференция.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Create(ctx context.Context, conference conferences.Conference, owner conferences.Participant) (conferences.Conference, error) {
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			var account users.User
			if err := tx.Clauses(clause.Locking{Strength: "KEY SHARE"}).Where("id=? AND deleted_at IS NULL", conference.OwnerID).Take(&account).Error; err != nil {
				return mapNotFound(err)
			}
			if err := tx.Create(&conference).Error; err != nil {
				return err
			}
			return tx.Create(&owner).Error
		})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "conferences_invite_code_key" {
		return conferences.Conference{}, conferences.ErrInviteCollision
	}
	return conference, err
}

// Get загружает запрошенную конференцию в рамках полномочий вызывающей стороны.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//
// @returns:
//   - result1: Результирующая конференция.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Get(ctx context.Context, id string) (conferences.Conference, error) {
	return findConference(r.db.WithContext(ctx), id, false)
}

// GetByInvite загружает конференцию, связанную с действительным кодом приглашения.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - code: Ограниченный публичный статус или код ошибки.
//
// @returns:
//   - result1: Результирующая конференция.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) GetByInvite(ctx context.Context, code string) (conferences.Conference, error) {
	var conference conferences.Conference
	err := r.db.WithContext(ctx).Where("invite_code = ? AND kind = 'meeting'", code).Take(&conference).Error
	return conference, mapNotFound(err)
}

// ListForUser возвращает только те конференции, которые доступны для просмотра в рамках
// членства указанной учетной записи.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - limit: Максимальное количество результатов или операций в этом пакете.
//   - offset: Количество результатов, пропущенных до перехода на запрошенную страницу.
//
// @returns:
//   - result1: Собранные данные о конференции.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) ListForUser(ctx context.Context, userID string, limit, offset int) ([]conferences.Conference, error) {
	items := []conferences.Conference{}
	err := r.db.WithContext(ctx).Model(&conferences.Conference{}).
		Where("conferences.kind = 'meeting'").
		Joins("JOIN conference_participants p ON p.conference_id = conferences.id").
		Where("p.user_id = ? AND p.admission_state IN ('admitted','waiting')", userID).
		Where("NOT EXISTS (SELECT 1 FROM conference_chat_preferences cp WHERE cp.conference_id=conferences.id AND cp.user_id=? AND cp.left_at IS NOT NULL)", userID).
		Order("conferences.created_at DESC, conferences.id").
		Limit(limit).Offset(offset).Find(&items).Error
	return items, err
}

// Membership загружает сохраненное членство учетной записи в запрошенной конференции.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//
// @returns:
//   - result1: Полученный участник.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Membership(ctx context.Context, id, userID string) (conferences.Participant, error) {
	return findMembership(r.db.WithContext(ctx), id, userID)
}

// Participants возвращает участников конференции, доступных для просмотра действующей учетной
// записи.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - limit: Максимальное количество результатов или операций в этом пакете.
//   - offset: Количество результатов, пропущенных до перехода на запрошенную страницу.
//
// @returns:
//   - result1: Собранные данные об участниках.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Participants(ctx context.Context, id string, limit, offset int) ([]conferences.Participant, error) {
	items := []conferences.Participant{}
	err := conferenceParticipantView(r.db.WithContext(ctx)).Where("p.conference_id = ?", id).
		Order("p.created_at ASC, p.id").Limit(limit).Offset(offset).Find(&items).Error
	return items, err
}

// Transition применяет допустимый переход между этапами жизненного цикла конференции без
// перезаписи более нового состояния.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//   - target: Целевое состояние, учетная запись или декодированное значение в соответствии с
//     типом.
//
// @returns:
//   - result1: Результирующая конференция.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Transition(ctx context.Context, id, userID string, target conferences.Status) (conferences.Conference, error) {
	var conference conferences.Conference
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			var err error
			conference, err = findConference(tx, id, true)
			if err != nil {
				return err
			}
			if conference.OwnerID != userID {
				return apperrors.ErrForbidden
			}
			if !conferences.CanTransition(conference.Status, target) {
				return apperrors.New(apperrors.ErrConflict, "conference status does not allow this transition")
			}
			now := time.Now().UTC()
			updates := map[string]any{"status": target}
			if target == conferences.Active {
				updates["started_at"] = now
			} else {
				updates["finished_at"] = now
			}
			if err := tx.Model(&conference).Updates(updates).Error; err != nil {
				return err
			}
			if target == conferences.Finished || target == conferences.Cancelled {
				if err := stopConferenceRecordings(tx, id); err != nil {
					return err
				}
				if err := tx.Model(&conferences.Participant{}).
					Where("conference_id = ? AND status = ?", id, conferences.Joined).
					Updates(map[string]any{"status": conferences.Left, "left_at": now, "microphone_enabled": false, "camera_enabled": false, "screen_sharing": false, "media_policy_version": gorm.Expr("media_policy_version + 1")}).Error; err != nil {
					return err
				}
			}
			conference, err = findConference(tx, id, false)
			return err
		})
	return conference, err
}

// Join создает или возобновляет авторизованное членство или подключение к медиакомнате,
// сохраняя текущие идентификационные данные.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - user: Подтвержденная запись учетной записи, для которой обрабатывается публичная
//     идентификация или сеанс на сервере.
//   - inviteCode: Подтвержденный код приглашения на конференцию.
//
// @returns:
//   - result1: Полученный участник.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Join(ctx context.Context, id string, user users.User, inviteCode string) (conferences.Participant, error) {
	var participant conferences.Participant
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			conference, err := findConference(tx, id, true)
			if err != nil {
				return err
			}
			if conference.Status != conferences.Created && conference.Status != conferences.Active && conference.Status != conferences.Scheduled {
				return apperrors.New(apperrors.ErrConflict, "conference is closed")
			}
			if conference.MediaE2EE {
				if err = requireMediaAccount(tx, user.ID); err != nil {
					return err
				}
			}
			participant, err = findMembership(tx, id, user.ID)
			missing := errors.Is(err, apperrors.ErrNotFound)
			if err != nil && !missing {
				return err
			}
			hasInvite := inviteCode != "" && subtle.ConstantTimeCompare([]byte(inviteCode), []byte(conference.InviteCode)) == 1
			if missing && !hasInvite {
				return apperrors.New(apperrors.ErrForbidden, "inviteCode is required for a new membership")
			}
			if !missing && participant.IsRejectedOrKicked() {
				return apperrors.New(apperrors.ErrForbidden, "this membership cannot rejoin the conference")
			}
			if !missing {
				if err := tx.Exec("UPDATE conference_chat_preferences SET left_at=NULL,updated_at=clock_timestamp() WHERE conference_id=? AND user_id=? AND left_at IS NOT NULL", id, user.ID).Error; err != nil {
					return err
				}
			}
			if !missing && participant.CanParticipate() {
				return nil
			}
			now := time.Now().UTC()
			if missing {
				userID := user.ID
				participant = conferences.Participant{ID: uuid.NewString(), ConferenceID: id, UserID: &userID,
					DisplayName: user.ParticipantName(), Role: conferences.ParticipantRole, Status: conferences.Joined, JoinedAt: &now, AdmissionState: conferences.AdmissionAdmitted}
				if conference.WaitingRoomEnabled && !hasInvite {
					participant.Status, participant.AdmissionState, participant.JoinedAt = conferences.Waiting, conferences.AdmissionWaiting, nil
				} else if conference.Status == conferences.Scheduled {
					participant.Status, participant.JoinedAt = conferences.Left, nil
				}
				return tx.Create(&participant).Error
			}
			// Приглашение дает право на немедленный доступ, в том числе для участника, который
			// ранее находился в режиме ожидания. Явный отказ и удаление были проверены выше.
			if hasInvite && participant.AdmissionState == conferences.AdmissionWaiting {
				status := conferences.Joined
				var joinedAt *time.Time = &now
				if conference.Status == conferences.Scheduled {
					status, joinedAt = conferences.Left, nil
				}
				if err := tx.Model(&participant).Updates(map[string]any{"status": status, "admission_state": conferences.AdmissionAdmitted, "admission_decided_at": now, "admission_version": gorm.Expr("admission_version + 1"), "joined_at": joinedAt, "left_at": nil, "media_policy_version": gorm.Expr("media_policy_version + 1")}).Error; err != nil {
					return err
				}
				participant, err = findMembership(tx, id, user.ID)
				return err
			}
			// Без приглашения сохраняется предыдущее состояние доступа.
			if participant.AdmissionState == conferences.AdmissionWaiting {
				if participant.Status == conferences.Waiting {
					return nil
				}
				return tx.Model(&participant).Update("status", conferences.Waiting).Error
			}
			if conference.Status == conferences.Scheduled {
				return nil
			}
			if err := tx.Model(&participant).Updates(map[string]any{"status": conferences.Joined, "joined_at": now, "left_at": nil, "media_policy_version": gorm.Expr("media_policy_version + 1")}).Error; err != nil {
				return err
			}
			participant, err = findMembership(tx, id, user.ID)
			return err
		})
	return participant, err
}

// Leave отменяет активное членство или подключение к мультимедиа, сохраняя при этом сохранённую
// историю разговоров или конференций.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//
// @returns:
//   - result1: Полученный участник.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *ConferenceRepository) Leave(ctx context.Context, id, userID string) (conferences.Participant, error) {
	var participant conferences.Participant
	err := r.db.WithContext(ctx).Transaction(

		func(tx *gorm.DB) error {
			if _, err := findConference(tx, id, true); err != nil {
				return err
			}
			var err error
			participant, err = findMembership(tx, id, userID)
			if errors.Is(err, apperrors.ErrNotFound) {
				return apperrors.ErrForbidden
			}
			if err != nil {
				return err
			}
			if participant.Status == conferences.Waiting {
				return tx.Model(&participant).Update("status", conferences.Left).Error
			}
			if participant.Status != conferences.Joined {
				return nil
			}
			if err := tx.Model(&participant).Updates(map[string]any{"status": conferences.Left, "left_at": time.Now().UTC(), "microphone_enabled": false, "camera_enabled": false, "screen_sharing": false, "media_policy_version": gorm.Expr("media_policy_version + 1")}).Error; err != nil {
				return err
			}
			participant, err = findMembership(tx, id, userID)
			return err
		})
	return participant, err
}

// findConference загружает конференцию, используемую для авторизации текущей транзакции.
//
// @Parameters:
//   - db: Database дескриптор, используемый для операции или транзакции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - locked: Указывает, должен ли запрос блокировать выбранную строку перед изменением.
//
// @returns:
//   - result1: Результирующая конференция.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func findConference(db *gorm.DB, id string, locked bool) (conferences.Conference, error) {
	return findMediaRoom(db.Where("kind = 'meeting'"), id, locked)
}

// findMediaRoom включает в себя приватные переговорные комнаты. Его может использовать только
// жизненный цикл медиа. Для обычных совещаний APIs необходимо использовать findConference.
//
// @Parameters:
//   - db: Database дескриптор, используемый для операции или транзакции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - locked: Указывает, должен ли запрос блокировать выбранную строку перед изменением.
//
// @returns:
//   - result1: Результирующая конференция.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func findMediaRoom(db *gorm.DB, id string, locked bool) (conferences.Conference, error) {
	if locked {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var conference conferences.Conference
	err := db.Where("id = ?", id).Take(&conference).Error
	return conference, mapNotFound(err)
}

// findMembership загружает данные о членстве участников, используемые в рамках текущей
// транзакции.
//
// @Parameters:
//   - db: Database дескриптор, используемый для операции или транзакции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//
// @returns:
//   - result1: Полученный участник.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func findMembership(db *gorm.DB, id, userID string) (conferences.Participant, error) {
	var participant conferences.Participant
	err := conferenceParticipantView(db).Where("p.conference_id = ? AND p.user_id = ?", id, userID).Take(&participant).Error
	return participant, mapNotFound(err)
}

const conferenceParticipantProfileJoin = `LEFT JOIN users profile ON profile.id = p.user_id
	AND profile.guest_conference_id IS NULL AND profile.deleted_at IS NULL`

const conferenceParticipantName = "COALESCE(NULLIF(profile.display_name, ''), p.display_name)"

// A rename must make the public participant newer than any cached presence snapshot.
const conferenceParticipantFields = `p.id, p.conference_id, p.user_id, ` + conferenceParticipantName + ` AS display_name,
	p.role, p.status, p.joined_at, p.left_at, p.created_at,
	GREATEST(p.updated_at, profile.updated_at) AS updated_at,
	p.microphone_enabled, p.camera_enabled, p.screen_sharing, p.microphone_blocked,
	p.camera_blocked, p.screen_blocked, p.media_policy_version, p.admission_state,
	p.admission_decided_at, p.admission_version`

// conferenceParticipantView строит запрос профилей участников конференции.
//
// @Parameters:
//   - db: исходный запрос GORM.
func conferenceParticipantView(db *gorm.DB) *gorm.DB {
	return db.Table("conference_participants p").Joins(conferenceParticipantProfileJoin).Select(conferenceParticipantFields)
}

// WithSettings подключает источник действующих правил хранения записей до начала обработки
// запросов.
//
// @Parameters:
//   - reader: источник политики хранения записей.
func (r *ConferenceRepository) WithSettings(reader settings.Reader) *ConferenceRepository {
	r.settings = reader
	return r
}
