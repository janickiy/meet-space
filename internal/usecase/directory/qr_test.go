// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package directory

import (
	"context"
	"errors"
	"testing"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	domain "github.com/janickiy/meet-space/internal/domain/directory"
)

type qrLookupStub struct {
	clientStub
	entry domain.Entry
}

// LookupAllowed имитирует поиск разрешённой записи LDAP по адресу почты.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Настройки подключения к каталогу.
//   - arg3: Адрес проверяемого аккаунта.
func (s *qrLookupStub) LookupAllowed(_ context.Context, _ domain.Config, _ string) (domain.Entry, error) {
	return s.entry, s.err
}

// TestRecheckQRAccount проверяет учёт актуального состояния аккаунта LDAP при входе по QR-коду.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecheckQRAccount(t *testing.T) {
	for _, test := range []struct {
		name          string
		disabled      bool
		entry         domain.Entry
		failure, want error
	}{
		{"member", false, domain.Entry{ExternalID: "immutable", Email: "Employee@example.invalid"}, nil, nil},
		{"different external ID", false, domain.Entry{ExternalID: "replacement", Email: "employee@example.invalid"}, nil, apperrors.ErrForbidden},
		{"different email", false, domain.Entry{ExternalID: "immutable", Email: "other@example.invalid"}, nil, apperrors.ErrForbidden},
		{"disabled user", false, domain.Entry{ExternalID: "immutable", Email: "employee@example.invalid", Disabled: true}, nil, apperrors.ErrForbidden},
		{"LDAP disabled", true, domain.Entry{}, nil, apperrors.ErrForbidden},
		{"no longer in group", false, domain.Entry{}, domain.ErrNotAllowed, apperrors.ErrForbidden},
		{"unavailable", false, domain.Entry{}, domain.ErrUnavailable, apperrors.ErrUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			probe := &qrLookupStub{entry: test.entry, clientStub: clientStub{err: test.failure}}
			s := New(settingsStub{config: domain.Config{Enabled: !test.disabled, Revision: 7, TimeoutSeconds: 3}}, probe, nil, nil)
			revision, err := s.RecheckQRAccount(context.Background(), "employee@example.invalid", "immutable")
			if !errors.Is(err, test.want) || err == nil && revision != 7 || err != nil && revision != 0 || probe.called {
				t.Fatalf("unexpected directory outcome revision=%d err=%v", revision, err)
			}
		})
	}
}
