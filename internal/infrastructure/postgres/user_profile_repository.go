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

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UpdateProfile обновляет только переданные поля профиля после повторной проверки режима входа и
// версии доступа. Политика блокируется до аккаунта.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - id: идентификатор пользовательского аккаунта.
//   - input: переданные пользователем изменения профиля.
//   - expectedAuthVersion: версия данных доступа на момент первоначальной проверки аккаунта.
func (r *UserRepository) UpdateProfile(ctx context.Context, id string, input users.UpdateProfileRequest, expectedAuthVersion int64) (users.User, error) {
	patch, err := input.Normalized()
	if err != nil {
		return users.User{}, err
	}
	var user users.User
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockEditableProfile(tx, id, expectedAuthVersion, &user); err != nil {
			return err
		}
		if user.IsLDAP() && patch.DisplayName != nil {
			return apperrors.New(apperrors.ErrForbidden, "Корпоративное имя управляется в LDAP / Active Directory.")
		}
		changes := map[string]any{}
		if patch.DisplayName != nil {
			changes["display_name"] = *patch.DisplayName
		}
		if patch.Bio != nil {
			changes["bio"] = *patch.Bio
		}
		// Table/map deliberately persists the profile's explicit fields; Bio is
		// read-only on the general User model to preserve pre-migration fixtures.
		// The users updated_at trigger timestamps this write within the transaction.
		if err := tx.Table("users").Where("id=?", id).Updates(changes).Error; err != nil {
			return err
		}
		return tx.Where("id=?", id).Take(&user).Error
	})
	return user, err
}

// lockEditableProfile повторно проверяет права пользователя при изменении профиля или фотографии,
// соблюдая единый порядок блокировок.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - id: идентификатор пользовательского аккаунта.
//   - expectedAuthVersion: версия данных доступа на момент первоначальной проверки аккаунта.
//   - user: получатель актуальных данных аккаунта после блокировки строки.
func lockEditableProfile(tx *gorm.DB, id string, expectedAuthVersion int64, user *users.User) error {
	ldapOnly, err := lockAuthenticationMode(tx)
	if err != nil {
		return err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND deleted_at IS NULL", id).Take(user).Error; err != nil {
		return mapNotFound(err)
	}
	if user.GuestConferenceID != nil {
		return apperrors.ErrForbidden
	}
	if user.AccessBlocked() {
		return apperrors.ErrAccountBlocked
	}
	if user.IsLDAP() != ldapOnly || user.AuthVersion != expectedAuthVersion {
		return apperrors.ErrUnauthorized
	}
	return nil
}
