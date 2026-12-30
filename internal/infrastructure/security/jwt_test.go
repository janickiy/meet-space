// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package security

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// TestGuestTokenLifetime проверяет отдельный срок действия гостевого токена и отклонение
// просроченного доступа без продления обычных токенов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestGuestTokenLifetime(t *testing.T) {
	s, err := NewTokenService("synthetic-audit-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	userID := "00000000-0000-4000-8000-000000000001"
	conferenceID := "00000000-0000-4000-8000-000000000002"
	guest, err := s.IssueGuest(userID, conferenceID)
	if err != nil {
		t.Fatal(err)
	}
	_, scope, _, expires, err := s.VerifyAuthorization(guest)
	if err != nil || scope != conferenceID || expires.Sub(now) != users.GuestSessionTTL || users.GuestSessionTTL != 3*time.Hour {
		t.Fatalf("guest scope=%q lifetime=%s error=%v", scope, expires.Sub(now), err)
	}
	regular, err := s.Issue(userID)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, expires, err = s.VerifyAuthorization(regular)
	if err != nil || expires.Sub(now) != time.Hour {
		t.Fatalf("ordinary token lifetime=%s error=%v", expires.Sub(now), err)
	}
	now = now.Add(users.GuestSessionTTL + time.Second)
	if _, _, _, _, err := s.VerifyAuthorization(guest); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatalf("expired guest token: got %v, want unauthorized", err)
	}
}

// TestConcurrentGuestIssueWithinOneSecond проверяет независимость гостевых токенов,
// выданных в пределах одной секунды.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestConcurrentGuestIssueWithinOneSecond(t *testing.T) {
	s, err := NewTokenService("synthetic-audit-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	const count = 8
	type result struct {
		token string
		err   error
	}
	start := make(chan struct{})
	done := make(chan result, count)
	for range count {
		go func() {
			<-start
			token, err := s.IssueGuest("00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002")
			done <- result{token, err}
		}()
	}
	close(start)
	seen := make(map[string]bool)
	for range count {
		r := <-done
		if r.err != nil || seen[r.token] {
			t.Fatalf("guest sign-ins need independently revocable tokens: %v", r.err)
		}
		seen[r.token] = true
	}
}

// TestAccessTokenUsesCanonicalCompactEncoding проверяет каноническую
// компактную запись токена доступа.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAccessTokenUsesCanonicalCompactEncoding(t *testing.T) {
	s, err := NewTokenService("synthetic-audit-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Issue("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		t.Fatal("expected a compact JWT")
	}
	for _, part := range parts {
		data, err := base64.RawURLEncoding.Strict().DecodeString(part)
		if err != nil || base64.RawURLEncoding.EncodeToString(data) != part {
			t.Fatal("issuer returned a noncanonical segment")
		}
	}
	if _, err := s.Verify(raw); err != nil {
		t.Fatal("canonical access token rejected", err)
	}
	for _, malformed := range []string{"a.b.c", "a.b.c=", "a.b.c\r\n"} {
		if _, err := s.Verify(malformed); !errors.Is(err, apperrors.ErrUnauthorized) {
			t.Fatal("malformed compact token accepted")
		}
	}
}

// TestTokenClaimsAreRequired проверяет алгоритм подписи, срок, издателя, аудиторию и разделение
// гостевых и обычных сессий на тестовых токенах.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestTokenClaimsAreRequired(t *testing.T) {
	s, err := NewTokenService("synthetic-audit-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	// valid формирует корректные данные сессии для выпуска тестового JWT со сроком действия один
	// час.
	valid := func() sessionClaims {
		return sessionClaims{RegisteredClaims: jwt.RegisteredClaims{Subject: "00000000-0000-4000-8000-000000000001", Issuer: tokenIssuer, Audience: jwt.ClaimStrings{tokenAudience}, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}}
	}
	cases := []struct {
		name    string
		mutate  func(*sessionClaims)
		method  jwt.SigningMethod
		allowed bool
	}{
		{"valid", func(*sessionClaims) {}, jwt.SigningMethodHS256, true},
		{"wrong algorithm", func(*sessionClaims) {}, jwt.SigningMethodHS384, false},
		{"missing expiry", func(c *sessionClaims) { c.ExpiresAt = nil }, jwt.SigningMethodHS256, false},
		{"expired", func(c *sessionClaims) { c.ExpiresAt = jwt.NewNumericDate(now.Add(-time.Second)) }, jwt.SigningMethodHS256, false},
		{"missing issued at", func(c *sessionClaims) { c.IssuedAt = nil }, jwt.SigningMethodHS256, false},
		{"future issued at", func(c *sessionClaims) { c.IssuedAt = jwt.NewNumericDate(now.Add(time.Minute)) }, jwt.SigningMethodHS256, false},
		{"wrong issuer", func(c *sessionClaims) { c.Issuer = "other" }, jwt.SigningMethodHS256, false},
		{"wrong audience", func(c *sessionClaims) { c.Audience = jwt.ClaimStrings{"other"} }, jwt.SigningMethodHS256, false},
		{"invalid subject", func(c *sessionClaims) { c.Subject = "not-a-user-id" }, jwt.SigningMethodHS256, false},
		{"guest and durable session", func(c *sessionClaims) {
			c.GuestConferenceID = "00000000-0000-4000-8000-000000000002"
			c.SessionID = "00000000-0000-4000-8000-000000000003"
		}, jwt.SigningMethodHS256, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claims := valid()
			tc.mutate(&claims)
			raw, err := jwt.NewWithClaims(tc.method, claims).SignedString(s.secret)
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, _, err = s.VerifyAuthorization(raw)
			if (err == nil) != tc.allowed {
				t.Fatalf("verification error=%v, allowed=%v", err, tc.allowed)
			}
		})
	}
}
