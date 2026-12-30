// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httpmiddleware

import "testing"

// TestGuestScopeCannotCrossResourceBoundaries проверяет границы гостевого доступа для другой
// встречи, похожих префиксов идентификаторов и маршрутов аккаунта.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestGuestScopeCannotCrossResourceBoundaries(t *testing.T) {
	const meeting = "00000000-0000-4000-8000-000000000001"
	for _, tc := range []struct {
		method, path string
		allowed      bool
	}{
		{"GET", "/api/v1/conferences/" + meeting, true},
		{"GET", "/api/v1/conferences/" + meeting + "/chat/messages", true},
		{"POST", "/api/v1/conferences/00000000-0000-4000-8000-000000000002/join", false},
		{"GET", "/api/v1/conferences/" + meeting + "extra", false},
		{"GET", "/api/v1/conversations/" + meeting, false},
		{"PATCH", "/api/v1/auth/me", false},
		{"GET", "/api/v1/auth/me", true},
		{"GET", "/api/v1/attachments/policy", true},
		{"POST", "/api/v1/attachments/policy", false},
		{"GET", "/api/v1/attachments/policy/extra", false},
		{"POST", "/api/v1/auth/session", false},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if got := GuestRequestAllowed(tc.method, tc.path, meeting); got != tc.allowed {
				t.Fatalf("allowed=%v, want %v", got, tc.allowed)
			}
		})
	}
}
