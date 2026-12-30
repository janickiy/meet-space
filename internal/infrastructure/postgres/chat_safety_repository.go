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

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type ChatSafetyRepository struct{ db *gorm.DB }

// NewChatSafetyRepository создаёт репозиторий блокировок и жалоб.
//
// @Parameters:
//   - db: подключение к PostgreSQL через GORM.
func NewChatSafetyRepository(db *gorm.DB) *ChatSafetyRepository {
	return &ChatSafetyRepository{db: db.Session(&gorm.Session{Logger: logger.Discard})}
}

// lockCommunicationPair блокирует пару пользователей в транзакции до захвата блокировок чатов и
// аккаунтов. Отправка сообщения или звонок либо завершится раньше запрета на общение, либо учтёт
// его.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - a: идентификатор первого пользователя.
//   - b: идентификатор второго пользователя.
func lockCommunicationPair(tx *gorm.DB, a, b string) error {
	if a > b {
		a, b = b, a
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "meetspace-user-block:"+a+":"+b).Error
}

// checkPairBlock проверяет, заблокировал ли кто-либо из двух пользователей другого.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - a: идентификатор первого пользователя.
//   - b: идентификатор второго пользователя.
func checkPairBlock(tx *gorm.DB, a, b string) error {
	var blocked bool
	err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM safety_user_blocks
		WHERE (blocker_user_id=? AND blocked_user_id=?) OR (blocker_user_id=? AND blocked_user_id=?))`, a, b, b, a).Scan(&blocked).Error
	if err != nil {
		return err
	}
	if blocked {
		return apperrors.New(apperrors.ErrConflict, "direct communication is unavailable")
	}
	return nil
}

// checkConversationBlock проверяет ограничения общения для участника переписки.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - conversationID: идентификатор переписки.
func (r *ChatRepository) checkConversationBlock(tx *gorm.DB, actor, conversationID string) error {
	if !r.direct {
		return nil
	}
	var pair struct{ UserLowID, UserHighID string }
	err := tx.Table("conversations").Select("user_low_id,user_high_id").
		Where("id=? AND type='direct' AND (user_low_id=? OR user_high_id=?)", conversationID, actor, actor).Take(&pair).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Group chats and unknown dialogs still use their normal authorization.
		return nil
	}
	if err != nil {
		return err
	}
	if err := lockCommunicationPair(tx, pair.UserLowID, pair.UserHighID); err != nil {
		return err
	}
	return checkPairBlock(tx, pair.UserLowID, pair.UserHighID)
}

// BlockedByCaller проверяет, заблокировал ли инициатор указанного пользователя.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - target: идентификатор второго пользователя.
func (r *ChatSafetyRepository) BlockedByCaller(ctx context.Context, actor, target string) (bool, error) {
	var blocked bool
	err := r.db.WithContext(ctx).Raw(`SELECT EXISTS(SELECT 1 FROM safety_user_blocks
		WHERE blocker_user_id=? AND blocked_user_id=?)`, actor, target).Scan(&blocked).Error
	return blocked, err
}

// SetUserBlock устанавливает или снимает блокировку другого пользователя.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - target: идентификатор второго пользователя.
//   - block: true для установки блокировки, false для её снятия.
func (r *ChatSafetyRepository) SetUserBlock(ctx context.Context, actor, target string, block bool) error {
	if actor == target {
		return apperrors.ErrInvalidInput
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCommunicationPair(tx, actor, target); err != nil {
			return err
		}
		if !block {
			return tx.Exec("DELETE FROM safety_user_blocks WHERE blocker_user_id=? AND blocked_user_id=?", actor, target).Error
		}
		var rows []string
		if err := tx.Table("users").Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id IN ? AND guest_conference_id IS NULL AND deleted_at IS NULL", []string{actor, target}).
			Order("id").Pluck("id", &rows).Error; err != nil {
			return err
		}
		if len(rows) != 2 {
			return apperrors.ErrNotFound
		}
		return tx.Exec(`INSERT INTO safety_user_blocks(blocker_user_id,blocked_user_id)
			VALUES (?,?) ON CONFLICT DO NOTHING`, actor, target).Error
	})
}

// SubmitSafetyReport регистрирует жалобу на содержимое чата или его участника.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - request: объект жалобы и указанные заявителем основания.
func (r *ChatSafetyRepository) SubmitSafetyReport(ctx context.Context, actor string, request chat.SafetyReportRequest) error {
	if actor == request.UserID || (request.ConversationID == "") == (request.ConferenceID == "") {
		return apperrors.ErrInvalidInput
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		personalChat := request.ConversationID != ""
		repo := NewChatRepository(r.db)
		scope := request.ConferenceID
		if personalChat {
			repo = NewDirectChatRepository(r.db)
			scope = request.ConversationID
		}
		if _, err := repo.authorize(tx, actor, scope, false, false); err != nil {
			return err
		}
		if err := validateSafetyReportTarget(tx, repo, actor, scope, request); err != nil {
			return err
		}
		var messageID, conferenceMessageID *string
		if personalChat {
			messageID = request.MessageID
		} else {
			conferenceMessageID = request.MessageID
		}
		return tx.Exec(`INSERT INTO safety_reports(reporter_user_id,target_user_id,conversation_id,conference_id,message_id,conference_message_id,reason)
			VALUES (?,?,NULLIF(?,'')::uuid,NULLIF(?,'')::uuid,?,?,?) ON CONFLICT DO NOTHING`,
			actor, request.UserID, request.ConversationID, request.ConferenceID, messageID, conferenceMessageID, request.Reason).Error
	})
}

// validateSafetyReportTarget проверяет доступ заявителя к объекту жалобы и соответствие выбранному
// чату.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - repo: репозиторий проверяемого чата.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - scope: идентификатор конференции или переписки, к которой относится жалоба.
//   - request: объект жалобы и указанные заявителем основания.
func validateSafetyReportTarget(tx *gorm.DB, repo *ChatRepository, actor, scope string, request chat.SafetyReportRequest) error {
	var available bool
	var err error
	switch {
	case request.MessageID != nil:
		cutoff, cutoffErr := repo.historyCutoff(tx, actor, scope)
		if cutoffErr != nil {
			return cutoffErr
		}
		filter := "conference_id=? AND sender_user_id=? AND id=? AND sequence>? AND deleted_at IS NULL"
		if repo.direct {
			filter += " AND kind='text'"
		}
		err = tx.Raw(repo.sql("SELECT EXISTS(SELECT 1 FROM chat_messages WHERE "+filter+")"),
			scope, request.UserID, *request.MessageID, cutoff).Scan(&available).Error
	case repo.direct:
		err = tx.Raw(`SELECT EXISTS(SELECT 1 FROM conversation_members
			WHERE conversation_id=? AND user_id=? AND left_at IS NULL)`, scope, request.UserID).Scan(&available).Error
	default:
		err = tx.Raw(`SELECT EXISTS(SELECT 1 FROM conference_participants
			WHERE conference_id=? AND user_id=? AND admission_state='admitted')`, scope, request.UserID).Scan(&available).Error
	}
	if err != nil {
		return err
	}
	if !available {
		return apperrors.ErrNotFound
	}
	return nil
}
