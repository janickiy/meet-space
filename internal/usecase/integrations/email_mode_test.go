// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package integrations

import (
	"context"
	"errors"
	"testing"

	d "github.com/janickiy/meet-space/internal/domain/integrations"
)

type dynamicMailFixture struct {
	mode string
	err  error
}

// Mode возвращает заданный режим почтового провайдера и результат его чтения.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (p *dynamicMailFixture) Mode(context.Context) (string, error) { return p.mode, p.err }

// Send имитирует успешную отправку через почтовый провайдер.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Письмо для отправки.
func (p *dynamicMailFixture) Send(context.Context, d.EmailMessage) error { return nil }

// TestEmailCapabilitiesFollowRuntimeMode проверяет изменение доступности почтовых функций вместе
// с текущим режимом отправки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEmailCapabilitiesFollowRuntimeMode(t *testing.T) {
	provider := &dynamicMailFixture{mode: "noop"}
	service := Service{adapters: d.Providers{Email: provider, Capabilities: d.Capabilities{Email: "noop"}}}
	if enabled, err := service.emailEnabled(context.Background()); err != nil || enabled {
		t.Fatal(enabled, err)
	}
	provider.mode = "smtp"
	if enabled, err := service.emailEnabled(context.Background()); err != nil || !enabled {
		t.Fatal(enabled, err)
	}
	if service.Capabilities().Email != "smtp" {
		t.Fatal("capabilities stale after SMTP enable")
	}
	provider.err = errors.New("synthetic unavailable")
	if _, err := service.emailEnabled(context.Background()); err == nil {
		t.Fatal("failed settings treated as success")
	}
}
