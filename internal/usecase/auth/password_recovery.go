// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/integrations"
	"github.com/janickiy/meet-space/internal/domain/jobs"
	platformsettings "github.com/janickiy/meet-space/internal/domain/settings"
	"github.com/janickiy/meet-space/internal/domain/users"
)

const PasswordRecoveryJobKind = "auth.password_recovery"
const PasswordChangedJobKind = "auth.password_changed"
const PasswordRecoveryTTL = time.Hour

type PasswordRecovery struct {
	ID, UserID, TokenHash, TokenCiphertext string
	ExpiresAt                              time.Time
}
type PasswordRecoveryDelivery struct {
	PasswordRecovery
	Email string
}
type PasswordRecoveryRepository interface {
	// Request сохраняет одноразовый запрос на сброс пароля вместе с заданием для отправки письма.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: данные проверяемого аккаунта.
	//   - arg3: данные одноразового сброса пароля.
	Request(context.Context, users.User, PasswordRecovery) error
	// Consume погашает одноразовый токен, заменяет хеш пароля и отзывает прежние сеансы.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: хеш одноразового токена восстановления пароля.
	//   - arg3: хеш нового пароля пользователя.
	Consume(context.Context, string, string) (string, error)
	// Delivery получает данные для отправки ссылки сброса пароля по заданию очереди.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: задание на отправку уведомления по почте.
	Delivery(context.Context, jobs.Job) (PasswordRecoveryDelivery, error)
	// ChangedDelivery находит адрес получателя уведомления о смене пароля.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: задание на отправку уведомления по почте.
	ChangedDelivery(context.Context, jobs.Job) (string, error)
}
type passwordRecoveryOptions struct {
	reader  platformsettings.Reader
	repo    PasswordRecoveryRepository
	cipher  VerificationCipher
	onReset func(string)
}

// WithPasswordRecovery подключает настройки, хранилище и защиту токенов восстановления пароля.
//
// @Parameters:
//   - reader: источник действующих настроек приложения.
//   - repo: хранилище запросов восстановления пароля.
//   - cipher: компонент шифрования и расшифровки служебных секретов.
func (s *Service) WithPasswordRecovery(reader platformsettings.Reader, repo PasswordRecoveryRepository, cipher VerificationCipher) *Service {
	s.recovery = &passwordRecoveryOptions{reader: reader, repo: repo, cipher: cipher}
	return s
}

// WithPasswordResetObserver подключает немедленное закрытие локальных сокетов при сбросе пароля.
// Другие экземпляры учитывают отзыв при следующей проверке доступа.
//
// @Parameters:
//   - observer: обработчик завершения соединений после сброса пароля.
func (s *Service) WithPasswordResetObserver(observer func(string)) *Service {
	if s.recovery != nil {
		s.recovery.onReset = observer
	}
	return s
}

// recoverySMTPReady проверяет комплектность настроек SMTP для восстановления паролей.
//
// @Parameters:
//   - v: действующие значения настроек платформы.
func recoverySMTPReady(v platformsettings.Values) bool {
	return v.SMTPEnabled && v.SMTPHost != "" && v.SMTPUsername != "" && v.SMTPFrom != "" && v.SMTPPasswordConfigured && v.SMTPPort > 0 && v.SMTPPort <= 65535 && (v.SMTPTLSMode == "tls" || v.SMTPTLSMode == "starttls")
}

// PasswordRecovery ставит письмо в очередь без раскрытия существования обычного аккаунта. Для
// заблокированного аккаунта сохраняется ответ 403.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - email: адрес электронной почты пользователя.
func (s *Service) PasswordRecovery(ctx context.Context, email string) error {
	if err := s.requireLocalAuthentication(ctx); err != nil {
		return err
	}
	email = users.NormalizeEmail(email)
	if err := users.ValidateEmail(email); err != nil {
		return err
	}
	user, lookupErr := s.repository.GetByEmail(ctx, email)
	if lookupErr != nil && !errors.Is(lookupErr, apperrors.ErrNotFound) {
		return lookupErr
	}
	if lookupErr == nil && user.AccessBlocked() {
		return apperrors.ErrAccountBlocked
	}
	unavailable := apperrors.New(apperrors.ErrUnavailable, "password recovery unavailable")
	if s.recovery == nil || s.recovery.reader == nil || s.recovery.repo == nil || s.recovery.cipher == nil {
		return unavailable
	}
	values, err := s.recovery.reader.Snapshot(ctx)
	if err != nil {
		return err
	}
	if !recoverySMTPReady(values) {
		return unavailable
	}
	// Run random generation, hashing and encryption for missing accounts too.
	value := PasswordRecovery{ID: uuid.NewString(), UserID: user.ID, ExpiresAt: time.Now().UTC().Add(PasswordRecoveryTTL)}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256([]byte(token))
	value.TokenHash = hex.EncodeToString(digest[:])
	value.TokenCiphertext, err = s.recovery.cipher.Encrypt(token, "password-recovery:"+value.ID)
	if err != nil {
		return unavailable
	}
	if lookupErr != nil || user.GuestConferenceID != nil || user.PasswordHash == "" || user.IsLDAP() || user.DeletedAt != nil {
		return nil
	}
	return s.recovery.repo.Request(ctx, user, value)
}

