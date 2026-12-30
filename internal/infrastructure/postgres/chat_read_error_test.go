// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
)

// TestChatReadError проверяет преобразование ошибок транзакции и прерванной записи при отмене
// чтения чата без сокрытия других ошибок базы.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestChatReadError(t *testing.T) {
	live := context.Background()
	canceled, cancel := context.WithCancel(live)
	cancel()
	expired, stop := context.WithDeadline(live, time.Now().Add(-time.Second))
	defer stop()

	// Reproduce pgx interrupting a pending socket write without a database.
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if err := client.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	conn := pgproto3.NewFrontend(client, client)
	conn.Send(&pgproto3.Query{String: "SELECT 1"})
	interrupted := conn.Flush()
	if interrupted == nil {
		t.Fatal("expected interrupted write")
	}
	mixed := errors.Join(sql.ErrTxDone, driver.ErrBadConn)
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		err, want error
	}{
		{"rollback during cancellation", canceled, sql.ErrTxDone, context.Canceled},
		{"interrupted write", canceled, interrupted, context.Canceled},
		{"live transaction", live, sql.ErrTxDone, sql.ErrTxDone},
		{"live write error", live, interrupted, interrupted},
		{"deadline", expired, sql.ErrTxDone, sql.ErrTxDone},
		{"unrelated database error", canceled, driver.ErrBadConn, driver.ErrBadConn},
		{"mixed causes", canceled, mixed, mixed},
		{"finished before disconnect", canceled, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := chatReadError(tc.ctx, tc.err); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
