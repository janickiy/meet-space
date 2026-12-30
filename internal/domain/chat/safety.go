// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package chat

type SafetyReportRequest struct {
	UserID         string  `json:"userId"`
	ConversationID string  `json:"conversationId,omitempty"`
	ConferenceID   string  `json:"conferenceId,omitempty"`
	MessageID      *string `json:"messageId,omitempty"`
	Reason         string  `json:"reason"`
}
