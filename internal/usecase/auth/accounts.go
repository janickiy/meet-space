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
	"unicode/utf8"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// SessionAccount возвращает общедоступное представление учетной записи для действительного
// постоянного сеанса.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - raw: Сериализованный токен доступа или обновленные учетные данные для проверки; никогда
//     не сохраняйте и не раскрывайте их.
//
// @returns:
//   - result1: Результирующее представление.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (s *Service) SessionAccount(ctx context.Context, raw string) (users.View, error) {
	session, err := s.sessionForCookie(ctx, raw)
	if err != nil {
		return users.View{}, err
	}
	user, err := s.account(ctx, session.UserID)
	view := user.View()
	// The browser account picker needs identity, not the other saved accounts' profile text.
	view.Bio = nil
	return view, err
}

// AuthorizeLegacyToken повторно проверяет гостя или учётную запись с JWT без SID. Хеш связывает
// запрос или открытый поток с конкретным отозванным токеном.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - tokenHash: хеш предъявленного JWT старого формата.
func (s *Service) AuthorizeLegacyToken(ctx context.Context, userID, tokenHash string) error {
	user, err := s.repository.GetByID(ctx, userID)
	if errors.Is(err, apperrors.ErrNotFound) {
		return apperrors.ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if user.AccessBlocked() {
		return apperrors.ErrAccountBlocked
	}
	if user.AuthInvalidBefore != nil || user.IsLDAP() {
		return apperrors.ErrUnauthorized
	}
	if tokenHash == "" {
		return apperrors.ErrUnauthorized
	}
	if err := s.requireAccountMode(ctx, user); err != nil {
		return err
	}
	if err := s.enforceEmailVerification(ctx, user); err != nil {
		return err
	}
	if s.sessions != nil {
		return s.sessions.AuthorizeLegacy(ctx, tokenHash, userID)
	}
	return nil
}

// DeleteAccount проверяет право владения учетной записью и удаляет учетную запись вместе с ее
// состоянием сеанса.
//
// При удалении всегда выполняется повторная аутентификация текущего идентификатора;
// отправленный пользовательский ID никогда не будет принят.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - password: Пароль в виде обычного текста принимается только для проверки или хеширования.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (s *Service) DeleteAccount(ctx context.Context, id, password string) error {
	user, err := s.account(ctx, id)
	if err != nil {
		return err
	}
	if user.IsLDAP() {
		return managedDirectoryAccount()
	}
	if password == "" || !utf8.ValidString(password) || utf8.RuneCountInString(password) > users.MaxPasswordCharacters {
		return apperrors.New(apperrors.ErrInvalidInput, "incorrect account password")
	}
	valid, err := s.verifyPassword(ctx, password, user.PasswordHash)
	if err != nil {
		return err
	}
	if !valid {
		return apperrors.New(apperrors.ErrInvalidInput, "incorrect account password")
	}
	repo, ok := s.repository.(interface {
		// DeleteAccount проверяет право владения учетной записью и удаляет учетную запись
		// вместе с ее состоянием сеанса.
		//
		// @Parameters:
		//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
		//   операции.
		//   - arg2: Идентификатор ресурса, к которому обращается данная операция.
		//   - arg3: Проверенный хеш пароля.
		//   - arg4: Версия доступа к аккаунту до проверки пароля.
		//
		// @returns:
		//   - result1: nil — в случае успеха; в противном случае — ошибка валидации,
		//   доступа, передачи данных или сохранения.
		DeleteAccount(context.Context, string, string, int64) error
	})
	if !ok {
		return apperrors.ErrUnavailable
	}
	return repo.DeleteAccount(ctx, id, user.PasswordHash, user.AuthVersion)
}
