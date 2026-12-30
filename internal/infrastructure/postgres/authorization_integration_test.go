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
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/users"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	authusecase "github.com/janickiy/meet-space/internal/usecase/auth"
	assets "github.com/janickiy/meet-space/internal/usecase/personal"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// auditDatabase создаёт уникальную схему в явно указанной пустой локальной тестовой базе, применяет
// миграции и удаляет только эту схему при завершении. Файл окружения приложения не загружается.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - throughVersion: Необязательная верхняя граница версий миграций.
func auditDatabase(t *testing.T, throughVersion ...int) *gorm.DB {
	t.Helper()
	raw := os.Getenv("MEETSPACE_AUDIT_POSTGRES_DSN")
	if raw == "" {
		t.Skip("set MEETSPACE_AUDIT_POSTGRES_DSN to a disposable loopback meetspace_audit database")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgres" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || !disposableAuditDatabaseName(u.Path) {
		t.Fatal("audit database must use loopback and an explicit disposable audit database name")
	}
	for key := range u.Query() {
		if key != "sslmode" {
			t.Fatal("audit DSN only allows sslmode; connection overrides are forbidden")
		}
	}
	admin, err := gorm.Open(postgresdriver.Open(raw), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal("cannot open disposable audit database")
	}
	adminSQL, err := admin.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adminSQL.Close() })
	var existing int64
	if err := admin.Raw(`SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname NOT LIKE 'pg_%' AND n.nspname <> 'information_schema'
		AND c.relkind IN ('r', 'p', 'v', 'm', 'f')`).Scan(&existing).Error; err != nil || existing != 0 {
		t.Fatal("audit requires an empty disposable database without user relations")
	}
	schema := "audit_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Errorf("remove audit schema: %v", err)
		}
	})
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	db, err := gorm.Open(postgresdriver.Open(u.String()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal("cannot open audit schema")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if len(throughVersion) > 0 {
		if len(throughVersion) != 1 || (throughVersion[0] != 0 && throughVersion[0] != 49) {
			t.Fatal("fixtures support only an empty schema or the complete historical v49 schema")
		}
		if throughVersion[0] == 49 {
			bootstrapHistoricalDatabase(t, db)
		}
		return db
	}
	if err := RunMigrations(db, filepath.Join("..", "..", "..", "database", "migrations")); err != nil {
		t.Fatal(err)
	}
	return db
}

// disposableAuditDatabaseName проверяет имя временной базы в адресе подключения.
// Разные имена позволяют запускать проверки параллельно при сохранении ограничений на
// пустую базу и локальный адрес.
//
// @Parameters:
//   - path: Путь к базе из URL PostgreSQL.
func disposableAuditDatabaseName(path string) bool {
	return path == "/meetspace_audit" || path == "/audit_backend" || path == "/audit_resources" || path == "/meetspace_ldap_audit" || path == "/meetspace_ldap_e2e"
}

type auditPasswords struct{}

// Hash возвращает фиксированный тестовый хеш без вычисления реального хеша.
//
// @Parameters:
//   - arg1: Пароль тестового пользователя.
func (auditPasswords) Hash(string) (string, error) { return "synthetic-not-a-login-hash", nil }

// Verify проверяет пару синтетического пароля и его хеша.
//
// @Parameters:
//   - password: Проверяемый пароль.
//   - hash: Хеш для сравнения.
func (auditPasswords) Verify(password, hash string) (bool, error) {
	return password == "synthetic-password" && hash == "synthetic-not-a-login-hash", nil
}

// TestAuditSessionRevocation проверяет привязку подписанного JWT к сессии PostgreSQL и отзыв при
// выходе на синтетических данных.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditSessionRevocation(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	user, other := uuid.NewString(), uuid.NewString()
	for _, id := range []string{user, other} {
		if err := db.Create(&users.User{ID: id, Email: id + "@example.invalid", PasswordHash: "synthetic-not-a-login-hash"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	tokens, err := security.NewTokenService("synthetic-audit-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	auth, err := authusecase.NewService(NewUserRepository(db), auditPasswords{}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	auth.WithSessions(NewAuthSessionRepository(db))
	login, err := auth.Login(ctx, users.LoginRequest{Email: user + "@example.invalid", Password: "synthetic-password"})
	if err != nil {
		t.Fatal(err)
	}
	identity, _, session, _, err := auth.VerifyAuthorization(ctx, login.AccessToken)
	if err != nil || identity != user || session == "" {
		t.Fatalf("initial session verification: identity=%q session=%q error=%v", identity, session, err)
	}
	if _, err := auth.Refresh(ctx, login.SessionToken); err != nil {
		t.Fatal(err)
	}
	foreign, err := tokens.IssueSession(other, session)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := auth.VerifyAuthorization(ctx, foreign); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatalf("cross-user session binding error=%v, want unauthorized", err)
	}
	if err := auth.Logout(ctx, login.SessionToken, login.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := auth.VerifyAuthorization(ctx, login.AccessToken); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatalf("revoked access token error=%v, want unauthorized", err)
	}
	if _, err := auth.Refresh(ctx, login.SessionToken); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatalf("revoked refresh cookie error=%v, want unauthorized", err)
	}
}

// TestAuditLegacyRevocationExpiryUpgrade проверяет очистку устаревших отзывов токенов и сохранение
// действующих запретов при обновлении.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditLegacyRevocationExpiryUpgrade(t *testing.T) {
	db := auditDatabase(t, 0)
	if err := RunMigrations(db, copyTableMigrations(t, 106)); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	userID := uuid.NewString()
	if err := db.Create(&users.User{ID: userID, Email: "example@example.invalid", PasswordHash: "synthetic"}).Error; err != nil {
		t.Fatal(err)
	}
	legacyHash := users.TokenDigest("older token")
	if err := db.Exec(`INSERT INTO auth_legacy_tokens(token_hash,user_id,revoked_at) VALUES(?,?,now())`, legacyHash, userID).Error; err != nil {
		t.Fatal(err)
	}
	if err := RunMigrations(db, tableMigrationDirectory()); err != nil {
		t.Fatal(err)
	}
	repo := NewAuthSessionRepository(db)
	if err := db.Exec(`INSERT INTO auth_legacy_tokens(token_hash,user_id,revoked_at,expires_at)
	SELECT lpad(to_hex(i),64,'0'),?,now(),now()-interval '1 hour' FROM generate_series(1,1001) AS i`, userID).Error; err != nil {
		t.Fatal(err)
	}
	liveHash := users.TokenDigest("current token")
	expiry := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	if err := repo.RevokeLegacy(ctx, liveHash, userID, expiry); err != nil {
		t.Fatal(err)
	}
	for _, wantExpired := range []int64{1, 0} {
		if err := repo.PruneExpiredRevocations(ctx); err != nil {
			t.Fatal(err)
		}
		var left int64
		if err := db.Model(&authLegacyToken{}).Where("expires_at < now()").Count(&left).Error; err != nil || left != wantExpired {
			t.Fatalf("expired rows after bounded cleanup = %d, want %d: %v", left, wantExpired, err)
		}
	}
	for _, hash := range []string{liveHash, legacyHash} {
		if err := repo.AuthorizeLegacy(ctx, hash, userID); !errors.Is(err, apperrors.ErrUnauthorized) {
			t.Fatalf("still-revoked row lost during upgrade or cleanup: %v", err)
		}
	}
	var row authLegacyToken
	if err := db.Take(&row, "token_hash=?", liveHash).Error; err != nil || row.ExpiresAt == nil || !row.ExpiresAt.Equal(expiry) {
		t.Fatalf("signed expiry lost: %v", err)
	}
}

// TestAuditRepositoryAuthorization проверяет ограничения владельца и отозванного членства в
// реальных запросах PostgreSQL.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditRepositoryAuthorization(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	owner, member, outsider := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for i, id := range []string{owner, member, outsider} {
		user := users.User{ID: id, Email: []string{"owner@example.invalid", "member@example.invalid", "outsider@example.invalid"}[i], PasswordHash: "synthetic-not-a-login-hash"}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	meeting := uuid.NewString()
	if err := db.Exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,started_at) VALUES(?,?,'Audit meeting',?,'active',now())", meeting, owner, strings.Repeat("a", 32)).Error; err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{owner, member} {
		role := []string{"owner", "participant"}[i]
		if err := db.Exec("INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,admission_state,joined_at) VALUES(?,?,?,'Audit user',?,'joined','admitted',now())", uuid.NewString(), meeting, id, role).Error; err != nil {
			t.Fatal(err)
		}
	}
	recordings := NewConferenceRecordingRepository(db)
	record, _, err := recordings.Start(ctx, owner, meeting, 5)
	if err != nil {
		t.Fatal(err)
	}
	meetingChat := NewChatRepository(db)
	request, fingerprint, err := chat.NormalizeSend(chat.SendRequest{ClientRequestID: uuid.NewString(), Text: "Synthetic private message"})
	if err != nil {
		t.Fatal(err)
	}
	message, _, err := meetingChat.Send(ctx, owner, meeting, request, fingerprint)
	if err != nil {
		t.Fatal(err)
	}

	// checkDenied проверяет, что операция вернула ошибку запрета доступа или отсутствия ресурса.
	//
	// @Parameters:
	//   - t: Объект теста для сообщений об ошибках.
	//   - err: Результат проверки доступа.
	checkDenied := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, apperrors.ErrForbidden) && !errors.Is(err, apperrors.ErrNotFound) {
			t.Fatalf("access error = %v, want forbidden or not found", err)
		}
	}
	t.Run("recording_member_allowed", func(t *testing.T) {
		if _, err := recordings.Accessible(ctx, member, meeting, record.UUID); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("recording_outsider_denied", func(t *testing.T) {
		_, err := recordings.Accessible(ctx, outsider, meeting, record.UUID)
		checkDenied(t, err)
	})
	t.Run("recording_stop_non_owner_denied", func(t *testing.T) {
		_, err := recordings.Stop(ctx, member, meeting, record.UUID)
		checkDenied(t, err)
	})
	t.Run("meeting_outsider_cannot_finish", func(t *testing.T) {
		_, err := NewConferenceRepository(db).Transition(ctx, outsider, meeting, conferences.Finished)
		checkDenied(t, err)
	})
	t.Run("chat_outsider_denied", func(t *testing.T) {
		_, err := meetingChat.List(ctx, outsider, meeting, "", 20)
		checkDenied(t, err)
	})
	t.Run("chat_other_sender_edit_denied", func(t *testing.T) {
		_, err := meetingChat.Edit(ctx, member, meeting, message.ID, chat.EditRequest{Text: "changed"})
		checkDenied(t, err)
	})
	people := NewPersonalRepository(db)
	direct, _, err := people.GetOrCreate(ctx, owner, member)
	if err != nil {
		t.Fatal(err)
	}
	group, _, err := people.CreateGroup(ctx, owner, personal.CreateGroupRequest{ClientRequestID: uuid.NewString(), Name: "Audit group", MemberIDs: []string{member}})
	if err != nil {
		t.Fatal(err)
	}
	for _, conversation := range []personal.Conversation{direct, group} {
		t.Run(conversation.Type+"_outsider_denied", func(t *testing.T) {
			_, err := NewDirectChatRepository(db).List(ctx, outsider, conversation.ID, "", 20)
			checkDenied(t, err)
		})
	}
	t.Run("group_member_cannot_promote_self", func(t *testing.T) {
		_, err := people.ChangeGroupRole(ctx, member, group.ID, member, personal.Admin)
		checkDenied(t, err)
	})
	t.Run("group_avatar_outsider_denied", func(t *testing.T) {
		err := NewPersonalAssetRepository(db).BeginAvatar(ctx, outsider, group.ID, assets.Asset{Version: uuid.NewString()})
		checkDenied(t, err)
	})
	t.Run("attachment_other_owner_denied", func(t *testing.T) {
		a, _, err := meetingChat.InitAttachment(ctx, owner, meeting, chat.InitRequest{ClientRequestID: uuid.NewString(), Filename: "audit.txt", MimeType: "text/plain", Size: 5})
		if err != nil {
			t.Fatal(err)
		}
		_, err = meetingChat.ClaimUpload(ctx, member, meeting, a.ID, uuid.NewString())
		checkDenied(t, err)
		_, err = meetingChat.DownloadAttachment(ctx, outsider, meeting, a.ID)
		checkDenied(t, err)
	})
	t.Run("folder_other_owner_denied", func(t *testing.T) {
		folders := NewFolderRepository(db)
		folder, err := folders.Create(ctx, owner, "Audit folder")
		if err != nil {
			t.Fatal(err)
		}
		_, err = folders.Get(ctx, outsider, folder.ID)
		checkDenied(t, err)
		_, err = folders.Rename(ctx, outsider, folder.ID, "Changed")
		checkDenied(t, err)
	})
	t.Run("group_removed_member_denied", func(t *testing.T) {
		if _, _, err := people.RemoveGroupMember(ctx, owner, group.ID, member); err != nil {
			t.Fatal(err)
		}
		_, err := NewDirectChatRepository(db).List(ctx, member, group.ID, "", 20)
		checkDenied(t, err)
		_, _, err = NewPersonalAssetRepository(db).GroupAttachment(ctx, member, group.ID, uuid.NewString())
		checkDenied(t, err)
	})
	t.Run("kicked_meeting_member_denied", func(t *testing.T) {
		if err := db.Exec("UPDATE conference_participants SET status='kicked',admission_state='kicked' WHERE conference_id=? AND user_id=?", meeting, member).Error; err != nil {
			t.Fatal(err)
		}
		_, err := meetingChat.List(ctx, member, meeting, "", 20)
		checkDenied(t, err)
		_, err = recordings.Accessible(ctx, member, meeting, record.UUID)
		checkDenied(t, err)
	})
}
