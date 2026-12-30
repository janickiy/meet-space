// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package authapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// TestLoginClientHints проверяет определение браузера и операционной системы по User-Agent.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestLoginClientHints(t *testing.T) {
	for _, test := range []struct{ agent, browser, platform string }{
		{"Mozilla/5.0 (Windows NT 10.0; Win64) Chrome/133.0.0.0 Safari/537.36 Edg/133.0.3.4", "Edge 133.0.3.4", "Windows"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel) Chrome/130.0.1.2 Mobile Safari/537.36", "Chrome 130.0.1.2", "Android 14"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) Version/17.4 Mobile/15E148 Safari/604.1", "Safari 17.4", "iOS 17.4"},
		{"Mozilla/5.0 (iPad; CPU OS 16_3_1 like Mac OS X) CriOS/132.0.3.5 Safari/604.1", "Chrome 132.0.3.5", "iPadOS 16.3.1"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Firefox/137.0", "Firefox 137.0", "macOS 10.15.7"},
		{"Mozilla/5.0 (X11; Linux x86_64) Chrome/130.0.0.0 YaBrowser/24.1.3.4 Safari/537.36", "Яндекс Браузер 24.1.3.4", "Linux"},
		{"Mozilla/5.0 (X11; CrOS x86_64 16151.44.0) Chrome/130.0.0.0 Safari/537.36", "Chrome 130.0.0.0", "ChromeOS 16151.44.0"},
		{"Mozilla/5.0 (Windows NT 10.0) Chrome/64.0.3282.140 Safari/537.36 Edge/17.17134", "Edge 17.17134", "Windows"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_2 like Mac OS X) OPiOS/5.2 Mobile Safari/605.1", "Opera 5.2", "iOS 18.2"},
		{"MeetSpace-Android/0.3.0-beta", "", "Android"},
		{"MeetSpace-Android (Android 16)", "", "Android 16"},
		{"MeetSpace-iOS (iOS 18.4)", "", "iOS 18.4"},
		{"MeetSpace-iOS (iPad; CPU OS 18_4)", "", "iPadOS 18.4"},
		{"MeetSpace-iOS/1.2.3 (iOS 18.4)", "", "iOS 18.4"},
		{"MeetSpace-iOS/1.2.3", "", "iOS"},
		{"unknown custom device secret", "", ""},
		{"Chrome/13.5-injected-text", "Chrome 13.5", ""},
	} {
		if got := loginBrowser(test.agent); got != test.browser {
			t.Errorf("%s: browser = %q, want %q", test.agent, got, test.browser)
		}
		if got := loginPlatform(test.agent); got != test.platform {
			t.Errorf("%s: platform = %q, want %q", test.agent, got, test.platform)
		}
	}
}

type ldapLoginClientStub struct {
	Service
	client *users.LoginClient
}

// LDAPLogin сохраняет сведения о клиенте, переданные через контекст входа по LDAP.
//
// @Parameters:
//   - ctx: Контекст с данными устройства.
//   - arg2: Данные для входа в каталог.
func (s *ldapLoginClientStub) LDAPLogin(ctx context.Context, _ users.LDAPLoginRequest) (users.LoginResponse, error) {
	s.client = users.LoginClientFromContext(ctx)
	return users.LoginResponse{}, nil
}

// TestLDAPLoginClientIgnoresUntrustedForwarding проверяет обработку заголовков прокси при входе
// через LDAP с недоверенного адреса.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestLDAPLoginClientIgnoresUntrustedForwarding(t *testing.T) {
	svc := &ldapLoginClientStub{}
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	router.POST("/", NewHandler(svc).LDAPLogin)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"login":"test","password":"synthetic"}`))
	req.RemoteAddr = "192.0.2.10:4321"
	req.Header.Set("X-Forwarded-For", "192.0.2.99")
	req.Header.Set("User-Agent", "Firefox/123.0 private-text")
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK || svc.client == nil || svc.client.IP != "192.0.2.10" || svc.client.Browser != "Firefox 123.0" {
		t.Fatalf("LDAP client metadata: %d %+v", res.Code, svc.client)
	}
}
