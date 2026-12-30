// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/config"
	domain "github.com/janickiy/meet-space/internal/domain/admin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	adminusecase "github.com/janickiy/meet-space/internal/usecase/admin"
)

type adminRoutePasswords struct{}

// Hash формирует тестовый хеш пароля администратора.
//
// @Parameters:
//   - v: Пароль для хеширования.
func (adminRoutePasswords) Hash(v string) (string, error) { return "hash:" + v, nil }

// Verify сравнивает пароль администратора с тестовым хешем.
//
// @Parameters:
//   - v: Пароль для проверки.
//   - h: Хеш для сравнения.
func (adminRoutePasswords) Verify(v, h string) (bool, error) { return h == "hash:"+v, nil }

type adminRouteRepo struct {
	domain.Repository
	account domain.Administrator
	session domain.Session
	revoked bool
}

type adminDeadlineRepo struct {
	domain.Repository
	observed context.Context
}

// Authenticate сохраняет контекст запроса и имитирует отказ в авторизации.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - arg2: Хеш токена сессии.
func (r *adminDeadlineRepo) Authenticate(ctx context.Context, _ string) (domain.Administrator, error) {
	r.observed = ctx
	return domain.Administrator{}, apperrors.ErrUnauthorized
}

// TestAdminRequestContextHasBoundedLifetime проверяет ограничение времени жизни контекста и его
// отмену после ответа администратора.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAdminRequestContextHasBoundedLifetime(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &adminDeadlineRepo{}
	service, err := adminusecase.NewService(repo, adminRoutePasswords{})
	if err != nil {
		t.Fatal(err)
	}
	router, err := NewAdminRouter(service, config.AdminConfig{Enabled: true, PublicURL: "https://meet.example:8081"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, parentLimit := range []time.Duration{time.Hour, time.Second} {
		ctx, cancel := context.WithTimeout(context.Background(), parentLimit)
		before := time.Now()
		req := httptest.NewRequest("GET", domain.CookiePath+"/auth/me", nil).WithContext(ctx)
		req.AddCookie(&http.Cookie{Name: domain.CookieName, Value: strings.Repeat("A", 43)})
		router.ServeHTTP(httptest.NewRecorder(), req)
		deadline, bounded := repo.observed.Deadline()
		if !bounded || deadline.After(before.Add(26*time.Second)) || deadline.After(before.Add(parentLimit)) {
			cancel()
			t.Fatal("repository request context has no bounded deadline or extends its parent")
		}
		select {
		case <-repo.observed.Done():
		default:
			cancel()
			t.Fatal("request context retained after handler return")
		}
		cancel()
	}
}

// LoginAllowed имитирует разрешение попытки входа администратора.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: IP-адрес клиента.
//   - arg3: Имя администратора.
func (r *adminRouteRepo) LoginAllowed(context.Context, string, string) (bool, error) {
	return true, nil
}

// ByUsername ищет тестового администратора по имени.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - v: Имя для входа.
func (r *adminRouteRepo) ByUsername(_ context.Context, v string) (domain.Administrator, error) {
	if v == r.account.Username {
		return r.account, nil
	}
	return domain.Administrator{}, apperrors.ErrNotFound
}

// Audit имитирует успешную запись действия администратора в журнал.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Сведения о действии администратора.
func (r *adminRouteRepo) Audit(context.Context, domain.AuditInput) error { return nil }

// CreateSession запоминает сессию администратора и сбрасывает признак отзыва.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - s: Создаваемая сессия.
//   - arg3: Ожидаемый хеш пароля.
//   - arg4: Событие аудита входа.
func (r *adminRouteRepo) CreateSession(_ context.Context, s domain.Session, _ string, _ domain.AuditInput) error {
	r.session = s
	r.revoked = false
	return nil
}

// Authenticate проверяет хеш токена, статус аккаунта и отзыв тестовой сессии.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - h: Хеш токена сессии.
func (r *adminRouteRepo) Authenticate(_ context.Context, h string) (domain.Administrator, error) {
	if r.session.TokenHash == h && !r.revoked && r.account.Status == "active" {
		return r.account, nil
	}
	return domain.Administrator{}, apperrors.ErrUnauthorized
}

// RevokeSession отмечает тестовую сессию администратора отозванной.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Хеш токена сессии.
//   - arg3: Событие аудита выхода.
func (r *adminRouteRepo) RevokeSession(context.Context, string, domain.AuditInput) error {
	r.revoked = true
	return nil
}

// TestAdminHTTPBoundary проверяет изоляцию административных HTTP-маршрутов,
// источников запроса и cookie сессий.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAdminHTTPBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &adminRouteRepo{account: domain.Administrator{ID: "00000000-0000-4000-8000-000000000001", Username: "admin", PasswordHash: "hash:password12345", Status: "active"}}
	service, err := adminusecase.NewService(repo, adminRoutePasswords{})
	if err != nil {
		t.Fatal(err)
	}
	router, err := NewAdminRouter(service, config.AdminConfig{Enabled: true, PublicURL: "https://meet.example:8081"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// request отправляет запрос к административному API с заданными заголовками и cookie.
	//
	// @Parameters:
	//   - method: Метод HTTP.
	//   - path: Путь запроса.
	//   - body: Тело запроса.
	//   - origin: Значение заголовка Origin или пустая строка.
	//   - csrf: Токен защиты от CSRF или пустая строка.
	//   - cookie: Cookie сессии администратора или nil.
	request := func(method, path, body, origin, csrf string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	login := `{"username":"admin","password":"password12345"}`
	for _, origin := range []string{"", "https://evil.example", "https://meet.example"} {
		if w := request("POST", domain.CookiePath+"/auth/login", login, origin, "", nil); w.Code != 403 {
			t.Fatalf("untrusted origin allowed: %d", w.Code)
		}
	}
	if w := request("POST", domain.CookiePath+"/auth/login", `{"username":"admin@example.com","password":"password12345"}`, "https://meet.example:8081", "", nil); w.Code != 401 {
		t.Fatal("email login accepted", w.Code)
	}
	w := request("POST", domain.CookiePath+"/auth/login", login, "https://meet.example:8081", "", nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing isolated cookie")
	}
	cookie := cookies[0]
	if cookie.Name != domain.CookieName || cookie.Path != domain.CookiePath || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" {
		t.Fatalf("unsafe cookie %+v", cookie)
	}
	if bytes.Contains(w.Body.Bytes(), []byte("password12345")) || bytes.Contains(w.Body.Bytes(), []byte(cookie.Value)) {
		t.Fatal("credentials exposed")
	}
	var result adminusecase.LoginResult
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w = request("GET", domain.CookiePath+"/auth/me", "", "", "", &http.Cookie{Name: "meetspace_session", Value: cookie.Value}); w.Code != 401 {
		t.Fatal("user cookie accepted")
	}
	if w = request("GET", domain.CookiePath+"/auth/me", "", "", "", cookie); w.Code != 200 {
		t.Fatal("admin cookie rejected")
	}
	// Neither the isolated cookie nor its raw value grants a public user identity.
	publicTokens, e := security.NewTokenService("synthetic-public-jwt-signing-secret-long-enough")
	if e != nil {
		t.Fatal(e)
	}
	userJWT, e := publicTokens.Issue("00000000-0000-4000-8000-000000000002")
	if e != nil {
		t.Fatal(e)
	}
	public := gin.New()
	public.GET("/api/v1/auth/me", httpmiddleware.Authenticate(publicTokens), func(c *gin.Context) { c.Status(200) })
	for _, bearer := range []string{"", cookie.Value, userJWT} {
		req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
		req.AddCookie(cookie)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		public.ServeHTTP(rec, req)
		want := 401
		if bearer == userJWT {
			want = 200
		}
		if rec.Code != want {
			t.Fatalf("public identity boundary status=%d want=%d", rec.Code, want)
		}
	}
	req := httptest.NewRequest("GET", domain.CookiePath+"/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+userJWT)
	rejected := httptest.NewRecorder()
	router.ServeHTTP(rejected, req)
	if rejected.Code != 401 {
		t.Fatal("user JWT granted admin identity")
	}
	if w = request("GET", domain.CookiePath+"/auth/me", "", "", "", &http.Cookie{Name: domain.CookieName, Value: userJWT}); w.Code != 401 {
		t.Fatal("user JWT accepted as admin cookie")
	}
	if w = request("POST", domain.CookiePath+"/auth/logout", "{}", "https://meet.example:8081", "forged", cookie); w.Code != 403 {
		t.Fatal("forged csrf accepted")
	}
	if w = request("POST", domain.CookiePath+"/auth/logout", "{}", "https://meet.example:8081", result.CSRFToken, cookie); w.Code != 204 {
		t.Fatal("logout failed", w.Code)
	}
	if w = request("GET", domain.CookiePath+"/auth/me", "", "", "", cookie); w.Code != 401 {
		t.Fatal("revoked cookie accepted")
	}
	disabled, err := NewAdminRouter(service, config.AdminConfig{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	disabled.ServeHTTP(rec, httptest.NewRequest("GET", domain.CookiePath+"/auth/me", nil))
	if rec.Code != 404 {
		t.Fatal("disabled admin accessible")
	}
}

type adminPanicRepo struct{ adminRouteRepo }

// Authenticate вызывает контролируемую панику с закрытым диагностическим сообщением.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Хеш токена сессии.
func (*adminPanicRepo) Authenticate(context.Context, string) (domain.Administrator, error) {
	panic("synthetic-private-diagnostic")
}

// TestAdminRecoveryLogsOnlySafeMetadata проверяет, что после паники административного обработчика
// журнал содержит только безопасные метаданные.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAdminRecoveryLogsOnlySafeMetadata(t *testing.T) {
	originalMode, originalWriter, originalLogger := gin.Mode(), gin.DefaultErrorWriter, slog.Default()
	t.Cleanup(func() {
		gin.SetMode(originalMode)
		gin.DefaultErrorWriter = originalWriter
		slog.SetDefault(originalLogger)
	})
	for _, mode := range []string{gin.ReleaseMode, gin.DebugMode} {
		t.Run(mode, func(t *testing.T) {
			var raw, structured bytes.Buffer
			gin.SetMode(mode)
			gin.DefaultErrorWriter = &raw
			slog.SetDefault(slog.New(slog.NewJSONHandler(&structured, nil)))
			service, err := adminusecase.NewService(&adminPanicRepo{}, adminRoutePasswords{})
			if err != nil {
				t.Fatal(err)
			}
			router, err := NewAdminRouter(service, config.AdminConfig{Enabled: true, PublicURL: "https://meet.example:8081"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			path := domain.CookiePath + "/auth/me"
			const requestID = "00000000-0000-4000-8000-000000000001"
			cookie := strings.Repeat("A", 43)
			req := httptest.NewRequest(http.MethodGet, path+"?note=synthetic-private-query", nil)
			req.AddCookie(&http.Cookie{Name: domain.CookieName, Value: cookie})
			req.Header.Set("X-Request-ID", requestID)
			req.Header.Set("X-CSRF-Token", "synthetic-private-csrf")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusInternalServerError || !strings.Contains(structured.String(), requestID) || !strings.Contains(structured.String(), path) {
				t.Fatal("administrative panic must report a correlated internal error")
			}
			for _, secret := range []string{cookie, "synthetic-private-query", "synthetic-private-csrf", "synthetic-private-diagnostic"} {
				if strings.Contains(raw.String(), secret) || strings.Contains(structured.String(), secret) || strings.Contains(rec.Body.String(), secret) {
					t.Fatal("administrative recovery exposed request or panic data")
				}
			}
		})
	}
}

type adminFailingAuditRepo struct {
	adminRouteRepo
	attempted   bool
	independent bool
}

// Audit фиксирует попытку записи аудита и проверяет отдельный срок выполнения.
//
// @Parameters:
//   - ctx: Контекст записи после ошибки.
//   - arg2: Событие аудита.
func (r *adminFailingAuditRepo) Audit(ctx context.Context, _ domain.AuditInput) error {
	r.attempted = true
	deadline, bounded := ctx.Deadline()
	r.independent = ctx.Err() == nil && bounded && time.Until(deadline) <= time.Second
	<-ctx.Done()
	return ctx.Err()
}

// TestAdminFailureAuditIsBoundedAndPreservesResponse проверяет ограничение времени аудита неудачной
// операции и сохранение исходного HTTP-ответа.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAdminFailureAuditIsBoundedAndPreservesResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	token := strings.Repeat("A", 43)
	repo := &adminFailingAuditRepo{adminRouteRepo: adminRouteRepo{
		account: domain.Administrator{ID: "00000000-0000-4000-8000-000000000001", Username: "operator", Status: "active"},
		session: domain.Session{TokenHash: adminusecase.HashToken(token)},
	}}
	svc, err := adminusecase.NewService(repo, adminRoutePasswords{})
	if err != nil {
		t.Fatal(err)
	}
	router, err := NewAdminRouter(svc, config.AdminConfig{Enabled: true, PublicURL: "https://meet.example:8081"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("PATCH", domain.CookiePath+"/administrators/invalid-id", strings.NewReader(`{"name":"Operator"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://meet.example:8081")
	req.Header.Set("X-CSRF-Token", adminusecase.CSRFToken(token))
	req.AddCookie(&http.Cookie{Name: domain.CookieName, Value: token})
	rec := httptest.NewRecorder()
	start := time.Now()
	router.ServeHTTP(rec, req)
	if rec.Code != 400 || !repo.attempted || !repo.independent || time.Since(start) > 2*time.Second {
		t.Fatalf("failure audit changed response, inherited cancellation or exceeded deadline: status=%d attempted=%v independent=%v", rec.Code, repo.attempted, repo.independent)
	}
}

// SetUserStatus возвращает тестовое представление пользователя с запрошенным статусом.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - id: Идентификатор пользователя.
//   - status: Новый статус аккаунта.
//   - arg4: Событие аудита изменения.
func (r *adminRouteRepo) SetUserStatus(_ context.Context, id, status string, _ domain.AuditInput) (domain.UserView, error) {
	return domain.UserView{ID: id, Status: status}, nil
}

// TestAdminBlockDisconnectsCanonicalUserID проверяет отключение заблокированного пользователя по
// каноническому идентификатору.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAdminBlockDisconnectsCanonicalUserID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	token := strings.Repeat("A", 43)
	repo := &adminRouteRepo{
		account: domain.Administrator{ID: "00000000-0000-4000-8000-000000000001", Status: "active"},
		session: domain.Session{TokenHash: adminusecase.HashToken(token)},
	}
	service, err := adminusecase.NewService(repo, adminRoutePasswords{})
	if err != nil {
		t.Fatal(err)
	}
	var disconnected string
	cfg := config.AdminConfig{Enabled: true, PublicURL: "https://meet.example:8081"}
	router, err := NewAdminRouter(service, cfg, nil, func(_ context.Context, id string) error {
		disconnected = id
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const id = "aabbccdd-1122-4334-8556-aabbccddeeff"
	req := httptest.NewRequest(http.MethodPatch, domain.CookiePath+"/users/"+strings.ToUpper(id), strings.NewReader(`{"status":"blocked"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", cfg.PublicURL)
	req.Header.Set("X-CSRF-Token", adminusecase.CSRFToken(token))
	req.AddCookie(&http.Cookie{Name: domain.CookieName, Value: token})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || disconnected != id {
		t.Fatalf("status=%d disconnected=%q, want canonical user ID %q", rec.Code, disconnected, id)
	}
}
