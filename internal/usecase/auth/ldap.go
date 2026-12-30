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
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	platformsettings "github.com/janickiy/meet-space/internal/domain/settings"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// LDAPAuthenticator проверяет реквизиты в каталоге и возвращает привязанный локальный профиль.
type LDAPAuthenticator interface {
	// Authenticate проверяет логин и пароль через LDAP и возвращает связанный аккаунт.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: значение для поиска пользователя в каталоге.
	//   - arg3: пароль пользователя.
	Authenticate(context.Context, string, string) (users.User, error)
}

// WithLDAP подключает поставщика корпоративной аутентификации LDAP.
//
// @Parameters:
//   - provider: служба проверки корпоративных учётных данных.
func (s *Service) WithLDAP(provider LDAPAuthenticator) *Service {
	s.ldap = provider
	return s
}

// WithAuthenticationPolicy подключает единый серверный выбор локального или LDAP входа.
//
// @Parameters:
//   - reader: источник действующих настроек приложения.
func (s *Service) WithAuthenticationPolicy(reader platformsettings.Reader) *Service {
	s.authPolicy = reader
	return s
}

// ldapOnly сообщает, ограничен ли доступ корпоративным входом через LDAP.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (s *Service) ldapOnly(ctx context.Context) (bool, error) {
	if s.authPolicy != nil {
		values, err := s.authPolicy.Snapshot(ctx)
		return values.LDAPEnabled, err
	}
	if provider, ok := s.ldap.(interface {
		Enabled(context.Context) (bool, error)
	}); ok {
		return provider.Enabled(ctx)
	}
	return false, nil
}

// requireLocalAuthentication отклоняет операции с локальным паролем при обязательном входе через
// LDAP.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (s *Service) requireLocalAuthentication(ctx context.Context) error {
	enabled, err := s.ldapOnly(ctx)
	if err != nil {
		return err
	}
	if enabled {
		return apperrors.New(apperrors.ErrForbidden, "Локальные аккаунты отключены. Используйте корпоративный email и пароль.")
	}
	return nil
}

// requireAccountMode сверяет способ входа зарегистрированного пользователя с действующей политикой.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: данные проверяемого аккаунта.
func (s *Service) requireAccountMode(ctx context.Context, user users.User) error {
	if user.GuestConferenceID != nil {
		return nil
	}
	enabled, err := s.ldapOnly(ctx)
	if err != nil {
		return err
	}
	if enabled != user.IsLDAP() {
		return apperrors.ErrUnauthorized
	}
	return nil
}

// ldapEmailLogin выполняет вход в LDAP по почтовому адресу из формы авторизации.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - request: адрес электронной почты и пароль для входа.
func (s *Service) ldapEmailLogin(ctx context.Context, request users.LoginRequest) (users.LoginResponse, error) {
	if users.ValidateEmail(request.Email) != nil || !validLDAPPassword(request.Password) {
		return users.LoginResponse{}, invalidCredentials()
	}
	provider, ok := s.ldap.(interface {
		AuthenticateEmail(context.Context, string, string) (users.User, error)
	})
	if !ok || s.sessions == nil {
		return users.LoginResponse{}, apperrors.ErrUnavailable
	}
	user, err := provider.AuthenticateEmail(ctx, request.Email, request.Password)
	if errors.Is(err, apperrors.ErrUnauthorized) {
		return users.LoginResponse{}, invalidCredentials()
	}
	if err != nil {
		return users.LoginResponse{}, err
	}
	if !user.IsLDAP() || user.GuestConferenceID != nil {
		return users.LoginResponse{}, apperrors.ErrUnauthorized
	}
	if err := ctx.Err(); err != nil {
		return users.LoginResponse{}, err
	}
	return s.signIn(ctx, user)
}

// validLDAPPassword проверяет допустимость пароля перед передачей в LDAP.
//
// @Parameters:
//   - password: пароль пользователя.
func validLDAPPassword(password string) bool {
	return password != "" && len(password) <= 4096 && utf8.ValidString(password) && !strings.ContainsRune(password, 0)
}

// LDAPLogin использует существующие SID и cookie после успешной корпоративной аутентификации.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - request: логин и пароль корпоративного пользователя.
func (s *Service) LDAPLogin(ctx context.Context, request users.LDAPLoginRequest) (users.LoginResponse, error) {
	enabled, err := s.ldapOnly(ctx)
	if err != nil {
		return users.LoginResponse{}, err
	}
	if !enabled {
		return users.LoginResponse{}, apperrors.New(apperrors.ErrForbidden, "Корпоративный вход отключён")
	}
	request.Login = strings.TrimSpace(request.Login)
	if request.Login == "" || len(request.Login) > 254 || !utf8.ValidString(request.Login) || !validLDAPPassword(request.Password) || strings.ContainsRune(request.Login, 0) {
		return users.LoginResponse{}, apperrors.New(apperrors.ErrUnauthorized, "Неверный корпоративный логин или пароль")
	}
	if s.ldap == nil || s.sessions == nil {
		return users.LoginResponse{}, apperrors.ErrUnavailable
	}
	user, err := s.ldap.Authenticate(ctx, request.Login, request.Password)
	if err != nil {
		return users.LoginResponse{}, err
	}
	if !user.IsLDAP() || user.GuestConferenceID != nil {
		return users.LoginResponse{}, apperrors.ErrUnauthorized
	}
	if err := ctx.Err(); err != nil {
		return users.LoginResponse{}, err
	}
	return s.signIn(ctx, user)
}

// managedDirectoryAccount формирует отказ в локальном управлении корпоративным аккаунтом.
func managedDirectoryAccount() error {
	return apperrors.New(apperrors.ErrForbidden, "Корпоративная учётная запись управляется в LDAP / Active Directory. Обратитесь к администратору.")
}
