// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import "gorm.io/gorm"

// createConversationNotifications создаёт идемпотентные уведомления для получателей сообщений,
// соответствующих критериям, после сохранения нового сообщения.
//
// Уведомления связаны с транзакцией сообщения: повторные попытки, сбои и вложения не могут
// создать уведомление без подтверждённого сообщения.  Группы ограничены существующим лимитом на
// количество участников; неактивные участники, а также отправитель исключаются.
//
// @Parameters:
//   - tx: Текущая транзакция в базе данных.
//   - messageID: Идентификатор сообщения в рамках авторизованного диалога.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func createConversationNotifications(tx *gorm.DB, messageID string) error {
	return tx.Exec(`INSERT INTO notifications(id,user_id,type,payload,dedup_key,created_at)
		SELECT gen_random_uuid(),member.user_id,'chat.message',
		 jsonb_build_object('conversationId',c.id,'conversationType',c.type,'messageId',m.id,
		  'isReply',COALESCE(reply.sender_user_id=member.user_id,FALSE)),
		 'conversation-message:'||m.id::text,m.created_at
		FROM conversation_messages m JOIN conversations c ON c.id=m.conversation_id AND c.deleted_at IS NULL
		JOIN conversation_members member ON member.conversation_id=c.id
		JOIN users u ON u.id=member.user_id AND u.guest_conference_id IS NULL AND u.deleted_at IS NULL
		LEFT JOIN conversation_messages reply ON reply.id=m.reply_to_id AND reply.conversation_id=c.id AND reply.deleted_at IS NULL
		WHERE m.id=? AND m.deleted_at IS NULL AND member.user_id<>m.sender_user_id
		 AND member.left_at IS NULL AND member.hidden_at IS NULL AND member.notifications_enabled
		 AND m.sequence>member.history_cleared_through
		ON CONFLICT(user_id,dedup_key) DO NOTHING`, messageID).Error
}

// notificationVisibilitySQL формирует предикат доступа, используемый для скрытия уведомлений,
// источник которых больше не виден.
//
// Канонические UUID из JSON проверяются до приведения типа: повреждённые значения
// не прерывают ленту, а индексируемые столбцы сохраняют тип UUID. В полезных данных нет текста
// сообщения или вложений; при открытии целевого объекта всегда проверяются текущие разрешения.
//
// @Parameters:
//   - alias: Псевдоним отношения SQL, управляемый сервером.
//
// @returns:
//   - result1: Предикат доступа к уведомлениям, созданный сервером.
func notificationVisibilitySQL(alias string) string {
	conferenceID := notificationPayloadUUID(alias, "conferenceId")
	conversationID := notificationPayloadUUID(alias, "conversationId")
	messageID := notificationPayloadUUID(alias, "messageId")
	return `NOT EXISTS (SELECT 1 FROM conference_chat_preferences cp
		WHERE cp.user_id=` + alias + `.user_id AND cp.conference_id=` + conferenceID + `
		AND (cp.left_at IS NOT NULL OR NOT cp.notifications_enabled))
		AND (` + alias + `.type<>'chat.message' OR (
		 EXISTS(SELECT 1 FROM conversations c
		 JOIN conversation_members member ON member.conversation_id=c.id AND member.user_id=` + alias + `.user_id
		 JOIN conversation_messages m ON m.conversation_id=c.id AND m.id=` + messageID + `
		 WHERE c.id=` + conversationID + ` AND c.deleted_at IS NULL
		 AND member.left_at IS NULL AND member.hidden_at IS NULL AND member.notifications_enabled
		 AND m.deleted_at IS NULL AND m.sender_user_id<>member.user_id AND m.sequence>member.history_cleared_through)
		 OR (COALESCE(` + alias + `.payload->>'conversationId','')='' AND
		 EXISTS(SELECT 1 FROM chat_messages m JOIN conference_participants p ON p.conference_id=m.conference_id
		 WHERE m.id=` + messageID + ` AND m.conference_id=` + conferenceID + `
		 AND p.user_id=` + alias + `.user_id AND p.admission_state='admitted' AND p.status IN ('joined','left')
		 AND m.deleted_at IS NULL AND m.sender_user_id<>p.user_id))))`
}

// notificationPayloadUUID формирует безопасное выражение для чтения UUID из данных уведомления.
// Только сервер задаёт имена полей. CASE защищает приведение типа при любом порядке вычисления
// WHERE.
//
// @Parameters:
//   - alias: псевдоним таблицы уведомлений в SQL.
//   - key: имя поля в JSON уведомления.
func notificationPayloadUUID(alias, key string) string {
	value := alias + ".payload->>'" + key + "'"
	return "(CASE WHEN " + value + " ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN (" + value + ")::uuid END)"
}
