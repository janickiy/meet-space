// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/config"
)

// TestQRRateBudgets проверяет лимиты запросов по IP для разных этапов входа по QR-коду.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestQRRateBudgets(t *testing.T) {
	const prefix = "/api/v1/auth/qr/"
	for _, test := range []struct{ login, want int }{{0, 10}, {1, 1}, {25, 10}} {
		cfg := rateLimitConfig(config.Config{RateLimitEnabled: true, RateLimit: config.RateLimitConfig{AuthLoginIPRPM: test.login}})
		remaining := map[string]int{"start": test.want, "request": 240, "approve": test.want, "preview": 240, "finish": test.want}
		scopes := map[string]bool{}
		for _, rule := range cfg.Rules {
			action, ok := strings.CutPrefix(rule.Path, prefix)
			if !ok {
				continue
			}
			if !cfg.Enabled || rule.Method != "POST" || rule.Limit != remaining[action] || rule.Key == nil || rule.Window != time.Minute || rule.Scope == "" || scopes[rule.Scope] {
				t.Fatalf("invalid QR budget for %s", action)
			}
			scopes[rule.Scope] = true
			delete(remaining, action)
		}
		if len(remaining) != 0 {
			t.Fatalf("unlimited QR routes %v", remaining)
		}
	}
}
