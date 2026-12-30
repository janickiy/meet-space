// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package admin

import "context"

// Authorization is a server-created capability. Only the digest is retained;
// the opaque cookie and CSRF token never enter repository/audit values.
type Authorization struct {
	AdministratorID string
	SessionHash     string
}
type authorizationKey struct{}

// WithAuthorization сохраняет в контексте результат проверок сеанса администратора и CSRF.
//
// @Parameters:
//   - ctx: контекст запроса после проверки полномочий.
//   - administratorID: идентификатор авторизованного администратора.
//   - sessionHash: хеш токена подтверждённого сеанса.
func WithAuthorization(ctx context.Context, administratorID, sessionHash string) context.Context {
	return context.WithValue(ctx, authorizationKey{}, Authorization{AdministratorID: administratorID, SessionHash: sessionHash})
}

// AuthorizationFromContext извлекает из контекста сведения о подтверждённом доступе администратора.
//
// @Parameters:
//   - ctx: контекст административного запроса.
func AuthorizationFromContext(ctx context.Context) (Authorization, bool) {
	value, ok := ctx.Value(authorizationKey{}).(Authorization)
	return value, ok
}
