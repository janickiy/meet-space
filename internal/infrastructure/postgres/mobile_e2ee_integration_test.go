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
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	authapp "github.com/janickiy/meet-space/internal/app/auth"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	conferencesapp "github.com/janickiy/meet-space/internal/app/conferences"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/domain/ratelimit"
	"github.com/janickiy/meet-space/internal/domain/users"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	httptransport "github.com/janickiy/meet-space/internal/transport/http"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	authusecase "github.com/janickiy/meet-space/internal/usecase/auth"
	chatusecase "github.com/janickiy/meet-space/internal/usecase/chat"
)

type mobileTestLimiter struct{}

// Allow разрешает запросы в тесте мобильного клиента без ограничения частоты.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Ключ счётчика.
//   - arg3: Лимит запросов.
//   - arg4: Длительность окна.
func (mobileTestLimiter) Allow(context.Context, string, int, time.Duration) (ratelimit.Result, error) {
	return ratelimit.Result{Allowed: true}, nil
}

// TestAuditMobileE2EE проверяет совместимость мобильной сборки и отдельного веб-клиента через
// штатные обработчики API и временную схему PostgreSQL.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMobileE2EE(t *testing.T) {
	if os.Getenv("MEETSPACE_MOBILE_TEST") != "1" {
		t.Skip("requires npm run build:mobile, Chrome and Playwright")
	}
	db := auditDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tokens, err := security.NewTokenService(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	auth, err := authusecase.NewService(NewUserRepository(db), auditPasswords{}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	auth.WithSessions(NewAuthSessionRepository(db))

	// signIn создаёт тестовую учётную запись и выполняет вход для мобильного клиента.
	signIn := func() users.LoginResponse {
		id := reactionAccount(t, db)
		result, err := auth.Login(ctx, users.LoginRequest{Email: id + "@example.invalid", Password: "synthetic-password"})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	chat, err := chatusecase.NewService(ctx, NewDirectChatRepository(db), &forwardAuditStorage{objects: map[string]forwardAuditObject{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	middleware := httpmiddleware.Authenticate(auth)
	httptransport.RegisterPlatformRoutes(router, authapp.NewHandler(auth).WithSessionCookies(qrOrigin, true), conferencesapp.NewHandler(nil), middleware)
	httptransport.RegisterPersonalRoutes(router, &personalapp.Handler{Repo: NewPersonalRepository(db)}, chatapp.NewHandler(chat).ForConversations(), middleware, mobileTestLimiter{})
	server := httptest.NewServer(router)
	defer server.Close()
	data, err := json.Marshal(gin.H{"server": server.URL, "origin": qrOrigin, "alice": signIn(), "bob": signIn()})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", "mobile/integration.cjs")
	cmd.Dir = filepath.Join("..", "..", "..", "frontend")
	cmd.Stdin = bytes.NewReader(data)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("native/web interoperability: %v\n%s", err, output)
	}
	t.Log(string(output))
	var left int64
	if err := db.Raw("SELECT count(*) FROM e2ee_sync WHERE kind = 'transfer' AND data IS NOT NULL").Scan(&left).Error; err != nil || left != 0 {
		t.Fatalf("history cleanup: %v, %d", err, left)
	}
}
