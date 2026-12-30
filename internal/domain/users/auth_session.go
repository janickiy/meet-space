// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package users

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// AuthSession сохраняет данные для входа в учетную запись до тех пор, пока пользователь явно не
// выйдет из системы в браузере.  Сохраняется только дайджест SHA-256 непрозрачного
// cookie-файла; секретный ключ не сохраняется.
type AuthSession struct {
	ID                   string    `gorm:"type:uuid;primaryKey"`
	UserID               string    `gorm:"type:uuid;not null"`
	TokenHash            string    `gorm:"-"`
	ExpectedPasswordHash string    `gorm:"-" json:"-"`
	ExpectedAuthSource   string    `gorm:"-" json:"-"`
	ExpectedAuthVersion  int64     `gorm:"-" json:"-"`
	ExpectedLDAPRevision int64     `gorm:"-" json:"-"`
	CreatedAt            time.Time `gorm:"not null"`
	RevokedAt            *time.Time
	Client               *LoginClient `gorm:"embedded;embeddedPrefix:login_" json:"-"`
}

// LoginClient carries only normalized display data, never the raw User-Agent.
type LoginClient struct {
	IP       string
	Browser  string
	Platform string
}

type loginClientKey struct{}

// WithLoginClient добавляет к контексту сведения о клиенте, с которого выполнен вход.
//
// @Parameters:
//   - ctx: исходный контекст запроса на вход.
//   - client: данные об IP, браузере и платформе клиента.
func WithLoginClient(ctx context.Context, client LoginClient) context.Context {
	return context.WithValue(ctx, loginClientKey{}, client)
}

// LoginClientFromContext извлекает сведения о клиенте входа из контекста запроса.
//
// @Parameters:
//   - ctx: контекст запроса на вход.
func LoginClientFromContext(ctx context.Context) *LoginClient {
	client, ok := ctx.Value(loginClientKey{}).(LoginClient)
	if !ok {
		return nil
	}
	return &client
}

// TokenDigest вычисляет идентификатор секрета сессии для проверки отзыва.
//
// @Parameters:
//   - raw: исходный секрет сеанса.
func TokenDigest(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:])
}
