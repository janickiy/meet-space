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

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/avatar"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
)

// SaveAvatar заменяет фотографию и её версию под блокировкой аккаунта. Значение nil удаляет снимок.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - data: миниатюра в формате JPEG или nil для удаления.
//   - expectedAuthVersion: версия данных доступа на момент первоначальной проверки аккаунта.
func (r *UserRepository) SaveAvatar(ctx context.Context, actor string, data []byte, expectedAuthVersion int64) (users.User, error) {
	if len(data) > avatar.MaxStoredBytes {
		return users.User{}, apperrors.ErrInvalidInput
	}
	var user users.User
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockEditableProfile(tx, actor, expectedAuthVersion, &user); err != nil {
			return err
		}
		var version *string
		if len(data) > 0 {
			id := uuid.NewString()
			version = &id
			if err := tx.Exec(`INSERT INTO user_avatars(user_id,version,data) VALUES(?,?,?)
			 ON CONFLICT(user_id) DO UPDATE SET version=EXCLUDED.version,data=EXCLUDED.data,updated_at=clock_timestamp()`, actor, id, data).Error; err != nil {
				return err
			}
		} else if err := tx.Exec("DELETE FROM user_avatars WHERE user_id=?", actor).Error; err != nil {
			return err
		}
		if err := tx.Model(&users.User{}).Where("id=?", actor).Updates(map[string]any{"avatar_version": version}).Error; err != nil {
			return err
		}
		user.AvatarVersion = version
		return tx.Where("id=?", actor).Take(&user).Error
	})
	return user, err
}

// ReadAvatar возвращает только миниатюру, если оба аккаунта зарегистрированы и не удалены.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - target: идентификатор владельца запрашиваемого профиля.
func (r *UserRepository) ReadAvatar(ctx context.Context, actor, target string) ([]byte, error) {
	var row struct{ Data []byte }
	result := r.db.WithContext(ctx).Raw(`SELECT a.data FROM user_avatars a JOIN users u ON u.id=a.user_id
	 WHERE u.id=? AND u.deleted_at IS NULL AND u.guest_conference_id IS NULL
	 AND EXISTS(SELECT 1 FROM users actor WHERE actor.id=? AND actor.deleted_at IS NULL AND actor.guest_conference_id IS NULL)`, target, actor).Scan(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if len(row.Data) == 0 {
		return nil, apperrors.ErrNotFound
	}
	return row.Data, nil
}
