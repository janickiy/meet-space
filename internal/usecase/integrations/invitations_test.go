// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package integrations

import (
	"strings"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/integrations"
)

// TestInvitationEmailVariants проверяет метаданные, HTML и текст
// приглашений с расписанием и без даты.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestInvitationEmailVariants(t *testing.T) {
	const (
		key       = "test-invitation-1"
		to        = "guest@example.test"
		title     = "План & график"
		organizer = "Анна & Павел"
		link      = "https://meet.example.test/i/code"
	)
	start := time.Date(2026, 12, 12, 15, 15, 0, 0, time.FixedZone("MSK", 3*60*60))
	for _, tc := range []struct {
		name, subject, description, timeLabel string
		render                                func(string, string, string, string, *time.Time, string) (integrations.EmailMessage, error)
	}{
		{"invitation", "Приглашение на встречу", "Вас пригласили на встречу", "Время встречи", RenderInvitationEmail},
		{"reminder", "Напоминание о встрече", "Скоро состоится встреча", "Начало встречи", RenderInvitationReminderEmail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message, err := tc.render(key, to, title, organizer, &start, link)
			if err != nil {
				t.Fatal(err)
			}
			if message.IdempotencyKey != key || message.To != to || message.Subject != tc.subject {
				t.Fatalf("wrong metadata: %+v", message)
			}
			when := tc.timeLabel + ": 12.12.2026 12:15 UTC"
			for _, value := range []string{tc.description, "План &amp; график", "Анна &amp; Павел", when, `href="` + link + `"`} {
				if !strings.Contains(message.HTML, value) {
					t.Errorf("HTML omits %q", value)
				}
			}
			for _, value := range []string{tc.description, title, organizer, when, link} {
				if !strings.Contains(message.Text, value) {
					t.Errorf("plain text omits %q", value)
				}
			}
			unscheduled, err := tc.render(key, to, title, organizer, nil, link)
			if err != nil || strings.Contains(unscheduled.HTML, tc.timeLabel) || strings.Contains(unscheduled.Text, tc.timeLabel) {
				t.Fatalf("unscheduled invitation mentions a date: %v", err)
			}
		})
	}
}
