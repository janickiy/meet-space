// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package conferencesapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
)

type participantActionService struct {
	Service
	ControlService
	calls                               int
	conferenceID, participantID, action string
	err                                 error
}

// record сохраняет действие над участником и подсчитывает вызовы.
//
// @Parameters:
//   - conferenceID: Идентификатор конференции.
//   - participantID: Идентификатор участника.
//   - action: Действие модератора.
func (s *participantActionService) record(conferenceID, participantID, action string) (conferences.ParticipantView, error) {
	s.calls++
	s.conferenceID, s.participantID, s.action = conferenceID, participantID, action
	return conferences.ParticipantView{}, s.err
}

// Admission фиксирует решение о допуске участника в конференцию.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор модератора.
//   - conferenceID: Идентификатор конференции.
//   - participantID: Идентификатор участника.
//   - request: Решение о допуске.
func (s *participantActionService) Admission(_ context.Context, _, conferenceID, participantID string, request conferences.AdmissionRequest) (conferences.ParticipantView, error) {
	return s.record(conferenceID, participantID, request.Decision)
}

// Moderate фиксирует команду модератора для выбранного участника.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор модератора.
//   - conferenceID: Идентификатор конференции.
//   - participantID: Идентификатор участника.
//   - request: Команда модерации.
func (s *participantActionService) Moderate(_ context.Context, _, conferenceID, participantID string, request conferences.ModerationRequest) (conferences.ParticipantView, error) {
	return s.record(conferenceID, participantID, request.Action)
}

// TestParticipantActionHTTPContract проверяет разбор параметров и ответы HTTP для
// допуска и модерации участников.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestParticipantActionHTTPContract(t *testing.T) {
	const conferenceID = "7fbd3f70-18a3-4f4a-b8c3-93cef3395657"
	const participantID = "5c2d7e6a-090a-4a46-ae10-735c631d0d28"
	for _, action := range []struct {
		name    string
		payload string
		handler func(*participantActionService) gin.HandlerFunc
	}{
		{"admit", `{"decision":"admit"}`, func(s *participantActionService) gin.HandlerFunc { return NewHandler(s).Admission }},
		{"kick", `{"action":"kick"}`, func(s *participantActionService) gin.HandlerFunc { return NewControlHandler(s).Moderate }},
	} {
		t.Run(action.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, meeting, participant, body, message string
				code, calls                               int
				err                                       error
			}{
				{"success", strings.ToUpper(conferenceID), strings.ToUpper(participantID), action.payload, "", http.StatusOK, 1, nil},
				{"invalid_conference", "not-a-uuid", participantID, action.payload, "conference id must be a non-zero UUID", http.StatusUnprocessableEntity, 0, nil},
				{"zero_participant", conferenceID, "00000000-0000-0000-0000-000000000000", action.payload, "invalid input", http.StatusUnprocessableEntity, 0, nil},
				{"invalid_body", conferenceID, participantID, `{"unknown":true}`, "invalid json body or unknown fields", http.StatusBadRequest, 0, nil},
				{"service_error", conferenceID, participantID, action.payload, "access denied", http.StatusForbidden, 1, apperrors.ErrForbidden},
			} {
				t.Run(tc.name, func(t *testing.T) {
					service := &participantActionService{err: tc.err}
					response := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(response)
					c.Params = gin.Params{{Key: "id", Value: tc.meeting}, {Key: "participantId", Value: tc.participant}}
					c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
					action.handler(service)(c)
					var body struct {
						Status, Message string
						Item            json.RawMessage
					}
					if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
						t.Fatal(err)
					}
					if response.Code != tc.code || service.calls != tc.calls || body.Message != tc.message {
						t.Fatalf("status=%d calls=%d body=%s", response.Code, service.calls, response.Body)
					}
					if tc.calls != 0 && (service.conferenceID != conferenceID || service.participantID != participantID || service.action != action.name) {
						t.Fatalf("wrong service arguments: %+v", service)
					}
					if tc.code == http.StatusOK && (body.Status != "success" || len(body.Item) == 0) {
						t.Fatalf("missing success envelope: %s", response.Body)
					}
					if tc.code != http.StatusOK && (body.Status != "failed" || len(body.Item) != 0) {
						t.Fatalf("wrong error envelope: %s", response.Body)
					}
				})
			}
		})
	}
}
