// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package realtime

const MessageReactionsUpdated = "chat.message.reactions.updated"

const ConversationTyping = "conversation.typing"

// TypingUpdate is an ephemeral hint. Draft text never leaves the client.
type TypingUpdate struct {
	ConversationID string `json:"conversationId"`
	Type           string `json:"type"`
	UserID         string `json:"userId"`
	Typing         bool   `json:"typing"`
}

// MessageReactionsUpdate identifies a message whose reaction summary should be fetched again.
type MessageReactionsUpdate struct {
	ConversationID string `json:"conversationId,omitempty"`
	MessageID      string `json:"messageId"`
}

// AllowedReaction проверяет, относится ли реакция к фиксированному набору реакций,
// поддерживаемых протоколом.
//
// @Parameters:
//   - emoji: Одна из временных реакций, поддерживаемых протоколом.
//
// @returns:
//   - result1: Указывает, выполняется ли задокументированное условие операции и произошло
//     ли успешное изменение ее условного состояния.
func AllowedReaction(emoji string) bool {
	return emoji == "👍" || emoji == "👏" || emoji == "❤️" || emoji == "😂"
}

// LowPriorityEvent определяет события, которые могут использовать ограниченную очередь с низким
// приоритетом в режиме реального времени.
//
// @Parameters:
//   - kind: Подтвержденное событие, задание, категория медиаданных или ресурсов.
//
// @returns:
//   - result1: Указывает, выполняется ли задокументированное условие операции и произошло
//     ли успешное изменение ее условного состояния.
func LowPriorityEvent(kind string) bool {
	switch kind {
	case "reaction.created", "chat.message.created", "chat.message.updated", "chat.message.deleted", "chat.read.updated", MessageReactionsUpdated:
		return true
	default:
		return false
	}
}
