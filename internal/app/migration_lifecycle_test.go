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
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TestMigrationCommandReleasesPoolOnPlanError проверяет, что запуск мигратора из пустого каталога
// завершается ошибкой плана до выполнения SQL и освобождает соединение.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestMigrationCommandReleasesPoolOnPlanError(t *testing.T) {
	raw := os.Getenv("MEETSPACE_AUDIT_POSTGRES_DSN")
	if raw == "" {
		t.Skip("requires disposable loopback meetspace_audit PostgreSQL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgres" || u.Hostname() != "127.0.0.1" || u.Path != "/meetspace_audit" || u.RawQuery != "sslmode=disable" || u.User == nil {
		t.Skip("requires loopback meetspace_audit fixture with sslmode=disable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	observer, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close(ctx)
	t.Chdir(t.TempDir())
	tag := "audit-migrations-" + uuid.NewString()
	password, _ := u.User.Password()
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	for k, v := range map[string]string{"PGAPPNAME": tag, "POSTGRES_HOST": "127.0.0.1", "POSTGRES_DB": "meetspace_audit", "POSTGRES_USER": u.User.Username(), "POSTGRES_PASSWORD": password, "POSTGRES_PORT": port, "POSTGRES_SSLMODE": "disable"} {
		t.Setenv(k, v)
	}
	for range 3 {
		if err := RunMigrations(); err == nil || !strings.Contains(err.Error(), "table baseline needs") {
			t.Fatalf("unexpected migration result: %v", err)
		}
	}
	deadline := time.Now().Add(time.Second)
	for {
		var n int
		if err := observer.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND application_name=$1", tag).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d migration connections survived return", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
