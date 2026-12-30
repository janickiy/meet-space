// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	authapp "github.com/janickiy/meet-space/internal/app/auth"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	conferencesapp "github.com/janickiy/meet-space/internal/app/conferences"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/users"
	httptransport "github.com/janickiy/meet-space/internal/transport/http"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// TestAuditE2EEDeviceLoginHTTP проверяет передачу сведений о клиенте и подтверждение
// устройства для каждого HTTP-входа.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EEDeviceLoginHTTP(t *testing.T) {
	ctx := context.Background()
	f := newQRFixture(t)
	user := f.actor.account
	repo := NewPersonalRepository(f.db)
	sessions := NewAuthSessionRepository(f.db)
	router := gin.New()
	if err := router.SetTrustedProxies([]string{"192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	auth := httpmiddleware.Authenticate(f.svc)
	httptransport.RegisterPlatformRoutes(router, authapp.NewHandler(f.svc).WithSessionCookies(qrOrigin, true), conferencesapp.NewHandler(nil), auth)
	httptransport.RegisterPersonalRoutes(router, &personalapp.Handler{Repo: repo}, chatapp.NewHandler(nil).ForConversations(), auth, nil)

	var sessionCookie string

	// request выполняет запрос к API, сверяет статус и сохраняет cookie сессии из ответа.
	//
	// @Parameters:
	//   - path: Путь после префикса /api/v1.
	//   - token: Токен доступа или пустая строка для запроса без токена.
	//   - ip: IP-адрес клиента для имитации запроса Android через прокси.
	//   - body: Данные POST-запроса или nil для GET.
	//   - status: Ожидаемый код HTTP.
	//   - out: Указатель для разбора JSON-ответа или nil.
	request := func(path, token, ip string, body any, status int, out any) {
		t.Helper()
		method := http.MethodGet
		var data bytes.Buffer
		if body != nil {
			method = http.MethodPost
			if err := json.NewEncoder(&data).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, qrOrigin+"/api/v1"+path, &data)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", qrOrigin)
		req.RemoteAddr = "192.0.2.1:1024"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if ip != "" {
			req.Header.Set("X-Forwarded-For", "192.0.2.99, "+ip)
			req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 15) Chrome/133.0.0.0 Mobile Safari/537.36")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s returned %d, want %d", path, w.Code, status)
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == authapp.SessionCookieName {
				sessionCookie = cookie.Value
			}
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	const devices = "/e2ee/devices"

	// list запрашивает список собственных устройств пользователя.
	//
	// @Parameters:
	//   - token: Токен доступа пользователя.
	list := func(token string) personal.OwnDeviceDirectory {
		t.Helper()
		var out personal.OwnDeviceDirectory
		request(devices, token, "", nil, 200, &out)
		return out
	}

	// login выполняет вход и возвращает токен доступа вместе с соответствующей сессией в базе.
	//
	// @Parameters:
	//   - ip: IP-адрес клиента для заголовка X-Forwarded-For.
	login := func(ip string) (string, users.AuthSession) {
		t.Helper()
		var out users.LoginResponse
		request("/auth/login", "", ip, users.LoginRequest{Email: user + "@example.invalid", Password: "synthetic-password"}, 200, &out)
		_, _, sid, _, err := f.svc.VerifyAuthorization(ctx, out.AccessToken)
		if err != nil {
			t.Fatal(err)
		}
		session, err := sessions.GetByID(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		return out.AccessToken, session
	}

	// sign подписывает запрос подтверждения входа ключом тестового устройства.
	//
	// @Parameters:
	//   - device: Устройство, подтверждающее вход.
	//   - challenge: Одноразовое значение, полученное от сервера.
	sign := func(device testEncryptionDevice, challenge string) gin.H {
		text := strings.Join([]string{"meetspace/device-login/v1", user, device.deviceID, challenge}, "\n")
		return gin.H{"signature": ed25519.Sign(device.signer, []byte(text))}
	}
	if old := list(f.login.AccessToken); old.LoginChallenge != "" || old.Devices[0].LastLoginAt != nil {
		t.Fatal("login data invented for a session without client information")
	}
	previousToken, _ := login("198.51.100.5")
	token, session := login("2001:db8::23")
	challenge := list(token).LoginChallenge
	previous := list(previousToken).LoginChallenge
	if challenge == "" || previous == "" || challenge == previous || challenge == session.ID {
		t.Fatal("expected a separate challenge per login")
	}
	path := devices + "/" + f.actor.deviceID + "/login"
	request(path, token, "", sign(f.actor, previous), 403, nil)
	if list(token).LoginChallenge != challenge {
		t.Fatal("an invalid proof consumed the pending login")
	}
	var fresh personal.OwnDeviceDirectory
	request(path, token, "", sign(f.actor, challenge), 200, &fresh)

	// check проверяет сохранение исходных данных входа устройства и отсутствие повторного запроса
	// подтверждения.
	//
	// @Parameters:
	//   - out: Список устройств после подтверждения входа.
	check := func(out personal.OwnDeviceDirectory) {
		t.Helper()
		d := out.Devices[0]
		if out.LoginChallenge != "" || d.LastLoginIP != "2001:db8::23" || d.LastLoginAt == nil || !d.LastLoginAt.Equal(session.CreatedAt) ||
			d.Platform != "Android 15" || d.Browser != "Chrome 133.0.0.0" {
			t.Fatalf("expected original sign-in data, got %+v", d)
		}
	}
	check(fresh)
	request(path, token, "", sign(f.actor, challenge), 200, nil)
	second := newEncryptionDevice(t, f.db, user, f.actor.root)
	request(devices+"/"+second.deviceID+"/login", token, "", sign(second, challenge), 200, nil)
	if list(token).Devices[1].LastLoginAt != nil {
		t.Fatal("one login attributed to two devices")
	}
	request(path, previousToken, "", sign(f.actor, previous), 200, nil)
	refreshed, err := f.svc.Refresh(ctx, sessionCookie)
	if err != nil {
		t.Fatal(err)
	}
	check(list(refreshed.AccessToken))
	var cleared bool
	if err := f.db.Raw("SELECT login_ip IS NULL AND login_browser IS NULL AND login_platform IS NULL FROM auth_sessions WHERE id=?", session.ID).Row().Scan(&cleared); err != nil || !cleared {
		t.Fatalf("session retained client details after attribution: %v", err)
	}
	peer := reactionAccount(t, f.db)
	direct, _, err := repo.GetOrCreate(ctx, user, peer)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := repo.EncryptionDirectory(ctx, peer, direct.ID)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := json.Marshal(directory)
	if err != nil || !bytes.Contains(shared, []byte(f.actor.deviceID)) {
		t.Fatal("missing device in peer directory", err)
	}
	for _, private := range []string{"lastLogin", "2001:db8", "browser", "platform", "loginChallenge"} {
		if bytes.Contains(shared, []byte(private)) {
			t.Fatalf("peer directory exposed %q", private)
		}
	}
	_, unlinked := login("198.51.100.6")
	if err = sessions.RevokeByID(ctx, unlinked.ID, user); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Raw("SELECT login_ip IS NULL FROM auth_sessions WHERE id=?", unlinked.ID).Row().Scan(&cleared); err != nil || !cleared {
		t.Fatalf("session retained unclaimed login after logout: %v", err)
	}
	revoke := ed25519.Sign(f.actor.root, []byte("meetspace/revoke/v1\n"+user+"\n"+f.actor.deviceID))
	if err := repo.RevokeEncryptionDevice(ctx, user, f.actor.deviceID, revoke); err != nil {
		t.Fatal(err)
	}
	request(path, token, "", sign(f.actor, challenge), 403, nil)
	if d := list(token).Devices[0]; d.LastLoginAt != nil || d.LastLoginIP != "" || d.Browser != "" || d.Platform != "" {
		t.Fatal("revoked device retained login data")
	}
}
