// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/janickiy/meet-space/internal/domain/integrations"
	"github.com/janickiy/meet-space/internal/domain/jobs"
	"github.com/janickiy/meet-space/internal/domain/settings"
)

type mailSettingsFixture struct {
	values settings.Values
	smtp   settings.SMTPConfig
	err    error
}

// Snapshot возвращает тестовые настройки почты или заданную ошибку.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (p *mailSettingsFixture) Snapshot(context.Context) (settings.Values, error) {
	return p.values, p.err
}

// SMTP возвращает параметры тестового SMTP-сервера или заданную ошибку.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (p *mailSettingsFixture) SMTP(context.Context) (settings.SMTPConfig, error) {
	return p.smtp, p.err
}

type mailFallbackFixture struct{ calls int }

// Send подсчитывает вызовы резервного почтового провайдера.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Тестовое письмо.
func (p *mailFallbackFixture) Send(context.Context, integrations.EmailMessage) error {
	p.calls++
	return nil
}

// TestSettingsEmailModeAndDisableApplyWithoutRestart проверяет смену режима отправки и
// отключение почты без перезапуска.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSettingsEmailModeAndDisableApplyWithoutRestart(t *testing.T) {
	ctx := context.Background()
	settings := &mailSettingsFixture{}
	fallback := &mailFallbackFixture{}
	provider := settingsEmail{settings: settings, fallback: fallback, fallbackMode: "smtp"}
	if mode, err := provider.Mode(ctx); err != nil || mode != "noop" {
		t.Fatal(mode, err)
	}
	if err := provider.Send(ctx, integrations.EmailMessage{}); !errors.Is(err, jobs.ErrSkip) || fallback.calls != 0 {
		t.Fatal("disabled SMTP still sends", err)
	}
	settings.values.SMTPEnabled = true
	if mode, err := provider.Mode(ctx); err != nil || mode != "smtp" {
		t.Fatal("runtime enabling not reflected", mode, err)
	}
	settings.values.SMTPEnabled = false
	if mode, err := provider.Mode(ctx); err != nil || mode != "noop" {
		t.Fatal("runtime disabling not reflected", mode, err)
	}
	settings.err = errors.New("synthetic database unavailable")
	if _, err := provider.Mode(ctx); err == nil {
		t.Fatal("settings failure hidden")
	}
	if err := provider.Send(ctx, integrations.EmailMessage{}); err == nil {
		t.Fatal("send ignores settings failure")
	}
}

// TestSettingsEmailKeepsExistingHTTPProvider проверяет сохранение действующего
// HTTP-провайдера отправки писем.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSettingsEmailKeepsExistingHTTPProvider(t *testing.T) {
	fallback := &mailFallbackFixture{}
	provider := settingsEmail{settings: &mailSettingsFixture{}, fallback: fallback, fallbackMode: "http"}
	if mode, err := provider.Mode(context.Background()); err != nil || mode != "http" {
		t.Fatal(mode, err)
	}
	if err := provider.Send(context.Background(), integrations.EmailMessage{}); err != nil || fallback.calls != 1 {
		t.Fatal(err)
	}
}