// ResetPassword задаёт новый пароль по одноразовому токену.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - token: одноразовый токен сброса пароля.
//   - password: новый пароль аккаунта.
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if err := s.requireLocalAuthentication(ctx); err != nil {
		return err
	}
	if s.recovery == nil || s.recovery.repo == nil {
		return apperrors.ErrUnavailable
	}
	if len(token) != 43 {
		return apperrors.New(apperrors.ErrInvalidInput, "invalid or expired password reset link")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != 32 {
		return apperrors.New(apperrors.ErrInvalidInput, "invalid or expired password reset link")
	}
	length := utf8.RuneCountInString(password)
	if !utf8.ValidString(password) || length < users.MinPasswordCharacters || length > users.MaxPasswordCharacters {
		return apperrors.New(apperrors.ErrInvalidInput, "password must contain 8 to 128 characters")
	}
	hash, err := s.hashPassword(ctx, password)
	if err != nil {
		return err
	}
	if err := s.requireLocalAuthentication(ctx); err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(token))
	userID, err := s.recovery.repo.Consume(ctx, hex.EncodeToString(digest[:]), hash)
	if err != nil {
		return err
	}
	if s.recovery.onReset != nil {
		s.recovery.onReset(userID)
	}
	return nil
}

type PasswordRecoverySender struct {
	Repo      PasswordRecoveryRepository
	Reader    platformsettings.Reader
	Cipher    VerificationCipher
	Email     integrations.EmailProvider
	PublicURL string
}

// Handle обрабатывает задание на отправку ссылки сброса или уведомления о смене пароля.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - job: задание на отправку уведомления по почте.
func (s PasswordRecoverySender) Handle(ctx context.Context, job jobs.Job) error {
	values, err := s.Reader.Snapshot(ctx)
	if err != nil {
		return err
	}
	if values.LDAPEnabled || !recoverySMTPReady(values) {
		return jobs.ErrSkip
	}
	if job.Kind == PasswordChangedJobKind {
		email, err := s.Repo.ChangedDelivery(ctx, job)
		if errors.Is(err, apperrors.ErrNotFound) {
			return jobs.ErrSkip
		}
		if err != nil {
			return err
		}
		return s.Email.Send(ctx, integrations.EmailMessage{IdempotencyKey: "password-changed:" + job.EntityID, To: email, Subject: "Пароль MeetSpace изменён", Text: "Пароль вашего аккаунта MeetSpace изменён. Все прежние сеансы завершены. Если это были не вы, восстановите пароль через сайт MeetSpace.", HTML: "<p>Пароль вашего аккаунта MeetSpace изменён. Все прежние сеансы завершены.</p><p>Если это были не вы, восстановите пароль через сайт MeetSpace.</p>"})
	}
	delivery, err := s.Repo.Delivery(ctx, job)
	if errors.Is(err, apperrors.ErrNotFound) {
		return jobs.ErrSkip
	}
	if err != nil {
		return err
	}
	if s.Cipher == nil {
		return jobs.Error{Code: "recovery_encryption_unavailable", Retryable: false}
	}
	token, err := s.Cipher.Decrypt(delivery.TokenCiphertext, "password-recovery:"+delivery.ID)
	if err != nil {
		return jobs.Error{Code: "recovery_encryption_unavailable", Retryable: false}
	}
	parsed, err := url.Parse(s.PublicURL)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return jobs.Error{Code: "recovery_origin_invalid", Retryable: false}
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/reset-password"
	parsed.RawQuery = ""
	parsed.Fragment = "token=" + url.QueryEscape(token)
	link := parsed.String()
	return s.Email.Send(ctx, integrations.EmailMessage{IdempotencyKey: "password-recovery:" + delivery.ID, To: delivery.Email, Subject: "Восстановление пароля MeetSpace", Text: fmt.Sprintf("Для изменения пароля MeetSpace перейдите по ссылке: %s\nСсылка действует 1 час и может быть использована один раз. Если вы не запрашивали восстановление, проигнорируйте письмо.", link), HTML: "<p>Для изменения пароля MeetSpace перейдите по ссылке.</p><p><a href=\"" + html.EscapeString(link) + "\">Изменить пароль</a></p><p>Ссылка действует 1 час и может быть использована один раз. Если вы не запрашивали восстановление, проигнорируйте письмо.</p>"})
}
