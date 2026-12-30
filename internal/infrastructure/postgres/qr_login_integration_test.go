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
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	authapp "github.com/janickiy/meet-space/internal/app/auth"
	conferencesapp "github.com/janickiy/meet-space/internal/app/conferences"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	httptransport "github.com/janickiy/meet-space/internal/transport/http"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	authusecase "github.com/janickiy/meet-space/internal/usecase/auth"
	"gorm.io/gorm"
)

const qrOrigin = "https://chat.example.invalid"

type qrFixture struct {
	db    *gorm.DB
	svc   *authusecase.Service
	actor testEncryptionDevice
	login users.LoginResponse
	sid   string
}

// newQRFixture подготавливает пользователя, тестовую базу и сервисы входа по QR-коду.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func newQRFixture(t *testing.T) qrFixture {
	t.Helper()
	ctx := context.Background()
	db := auditDatabase(t)
	user := reactionAccount(t, db)
	actor := newEncryptionDevice(t, db, user, nil)
	tokens, err := security.NewTokenService("synthetic-audit-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := authusecase.NewService(NewUserRepository(db), auditPasswords{}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithSessions(NewAuthSessionRepository(db))
	login, err := svc.Login(ctx, users.LoginRequest{Email: user + "@example.invalid", Password: "synthetic-password"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, sid, _, err := svc.VerifyAuthorization(ctx, login.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	return qrFixture{db, svc, actor, login, sid}
}

type qrClient struct {
	private ed25519.PrivateKey
	start   users.QRStart
	nonce   string
}

// newQRClient создаёт ключи нового устройства и запрос входа по QR-коду.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func newQRClient(t *testing.T) qrClient {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := qrClient{private: key, start: users.QRStart{ID: uuid.NewString(), PublicKey: pub, Offer: base64.StdEncoding.EncodeToString([]byte("public offer"))}}
	c.start.Signature = c.sign("start").Signature
	return c
}

// sign подписывает запрос для выбранного этапа входа по QR-коду.
//
// @Parameters:
//   - step: Имя этапа протокола.
func (c qrClient) sign(step string) users.QRProof {
	message := strings.Join([]string{"meetspace/qr-" + step + "/v1", qrOrigin, c.start.ID, base64.StdEncoding.EncodeToString(c.start.PublicKey), c.start.Offer}, "\n")
	if step != "start" {
		message += "\n" + c.nonce
	}
	return users.QRProof{ID: c.start.ID, Signature: ed25519.Sign(c.private, []byte(message))}
}

// approve подписывает подтверждение входа по QR-коду от доверенного устройства.
//
// @Parameters:
//   - d: Устройство, разрешающее вход.
func (c qrClient) approve(d testEncryptionDevice) users.QRApproval {
	data := base64.StdEncoding.EncodeToString([]byte("sealed approval"))
	body := strings.Join([]string{qrOrigin, c.start.ID, d.account, d.deviceID, base64.StdEncoding.EncodeToString(c.start.PublicKey), c.start.Offer, c.nonce, data}, "\n")
	return users.QRApproval{ID: c.start.ID, QRPair: users.QRPair{DeviceID: d.deviceID, Data: data,
		Signature:     ed25519.Sign(d.signer, []byte("meetspace/qr-approve/v1\n"+body)),
		RootSignature: ed25519.Sign(d.root, []byte("meetspace/qr-authorize/v1\n"+body))}}
}

// TestAuditQRSignInHTTP проверяет этапы HTTP-входа по QR-коду, проверку источника и запрет
// кеширования учётных данных.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditQRSignInHTTP(t *testing.T) {
	f := newQRFixture(t)
	router := gin.New()
	httptransport.RegisterPlatformRoutes(router, authapp.NewHandler(f.svc).WithSessionCookies(qrOrigin, true), conferencesapp.NewHandler(nil), httpmiddleware.Authenticate(f.svc))

	// post выполняет один этап входа по QR-коду, имитируя мобильный клиент при завершении.
	//
	// @Parameters:
	//   - step: Название этапа входа.
	//   - origin: Значение заголовка Origin.
	//   - token: Токен доступа или пустая строка для запроса без токена.
	//   - body: Данные этапа для сериализации в JSON.
	post := func(step, origin, token string, body any) *httptest.ResponseRecorder {
		payload, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, qrOrigin+"/api/v1/auth/qr/"+step, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		if step == "finish" {
			req.RemoteAddr = "192.0.2.12:10000"
			req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 14) Chrome/133.0.1.2")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// check выполняет этап входа по QR-коду и сверяет статус и правила кеширования ответа.
	//
	// @Parameters:
	//   - step: Название этапа входа.
	//   - token: Токен доступа или пустая строка для запроса без токена.
	//   - body: Данные этапа для сериализации в JSON.
	//   - expected: Ожидаемый код HTTP.
	check := func(step, token string, body any, expected int) *httptest.ResponseRecorder {
		t.Helper()
		w := post(step, qrOrigin, token, body)
		if w.Code != expected {
			t.Fatalf("%s: expected %d, got %d", step, expected, w.Code)
		}
		if expected != 401 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable credential response")
		}
		return w
	}
	c := newQRClient(t)
	if post("start", "https://foreign.invalid", "", c.start).Code != http.StatusForbidden {
		t.Fatal("cross-origin start accepted")
	}
	w := check("start", "", c.start, 201)
	var challenge users.QRRequest
	if err := json.Unmarshal(w.Body.Bytes(), &challenge); err != nil || !users.ValidQRID(challenge.Nonce) {
		t.Fatal("no challenge")
	}
	c.nonce = challenge.Nonce
	check("start", "", c.start, 409)
	id := gin.H{"id": c.start.ID}
	check("request", "", id, 401)
	check("approve", "", c.approve(f.actor), 401)
	w = check("request", f.login.AccessToken, id, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &challenge); err != nil || challenge.Nonce != c.nonce || challenge.ID != c.start.ID || challenge.Verify(qrOrigin) != nil {
		t.Fatal("wrong public request")
	}
	for _, step := range []string{"preview", "finish"} {
		w = check(step, "", c.sign(step), 202)
		if w.Body.String() != `{"pending":true}` || len(w.Result().Cookies()) != 0 {
			t.Fatal("unapproved request disclosed account or started a session")
		}
	}
	check("approve", f.login.AccessToken, c.approve(newEncryptionDevice(t, f.db, reactionAccount(t, f.db), nil)), 403)
	bad := c.approve(f.actor)
	bad.RootSignature[0] ^= 1
	check("approve", f.login.AccessToken, bad, 403)
	ok := c.approve(f.actor)
	check("approve", f.login.AccessToken, ok, 204)
	check("approve", f.login.AccessToken, ok, 409)
	check("request", f.login.AccessToken, id, 404)
	check("finish", "", c.sign("preview"), 403)
	check("preview", "", c.sign("finish"), 403)
	w = check("preview", "", c.sign("preview"), 200)
	var preview users.QRPreview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || preview.UserID != f.actor.account || preview.Pair.Data != ok.Data || len(w.Result().Cookies()) != 0 || strings.Contains(w.Body.String(), "accessToken") {
		t.Fatal("invalid preview")
	}
	if post("finish", "https://foreign.invalid", "", c.sign("finish")).Code != 403 {
		t.Fatal("cross-origin finish accepted")
	}
	out := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { out <- post("finish", qrOrigin, "", c.sign("finish")) }()
	}
	done, denied := <-out, <-out
	if done.Code != 200 {
		done, denied = denied, done
	}
	if done.Code != 200 || denied.Code != 404 || len(denied.Result().Cookies()) != 0 {
		t.Fatalf("concurrent finish returned %d and %d", done.Code, denied.Code)
	}
	var result users.QRLoginResponse
	if err := json.Unmarshal(done.Body.Bytes(), &result); err != nil || result.User.ID != f.actor.account || result.Pair.Data != ok.Data || result.Status != "success" {
		t.Fatal("wrong login")
	}
	var cookie *http.Cookie
	for _, item := range done.Result().Cookies() {
		if item.Name == authapp.SessionCookieName {
			cookie = item
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.Value == "" || cookie.Value == f.login.SessionToken || strings.Contains(done.Body.String(), cookie.Value) {
		t.Fatal("new credential missing, exposed or reused")
	}
	ctx := context.Background()
	user, _, sid, _, err := f.svc.VerifyAuthorization(ctx, result.AccessToken)
	if err != nil || user != f.actor.account || sid == f.sid || sid == "" {
		t.Fatal("invalid session")
	}
	session, err := NewAuthSessionRepository(f.db).GetByID(ctx, sid)
	if err != nil || session.Client == nil || session.Client.IP != "192.0.2.12" ||
		session.Client.Browser != "Chrome 133.0.1.2" || session.Client.Platform != "Android 14" {
		t.Fatalf("expected the QR recipient's login client, got %+v: %v", session.Client, err)
	}
	if err := f.svc.Logout(ctx, f.login.SessionToken, f.login.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Refresh(ctx, cookie.Value); err != nil {
		t.Fatal("independent refresh failed", err)
	}
	check("finish", "", c.sign("finish"), 404)
	w = check("start", "", c.start, 201)
	if err := json.Unmarshal(w.Body.Bytes(), &challenge); err != nil || c.nonce == challenge.Nonce {
		t.Fatal("nonce reused")
	}
	check("approve", result.AccessToken, ok, 403)
	check("finish", "", c.sign("finish"), 403)
}

// approved проводит тестовый запрос входа по QR-коду до подтверждения доверенным устройством.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func (f qrFixture) approved(t *testing.T) qrClient {
	t.Helper()
	ctx := context.Background()
	c := newQRClient(t)
	var err error
	c.nonce, err = f.svc.StartQR(ctx, qrOrigin, c.start)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.svc.ApproveQR(ctx, qrOrigin, f.actor.account, f.sid, c.approve(f.actor)); err != nil {
		t.Fatal(err)
	}
	return c
}

// TestAuditQRExpiredAndRevoked проверяет отказ по истёкшим и отозванным запросам входа по QR-коду.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditQRExpiredAndRevoked(t *testing.T) {
	f := newQRFixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ name, change, revert string }{
		{"expiry", "UPDATE auth_qr_requests SET expires_at=now()", ""},
		{"wrong auth mode", `UPDATE platform_settings SET values=values||'{"ldapEnabled":true}'`, `UPDATE platform_settings SET values=values||'{"ldapEnabled":false}'`},
		{"blocked", "UPDATE users SET is_blocked=true", "UPDATE users SET is_blocked=false"},
		{"stale session", "UPDATE users SET auth_invalid_before=clock_timestamp()", "UPDATE users SET auth_invalid_before=NULL"},
		{"logout", "UPDATE auth_sessions SET revoked_at=now()", "UPDATE auth_sessions SET revoked_at=NULL"},
		{"removed device", "UPDATE e2ee_devices SET revoked_at=now()", "UPDATE e2ee_devices SET revoked_at=NULL"},
		{"changed root", "UPDATE e2ee_identities SET root_key=decode(repeat('00',32),'hex')", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := f.approved(t)
			if err := f.db.Exec(tc.change).Error; err != nil {
				t.Fatal(err)
			}
			for _, step := range []string{"preview", "finish"} {
				if preview, login, err := f.svc.ProveQR(ctx, qrOrigin, c.sign(step), step == "finish"); (!errors.Is(err, apperrors.ErrForbidden) && !errors.Is(err, apperrors.ErrNotFound)) || preview != nil || login != nil {
					t.Fatalf("stale authorization %s: %v", step, err)
				}
			}
			if tc.revert != "" {
				if err := f.db.Exec(tc.revert).Error; err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	if err := NewAuthSessionRepository(f.db).PruneExpiredRevocations(ctx); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := f.db.Table("auth_qr_requests").Where("expires_at<=now()").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("expired rows not cleaned")
	}
}

type qrLDAP struct {
	revision     int64
	enabled      bool
	calls        int
	duringLookup func()
}

// Enabled имитирует включённый режим LDAP для входа по QR-коду.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (p *qrLDAP) Enabled(context.Context) (bool, error) { return true, nil }

// Authenticate прерывает тест при неожиданной попытке входа по паролю LDAP.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Логин пользователя.
//   - arg3: Пароль пользователя.
func (p *qrLDAP) Authenticate(context.Context, string, string) (users.User, error) {
	panic("unexpected LDAP password login")
}

// RecheckQRAccount моделирует повторную проверку учётной записи в каталоге при входе по QR-коду.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - email: Адрес почты пользователя.
//   - id: Идентификатор записи LDAP.
func (p *qrLDAP) RecheckQRAccount(_ context.Context, email, id string) (int64, error) {
	p.calls++
	if p.duringLookup != nil {
		p.duringLookup()
	}
	if !p.enabled || !strings.HasSuffix(email, "@example.invalid") || id != "stable-employee" {
		return 0, apperrors.ErrForbidden
	}
	return p.revision, nil
}

// TestAuditQRLDAP проверяет актуальность прав пользователя LDAP и версии настроек
// на этапах входа по QR-коду.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditQRLDAP(t *testing.T) {
	f := newQRFixture(t)
	ctx := context.Background()
	for _, sql := range []string{
		`UPDATE platform_settings SET values=values||'{"ldapEnabled":true}' WHERE singleton`,
		`UPDATE users SET auth_source='ldap',password_hash=''`,
		`INSERT INTO ldap_identities(external_id,user_id,login) SELECT 'stable-employee',id,'employee' FROM users`,
	} {
		if err := f.db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	p := &qrLDAP{enabled: true}
	if err := f.db.Raw("SELECT revision FROM platform_settings WHERE singleton").Row().Scan(&p.revision); err != nil {
		t.Fatal(err)
	}
	f.svc.WithLDAP(p)
	c := f.approved(t)
	if preview, _, err := f.svc.ProveQR(ctx, qrOrigin, c.sign("preview"), false); err != nil || preview == nil || p.calls != 1 {
		t.Fatalf("preview did not recheck LDAP: %v", err)
	}
	p.enabled = false
	if _, login, err := f.svc.ProveQR(ctx, qrOrigin, c.sign("finish"), true); !errors.Is(err, apperrors.ErrForbidden) || login != nil {
		t.Fatalf("directory restriction bypassed: %v", err)
	}
	p.enabled = true
	p.revision++
	if _, _, err := f.svc.ProveQR(ctx, qrOrigin, c.sign("finish"), true); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("stale LDAP revision accepted: %v", err)
	}
	p.revision--
	if _, login, err := f.svc.ProveQR(ctx, qrOrigin, c.sign("finish"), true); err != nil || login == nil || login.User.AuthSource != "ldap" || p.calls != 4 {
		t.Fatalf("LDAP login failed: %v", err)
	}
	c = f.approved(t)
	p.duringLookup = func() {
		if err := f.db.Exec("UPDATE auth_qr_requests SET expires_at=now() WHERE id=?", c.start.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	if preview, _, err := f.svc.ProveQR(ctx, qrOrigin, c.sign("preview"), false); !errors.Is(err, apperrors.ErrNotFound) || preview != nil {
		t.Fatalf("approval expired during LDAP lookup: %v", err)
	}

}
