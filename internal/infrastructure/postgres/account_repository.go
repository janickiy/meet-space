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

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DeleteAccount атомарно удаляет учетные данные и персональные настройки.  Общая история
// сохраняет анонимную ссылку, поэтому сообщения других участников не удаляются.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - verifiedHash: Ранее проверенный хэш пароля, используемый для защиты от
//     несанкционированного удаления учетной записи.
//   - expectedAuthVersion: версия доступа к аккаунту до проверки пароля.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *UserRepository) DeleteAccount(ctx context.Context, id, verifiedHash string, expectedAuthVersion int64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := requireLocalAuthentication(tx); err != nil {
			return err
		}
		var user users.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND deleted_at IS NULL AND guest_conference_id IS NULL", id).Take(&user).Error; err != nil {
			return mapNotFound(err)
		}
		if user.AccessBlocked() {
			return apperrors.ErrAccountBlocked
		}
		if user.AuthVersion != expectedAuthVersion {
			return apperrors.ErrUnauthorized
		}
		if user.IsLDAP() || user.PasswordHash != verifiedHash {
			return apperrors.ErrConflict
		}
		var blocked bool
		if err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM direct_calls WHERE (caller_user_id=? OR callee_user_id=?) AND status IN ('ringing','accepted'))
 OR EXISTS(SELECT 1 FROM participant_sessions s JOIN conference_participants p ON p.id=s.participant_id WHERE p.user_id=? AND s.status='connected')`, id, id, id).Scan(&blocked).Error; err != nil {
			return err
		}
		if blocked {
			return apperrors.New(apperrors.ErrConflict, "leave active calls before deleting account")
		}
		if err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM conversations c JOIN conversation_members m ON m.conversation_id=c.id WHERE m.user_id=? AND m.role='owner' AND m.left_at IS NULL AND c.deleted_at IS NULL)
 OR EXISTS(SELECT 1 FROM conferences WHERE owner_id=? AND status IN ('created','scheduled','active'))`, id, id).Scan(&blocked).Error; err != nil {
			return err
		}
		if blocked {
			return apperrors.New(apperrors.ErrConflict, "transfer group ownership and close meetings before deleting account")
		}
		for _, table := range []string{"auth_legacy_tokens", "auth_sessions"} {
			if err := tx.Table(table).Where("user_id=?", id).Update("revoked_at", gorm.Expr("COALESCE(revoked_at,clock_timestamp())")).Error; err != nil {
				return err
			}
		}
		// При удалении сопоставлений с календарями сначала сохраняется их FK, а затем удаляются
		// зашифрованные учетные данные.
		if err := tx.Exec(`DELETE FROM calendar_event_mappings WHERE connection_id IN (SELECT id FROM calendar_connections WHERE user_id=?)`, id).Error; err != nil {
			return err
		}
		for _, table := range []string{"user_avatars", "calendar_oauth_states", "calendar_connections", "push_devices", "notification_preferences", "integration_deliveries", "notifications", "notification_jobs", "folders"} {
			if err := tx.Exec("DELETE FROM "+table+" WHERE user_id=?", id).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec("DELETE FROM safety_user_blocks WHERE blocker_user_id=? OR blocked_user_id=?", id, id).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM safety_reports WHERE reporter_user_id=?", id).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM background_jobs WHERE user_id=?", id).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE conference_invitations SET email='deleted.'||id::text||'@invalid',status='skipped',error_code='account_deleted' WHERE user_id=? OR email=?`, id, user.Email).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE conference_participants SET display_name='Удалённый аккаунт',status='left' WHERE user_id=?`, id).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE conversation_members SET left_at=clock_timestamp(),notifications_enabled=false WHERE user_id=? AND role<>'owner' AND conversation_id IN (SELECT id FROM conversations WHERE type='group')`, id).Error; err != nil {
			return err
		}
		if err := eraseEncryptionDevices(tx, id); err != nil {
			return err
		}
		// Пустые учетные записи физически удаляются. Аккаунты, на которые ссылается общая
		// история, становятся анонимными «захоронениями»: от них не остается ни адреса
		// электронной почты, ни пароля, ни имени, ни логина.
		if err := tx.SavePoint("account_erasure").Error; err != nil {
			return err
		}
		err := tx.Exec("DELETE FROM users WHERE id=?", id).Error
		if err == nil {
			return nil
		}
		var state interface {
			// SQLState возвращает код PostgreSQL SQLSTATE, используемый для классификации
			// ошибок, связанных с нарушением ограничений базы данных.
			//
			// @returns:
			//   - result1: Пятизначный код ошибки PostgreSQL SQLSTATE.
			SQLState() string
		}
		if !errors.As(err, &state) || state.SQLState() != "23503" {
			return err
		}
		if err := tx.RollbackTo("account_erasure").Error; err != nil {
			return err
		}
		return tx.Table("users").Where("id=?", id).Updates(map[string]any{"email": "deleted." + id + "@invalid", "password_hash": "", "deleted_at": gorm.Expr("clock_timestamp()"), "display_name": "Удалённый аккаунт", "bio": "", "is_admin": false, "avatar_version": nil}).Error
	})
}
