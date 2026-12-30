// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// TestAuditProfileAvatars проверяет сохранение, замену, удаление и полную очистку
// аватара в пустой временной базе.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditProfileAvatars(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewUserRepository(db)
	actor, other := uuid.NewString(), uuid.NewString()
	for _, id := range []string{actor, other} {
		if err := db.Create(&users.User{ID: id, Email: id + "@example.invalid", PasswordHash: "synthetic"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	data := []byte("synthetic service-normalized thumbnail")
	first, err := repo.SaveAvatar(ctx, actor, data, 0)
	if err != nil || first.AvatarVersion == nil {
		t.Fatalf("save error=%v version=%v", err, first.AvatarVersion)
	}
	read, err := repo.ReadAvatar(ctx, other, actor)
	if err != nil || !bytes.Equal(read, data) {
		t.Fatalf("registered reader: error=%v", err)
	}
	if _, err := repo.ReadAvatar(ctx, uuid.NewString(), actor); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("unknown reader=%v", err)
	}
	second, err := repo.SaveAvatar(ctx, actor, []byte("replacement"), first.AuthVersion)
	if err != nil || second.AvatarVersion == nil || *second.AvatarVersion == *first.AvatarVersion {
		t.Fatalf("replacement=%v", err)
	}
	unchanged, err := repo.GetByID(ctx, other)
	if err != nil || unchanged.AvatarVersion != nil {
		t.Fatal("another account was changed")
	}
	cleared, err := repo.SaveAvatar(ctx, actor, nil, second.AuthVersion)
	if err != nil || cleared.AvatarVersion != nil {
		t.Fatalf("clear=%v", err)
	}
	if _, err := repo.ReadAvatar(ctx, other, actor); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("deleted content=%v", err)
	}
	if _, err := repo.SaveAvatar(ctx, actor, data, cleared.AuthVersion); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewPersonalRepository(db).GetOrCreate(ctx, actor, other); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteAccount(ctx, actor, "synthetic", first.AuthVersion); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Table("user_avatars").Where("user_id=?", actor).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("erased photos=%d error=%v", count, err)
	}
	if _, err := repo.ReadAvatar(ctx, other, actor); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("erased content=%v", err)
	}
}

// TestAvatarRechecksAccountAccess проверяет повторный контроль доступа к
// аккаунту при работе с аватаром.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAvatarRechecksAccountAccess(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewUserRepository(db)
	user, err := repo.Create(ctx, users.User{ID: uuid.NewString(), Email: "avatar@example.invalid", PasswordHash: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("original")
	if _, err := repo.SaveAvatar(ctx, user.ID, data, user.AuthVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE users SET is_blocked=true,auth_version=auth_version+1 WHERE id=?", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveAvatar(ctx, user.ID, nil, user.AuthVersion); !errors.Is(err, apperrors.ErrAccountBlocked) {
		t.Error("avatar deletion did not recheck block", err)
	}
	if err := db.Exec("UPDATE users SET is_blocked=false WHERE id=?", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveAvatar(ctx, user.ID, []byte("stale upload"), user.AuthVersion); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Error("avatar write accepted obsolete access version", err)
	}
	if got, err := repo.ReadAvatar(ctx, user.ID, user.ID); err != nil || !bytes.Equal(got, data) {
		t.Fatal("avatar changed despite revocation", err)
	}
}
