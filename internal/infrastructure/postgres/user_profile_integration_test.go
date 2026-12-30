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
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	authusecase "github.com/janickiy/meet-space/internal/usecase/auth"
	"gorm.io/gorm"
)

// TestProfileBioMigrationPreservesExistingAccounts проверяет сохранность аккаунтов при
// добавлении поля описания профиля.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestProfileBioMigrationPreservesExistingAccounts(t *testing.T) {
	db := auditDatabase(t, 0)
	dir := copyTableMigrations(t, 104)
	if err := RunMigrations(db, dir); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if err := db.Exec("INSERT INTO users(id,email,password_hash,display_name,updated_at) VALUES(?,?,'synthetic',NULL,'2026-01-01T00:00:00Z')", id, "old@example.invalid").Error; err != nil {
		t.Fatal(err)
	}
	var before struct {
		Email, PasswordHash string
		DisplayName         *string
		UpdatedAt           time.Time
	}
	if err := db.Table("users").Where("id=?", id).Take(&before).Error; err != nil {
		t.Fatal(err)
	}
	if err := RunMigrations(db, tableMigrationDirectory()); err != nil {
		t.Fatal(err)
	}
	got, err := NewUserRepository(db).GetByID(context.Background(), id)
	if err != nil || got.Bio != "" || got.DisplayName != nil || got.Email != before.Email || got.PasswordHash != before.PasswordHash || !got.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("migration changed existing account: %v", err)
	}
	if err := db.Exec("UPDATE users SET bio=? WHERE id=?", strings.Repeat("🙂", 1000), id).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE users SET bio=? WHERE id=?", strings.Repeat("🙂", 1001), id).Error; err == nil {
		t.Fatal("database accepted overlong bio")
	}
	if err := RunMigrations(db, tableMigrationDirectory()); err != nil {
		t.Fatal("migration not repeatable", err)
	}
}

// TestProfileBioAtomicPartialUpdatesAndAuthorization проверяет атомарность частичных изменений
// профиля и контроль прав доступа.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestProfileBioAtomicPartialUpdatesAndAuthorization(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	// Часы приложения могут опережать часы PostgreSQL, в том числе в Docker.
	repo := NewUserRepository(db.Session(&gorm.Session{NowFunc: func() time.Time {
		return time.Now().Add(time.Hour).Truncate(time.Microsecond)
	}}))
	id, avatar := uuid.NewString(), uuid.NewString()
	name := "Existing name"
	user, err := repo.Create(ctx, users.User{ID: id, Email: "profile@example.invalid", PasswordHash: "synthetic-not-a-login-hash", DisplayName: &name, AvatarVersion: &avatar, AuthVersion: 7})
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := repo.GetByID(ctx, id)
	if err != nil || user.CreatedAt.IsZero() || user.UpdatedAt.IsZero() || !user.CreatedAt.Equal(persisted.CreatedAt) || !user.UpdatedAt.Equal(persisted.UpdatedAt) {
		t.Fatal("account creation returned different timestamps from PostgreSQL", err)
	}
	bio := "Первая\r\n🙂 Вторая"
	result, err := repo.UpdateProfile(ctx, id, users.UpdateProfileRequest{Bio: &bio}, 7)
	if err != nil || result.Bio != "Первая\n🙂 Вторая" || result.DisplayName == nil || *result.DisplayName != name || result.AvatarVersion == nil || *result.AvatarVersion != avatar {
		t.Fatalf("partial update changed unrelated fields: %v", err)
	}
	if !result.CreatedAt.Equal(user.CreatedAt) || !result.UpdatedAt.After(user.UpdatedAt) {
		t.Fatalf("unexpected profile timestamps: created %v -> %v, updated %v -> %v", user.CreatedAt, result.CreatedAt, user.UpdatedAt, result.UpdatedAt)
	}
	newName, invalid := "New name", strings.Repeat("я", 1001)
	if _, err := repo.UpdateProfile(ctx, id, users.UpdateProfileRequest{DisplayName: &newName, Bio: &invalid}, 7); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("invalid combined patch accepted", err)
	}
	unchanged, err := repo.GetByID(ctx, id)
	if err != nil || *unchanged.DisplayName != name || unchanged.Bio != result.Bio {
		t.Fatal("invalid combined patch partially persisted", err)
	}
	// Independent patches may race; each must preserve the omitted field.
	newBio := "Concurrently edited bio"
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, patch := range []users.UpdateProfileRequest{{DisplayName: &newName}, {Bio: &newBio}} {
		wg.Add(1)
		go func(p users.UpdateProfileRequest) {
			defer wg.Done()
			<-start
			_, err := repo.UpdateProfile(ctx, id, p, 7)
			errs <- err
		}(patch)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	result, err = repo.GetByID(ctx, id)
	if err != nil || *result.DisplayName != newName || result.Bio != newBio {
		t.Fatal("concurrent partial patches lost data", err)
	}
	if _, err := repo.UpdateProfile(ctx, id, users.UpdateProfileRequest{Bio: &bio}, 6); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatal("stale auth version accepted", err)
	}
	if err := db.Exec("UPDATE users SET is_blocked=true WHERE id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpdateProfile(ctx, id, users.UpdateProfileRequest{Bio: &bio}, 7); !errors.Is(err, apperrors.ErrAccountBlocked) {
		t.Fatal("blocked user accepted", err)
	}
	if err := db.Exec("UPDATE users SET is_blocked=false WHERE id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE platform_settings SET values=values||'{"ldapEnabled":true}'::jsonb WHERE singleton`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpdateProfile(ctx, id, users.UpdateProfileRequest{Bio: &bio}, 7); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatal("inactive authentication mode accepted", err)
	}
	if err := db.Exec("UPDATE users SET auth_source='ldap',password_hash='' WHERE id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	empty := ""
	if _, err := repo.UpdateProfile(ctx, id, users.UpdateProfileRequest{DisplayName: &name, Bio: &empty}, 7); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatal("LDAP name editable", err)
	}
	result, err = repo.GetByID(ctx, id)
	if err != nil || *result.DisplayName != newName || result.Bio != newBio {
		t.Fatal("rejected LDAP combined patch partially persisted", err)
	}
	result, err = repo.UpdateProfile(ctx, id, users.UpdateProfileRequest{Bio: &empty}, 7)
	if err != nil || result.Bio != "" || *result.DisplayName != newName {
		t.Fatal("LDAP cannot clear own bio", err)
	}
}

