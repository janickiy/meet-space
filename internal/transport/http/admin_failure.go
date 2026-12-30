// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net"
	"strings"
)

// adminDependencyUnavailable распознаёт сбои соединения и недоступность зависимостей. Ошибки SQL,
// целостности и логики остаются внутренними.
//
// @Parameters:
//   - err: ошибка обрабатываемой операции.
func adminDependencyUnavailable(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, driver.ErrBadConn) {
		return true
	}
	var networkError *net.OpError
	if errors.As(err, &networkError) {
		return true
	}
	// pgconn resolves hosts before dialing, so DNS failures need not have a
	// net.OpError wrapper (for example when a stopped container loses its alias).
	var dnsError *net.DNSError
	if errors.As(err, &dnsError) {
		return true
	}
	var databaseError interface{ SQLState() string }
	if errors.As(err, &databaseError) {
		state := databaseError.SQLState()
		if len(state) == 5 && strings.HasPrefix(state, "08") {
			return true
		}
		switch state {
		case "57P01", "57P02", "57P03", "53300":
			return true
		}
	}
	return false
}
