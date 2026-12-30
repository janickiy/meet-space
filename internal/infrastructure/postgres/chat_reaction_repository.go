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

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// reactionTable выбирает таблицу реакций для конференции или переписки.
func (r *ChatRepository) reactionTable() string {
	if r.direct {
		return "conversation_message_reactions"
	}
	return "chat_message_reactions"
}

// SetReaction устанавливает или очищает реакцию аккаунта и возвращает сводку по сообщению.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - scopeID: идентификатор конференции или переписки с сообщением.
//   - messageID: идентификатор сообщения, реакции на которое изменились.
//   - emoji: новый эмодзи или пустая строка для снятия реакции.
func (r *ChatRepository) SetReaction(ctx context.Context, userID, scopeID, messageID, emoji string) ([]chat.MessageReaction, error) {
	if emoji != "" && !chat.AllowedMessageReaction(emoji) {
		return nil, apperrors.ErrInvalidInput
	}
	var reactions []chat.MessageReaction
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if emoji != "" {
			if err := r.checkConversationBlock(tx, userID, scopeID); err != nil {
				return err
			}
		}
		if _, err := r.authorize(tx, userID, scopeID, true, true); err != nil {
			return err
		}
		cutoff, err := r.historyCutoff(tx, userID, scopeID)
		if err != nil {
			return err
		}
		query := r.messages(tx).Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(r.sql("conference_id=? AND id=? AND sequence>? AND deleted_at IS NULL"), scopeID, messageID, cutoff)
		if r.direct {
			query = query.Where("kind='text'")
		}
		var message chat.Message
		if err := query.Take(&message).Error; err != nil {
			return mapNotFound(err)
		}
		table := r.reactionTable()
		if emoji == "" {
			err = tx.Exec("DELETE FROM "+table+" WHERE message_id=? AND user_id=?", message.ID, userID).Error
		} else {
			scopeColumn := r.sql("conference_id")
			err = tx.Exec(`INSERT INTO `+table+` (`+scopeColumn+`,message_id,user_id,emoji) VALUES (?,?,?,?)
				ON CONFLICT (message_id,user_id) DO UPDATE SET emoji=EXCLUDED.emoji
				WHERE `+table+`.emoji IS DISTINCT FROM EXCLUDED.emoji`, scopeID, message.ID, userID, emoji).Error
		}
		if err != nil {
			return err
		}
		byMessage, err := r.messageReactions(tx, userID, []string{message.ID})
		reactions = byMessage[message.ID]
		return err
	})
	if err != nil {
		return nil, err
	}
	if reactions == nil {
		reactions = []chat.MessageReaction{}
	}
	return reactions, nil
}

// messageReactions загружает сводки реакций с учётом выбора текущего пользователя.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - messageIDs: идентификаторы сообщений для выборки реакций.
func (r *ChatRepository) messageReactions(tx *gorm.DB, userID string, messageIDs []string) (map[string][]chat.MessageReaction, error) {
	var rows []struct {
		MessageID            string
		chat.MessageReaction `gorm:"embedded"`
	}
	if err := tx.Table(r.reactionTable()).
		Select("message_id, emoji, count(*) AS count, bool_or(user_id=?) AS selected", userID).
		Where("message_id IN ?", messageIDs).
		Group("message_id, emoji").Order(`message_id, emoji COLLATE "C"`).Scan(&rows).Error; err != nil {
		return nil, err
	}
	byMessage := make(map[string][]chat.MessageReaction, len(rows))
	for _, row := range rows {
		byMessage[row.MessageID] = append(byMessage[row.MessageID], row.MessageReaction)
	}
	return byMessage, nil
}

// decorateMessagesForViewer дополняет доступные сообщения реакциями для текущего пользователя.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - items: сообщения для дополнения сведениями о реакциях.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - cutoff: номер сообщения, до которого включительно скрыта история.
func (r *ChatRepository) decorateMessagesForViewer(tx *gorm.DB, items []chat.Message, userID string, cutoff int64) error {
	if err := r.decorateMessages(tx, items, cutoff); err != nil {
		return err
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.DeletedAt == nil && item.CallID == nil {
			ids = append(ids, item.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	byMessage, err := r.messageReactions(tx, userID, ids)
	if err != nil {
		return err
	}
	for i := range items {
		items[i].Reactions = byMessage[items[i].ID]
	}
	return nil
}