// TestProfileBioOwnResponsesAndAccountErasure проверяет возврат описания владельцу профиля и
// очистку при удалении аккаунта.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestProfileBioOwnResponsesAndAccountErasure(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewUserRepository(db)
	user := users.User{ID: uuid.NewString(), Email: "privatebio@example.invalid", PasswordHash: "synthetic-not-a-login-hash"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	bio := "Private biography"
	if _, err := repo.UpdateProfile(ctx, user.ID, users.UpdateProfileRequest{Bio: &bio}, user.AuthVersion); err != nil {
		t.Fatal(err)
	}
	tokens, err := security.NewTokenService("synthetic-profile-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := authusecase.NewService(repo, auditPasswords{}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithSessions(NewAuthSessionRepository(db))
	login, err := svc.Login(ctx, users.LoginRequest{Email: user.Email, Password: "synthetic-password"})
	if err != nil {
		t.Fatal(err)
	}
	own, err := svc.Me(ctx, user.ID)
	if err != nil || own.Bio == nil || *own.Bio != bio || login.User.Bio == nil || *login.User.Bio != bio {
		t.Fatal("own auth responses lost bio", err)
	}
	account, err := svc.SessionAccount(ctx, login.SessionToken)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(account)
	if err != nil || strings.Contains(string(encoded), `"bio":`) || strings.Contains(string(encoded), bio) {
		t.Fatal("bio leaked through browser account picker", err)
	}
	// Shared history forces anonymization rather than physical removal.
	if err := db.Exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,started_at,finished_at) VALUES(?,?,'Ended',?,'finished',now()-interval '1 hour',now())", uuid.NewString(), user.ID, strings.Repeat("z", 32)).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteAccount(ctx, user.ID, user.PasswordHash, user.AuthVersion); err != nil {
		t.Fatal(err)
	}
	var deleted users.User
	if err := db.Where("id=?", user.ID).Take(&deleted).Error; err != nil {
		t.Fatal(err)
	}
	if deleted.DeletedAt == nil || deleted.Bio != "" {
		t.Fatal("account anonymization retained bio")
	}
}

type accountDeletePasswords struct {
	auditPasswords
	onVerify func()
}

// Verify запускает тестовое действие при проверке пароля перед удалением аккаунта.
//
// @Parameters:
//   - password: Проверяемый пароль.
//   - hash: Хеш для сравнения.
func (p accountDeletePasswords) Verify(password, hash string) (bool, error) {
	p.onVerify()
	return p.auditPasswords.Verify(password, hash)
}

// TestAccountDeletionRechecksAccessAfterPasswordWork проверяет отмену удаления аккаунта и очистки
// данных при изменении прав за время проверки пароля.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAccountDeletionRechecksAccessAfterPasswordWork(t *testing.T) {
	for _, tt := range []struct {
		name, change string
		want         error
	}{
		{"blocked", "UPDATE users SET is_blocked=true,auth_version=auth_version+1", apperrors.ErrAccountBlocked},
		{"changed_version", "UPDATE users SET auth_version=auth_version+1", apperrors.ErrUnauthorized},
		{"ldap_only", `UPDATE platform_settings SET values='{"ldapEnabled":true}'::jsonb WHERE singleton`, apperrors.ErrForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := auditDatabase(t)
			ctx := context.Background()
			repo := NewUserRepository(db)
			user, err := repo.Create(ctx, users.User{ID: uuid.NewString(), Email: "local@example.invalid", PasswordHash: "synthetic-not-a-login-hash", AuthVersion: 7})
			if err != nil {
				t.Fatal(err)
			}
			svc, err := authusecase.NewService(repo, accountDeletePasswords{onVerify: func() {
				if err := db.Exec(tt.change).Error; err != nil {
					t.Fatal(err)
				}
			}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.DeleteAccount(ctx, user.ID, "synthetic-password"); !errors.Is(err, tt.want) {
				t.Errorf("deletion after security change: got %v, want %v", err, tt.want)
			}
			if got, err := repo.GetByID(ctx, user.ID); err != nil || got.Email != user.Email || got.PasswordHash != user.PasswordHash {
				t.Fatal("account was erased after security change", err)
			}
		})
	}
}
