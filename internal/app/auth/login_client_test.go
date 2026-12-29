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

func TestLoginClientHints(t *testing.T) {
	for _, test := range []struct{ agent, browser, platform string }{
		{"Mozilla/5.0 (Windows NT 10.0; Win64) Chrome/133.0.0.0 Safari/537.36 Edg/133.0.3.4", "Edge 133.0.3.4", "Windows"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel) Chrome/130.0.1.2 Mobile Safari/537.36", "Chrome 130.0.1.2", "Android 14"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) Version/17.4 Mobile/15E148 Safari/604.1", "Safari 17.4", "iOS 17.4"},
		{"Mozilla/5.0 (iPad; CPU OS 16_3_1 like Mac OS X) CriOS/132.0.3.5 Safari/604.1", "Chrome 132.0.3.5", "iPadOS 16.3.1"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Firefox/137.0", "Firefox 137.0", "macOS 10.15.7"},
		{"Mozilla/5.0 (X11; Linux x86_64) Chrome/130.0.0.0 YaBrowser/24.1.3.4 Safari/537.36", "Яндекс Браузер 24.1.3.4", "Linux"},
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

func (s *ldapLoginClientStub) LDAPLogin(ctx context.Context, _ users.LDAPLoginRequest) (users.LoginResponse, error) {
	s.client = users.LoginClientFromContext(ctx)
	return users.LoginResponse{}, nil
}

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
