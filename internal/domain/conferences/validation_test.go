// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package conferences

import (
	"errors"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

// TestScheduleYearMustFitRFC3339AfterUTCConversion проверяет допустимость года по RFC 3339
// после перевода расписания в UTC.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestScheduleYearMustFitRFC3339AfterUTCConversion(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		at    string
		valid bool
	}{
		{"9999-12-31T23:59:59+01:00", true},
		{"9999-12-31T23:59:59-01:00", false},
	} {
		at, err := time.Parse(time.RFC3339, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		err = ValidateSchedule(&at, nil, now)
		if (tc.valid && err != nil) || (!tc.valid && !errors.Is(err, apperrors.ErrInvalidInput)) {
			t.Errorf("ValidateSchedule(%s) = %v, UTC year = %d", tc.at, err, at.UTC().Year())
		}
	}
}

// TestNormalizeTitleRejectsNUL проверяет отклонение заголовка конференции с нулевым символом.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestNormalizeTitleRejectsNUL(t *testing.T) {
	if _, err := NormalizeTitle("Раз\x00два"); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatalf("title with NUL: got %v, expected validation error", err)
	}
}
