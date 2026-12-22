package chat

type SafetyReportRequest struct {
	UserID         string  `json:"userId"`
	ConversationID string  `json:"conversationId,omitempty"`
	ConferenceID   string  `json:"conferenceId,omitempty"`
	MessageID      *string `json:"messageId,omitempty"`
	Reason         string  `json:"reason"`
}
