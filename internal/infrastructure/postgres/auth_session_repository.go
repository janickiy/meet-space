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
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// AuthorizeLegacy сохраняет действительные старые учетные данные, если пользователь не вышел из
// системы в этом браузере.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - hash: Ранее вычисленный дайджест, используемый для проверки подлинности или целостности.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *AuthSessionRepository) AuthorizeLegacy(ctx context.Context, hash, userID string) error {
	var enabled bool
	if err := r.db.WithContext(ctx).Raw("SELECT EXISTS(SELECT 1 FROM users u WHERE u.id=? AND u.deleted_at IS NULL AND u.auth_source='local' AND NOT u.is_blocked AND NOT u.ldap_disabled AND u.auth_invalid_before IS NULL AND (u.guest_conference_id IS NOT NULL OR "+localAuthenticationModeSQL+"))", userID).Scan(&enabled).Error; err != nil {
		return err
	}
	if !enabled {
		return apperrors.ErrUnauthorized
	}
	var legacy authLegacyToken
	err := r.db.WithContext(ctx).Where("token_hash = ?", hash).Take(&legacy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if legacy.UserID != userID || legacy.RevokedAt != nil {
		return apperrors.ErrUnauthorized
	}
	if legacy.SessionID != nil {
		session, err := r.GetByID(ctx, *legacy.SessionID)
		if errors.Is(err, apperrors.ErrNotFound) || err == nil && session.RevokedAt != nil {
			return apperrors.ErrUnauthorized
		}
		return err
	}
	return nil
}

// AuthSessionRepository намеренно не предусматривает тайм-аут простоя или очистку по истечении
// срока действия.
type AuthSessionRepository struct{ db *gorm.DB }

type authSessionToken struct {
	TokenHash string `gorm:"primaryKey"`
	SessionID string
}

type authLegacyToken struct {
	TokenHash string `gorm:"primaryKey"`
	UserID    string
	SessionID *string
	RevokedAt *time.Time
	ExpiresAt *time.Time
}

// NewAuthSessionRepository создает репозиторий сессий аутентификации с зависимостями и
// ограничениями, необходимыми для работы сессий аутентификации.
//
// @Parameters:
//   - db: Database дескриптор, используемый для операции или транзакции.
//
// @returns:
//   - result1: Созданный или загруженный репозиторий сессий аутентификации.
func NewAuthSessionRepository(db *gorm.DB) *AuthSessionRepository {
	return &AuthSessionRepository{db: db.Session(&gorm.Session{Logger: logger.Discard})}
}

// Create сохраняет новую серверную сессию и дайджест секрета обновления, не сохраняя исходный
// секрет обновления.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - session: Постоянное или физическое состояние сессии, определяемое ее типом.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *AuthSessionRepository) Create(ctx context.Context, session users.AuthSession) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return createAuthSession(tx, session)
	})
}

// createAuthSession сохраняет сеанс входа в транзакции с проверкой аккаунта.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - session: создаваемый сеанс входа пользователя.
func createAuthSession(tx *gorm.DB, session users.AuthSession) error {
	if session.ExpectedAuthSource == "ldap" {
		if err := lockLDAPSettings(tx, session.ExpectedLDAPRevision); err != nil {
			return err
		}
	}
	if err := lockSessionAccount(tx, session.UserID, session.CreatedAt, false, &session); err != nil {
		return err
	}
	if err := tx.Create(&session).Error; err != nil {
		return err
	}
	return tx.Create(&authSessionToken{TokenHash: session.TokenHash, SessionID: session.ID}).Error
}

// GetByHash загружает постоянную серверную сессию по дайджесту секрета обновления.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - hash: Ранее вычисленный дайджест, используемый для проверки подлинности или целостности.
//
// @returns:
//   - result1: Результирующая сессия аутентификации.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *AuthSessionRepository) GetByHash(ctx context.Context, hash string) (users.AuthSession, error) {
	var session users.AuthSession
	err := r.db.WithContext(ctx).Model(&users.AuthSession{}).Select("auth_sessions.*").
		Joins("JOIN users u ON u.id=auth_sessions.user_id AND u.deleted_at IS NULL AND NOT u.is_blocked AND NOT u.ldap_disabled AND "+accountAuthenticationModeSQL+" AND (u.auth_invalid_before IS NULL OR auth_sessions.created_at > u.auth_invalid_before)").
		Joins("JOIN auth_session_tokens ON auth_session_tokens.session_id = auth_sessions.id").
		Where("auth_session_tokens.token_hash = ?", hash).Take(&session).Error
	return session, mapNotFound(err)
}

// GetByID загружает постоянный сеанс сервера по его идентификатору.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//
// @returns:
//   - result1: Результирующая сессия аутентификации.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *AuthSessionRepository) GetByID(ctx context.Context, id string) (users.AuthSession, error) {
	var session users.AuthSession
	err := r.db.WithContext(ctx).Model(&users.AuthSession{}).Select("auth_sessions.*").Joins("JOIN users u ON u.id=auth_sessions.user_id AND u.deleted_at IS NULL AND NOT u.is_blocked AND NOT u.ldap_disabled AND "+accountAuthenticationModeSQL+" AND (u.auth_invalid_before IS NULL OR auth_sessions.created_at > u.auth_invalid_before)").Where("auth_sessions.id = ?", id).Take(&session).Error
	return session, mapNotFound(err)
}

// RevokeByHash отзывает постоянный сеанс, соответствующий дайджесту refresh-secret.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - hash: Ранее вычисленный дайджест, используемый для проверки подлинности или целостности.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *AuthSessionRepository) RevokeByHash(ctx context.Context, hash string) error {
	return r.db.WithContext(ctx).Exec(`UPDATE auth_sessions SET revoked_at = COALESCE(revoked_at, now())
  WHERE id IN (SELECT session_id FROM auth_session_tokens WHERE token_hash = ?)`, hash).Error
}

// RevokeByID отзывает только постоянный сеанс, принадлежащий указанной учетной записи и имеющий
// указанный идентификатор.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - userID: Идентификатор действующего аккаунта, используемый для ограничения доступа.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *AuthSessionRepository) RevokeByID(ctx context.Context, id, userID string) error {
	return r.db.WithContext(ctx).Exec(`UPDATE auth_sessions SET revoked_at = COALESCE(revoked_at, now())
  WHERE id = ? AND user_id = ?`, id, userID).Error
}

// Bootstrap — при начальной загрузке сериализуются все параллельные обновления JWT и маркер выхода из
// системы.  Непрозрачные секреты восстановлению не подлежат; для каждого SID используются
// отдельные хэши.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - candidate: Сессия кандидата или запись ICE для проверки перед использованием.
//   - legacyHash: Дайджест устаревшего токена доступа, используемый для проверки на возможность
//     отзыва.
//   - preferredID: При повторном входе в систему через браузер предпочтительнее использовать
//     существующий идентификатор сессии аккаунта.
//
// @returns:
//   - result1: Результирующая сессия аутентификации.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (r *AuthSessionRepository) Bootstrap(ctx context.Context, candidate users.AuthSession, legacyHash, preferredID string) (users.AuthSession, error) {
	var session users.AuthSession
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSessionAccount(tx, candidate.UserID, candidate.CreatedAt, legacyHash != "", nil); err != nil {
			return err
		}
		var legacy authLegacyToken
		if legacyHash != "" {
			legacy = authLegacyToken{TokenHash: legacyHash, UserID: candidate.UserID}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&legacy).Error; err != nil {
				return err
			}
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("token_hash = ?", legacyHash).Take(&legacy).Error; err != nil {
				return err
			}
			if legacy.UserID != candidate.UserID || legacy.RevokedAt != nil {
				return apperrors.ErrUnauthorized
			}
			if legacy.SessionID != nil {
				preferredID = *legacy.SessionID
			}
		}
		if preferredID != "" {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", preferredID).Take(&session).Error; err != nil {
				return mapNotFound(err)
			}
			if session.UserID != candidate.UserID || session.RevokedAt != nil {
				return apperrors.ErrUnauthorized
			}
		} else {
			session = candidate
			if err := tx.Create(&session).Error; err != nil {
				return err
			}
		}
		if legacyHash != "" && legacy.SessionID == nil {
			if err := tx.Model(&authLegacyToken{}).Where("token_hash = ?", legacyHash).Update("session_id", session.ID).Error; err != nil {
				return err
			}
		}
		return tx.Create(&authSessionToken{TokenHash: candidate.TokenHash, SessionID: session.ID}).Error
	})
	return session, err
}

// lockSessionAccount согласует создание сеанса с блокировкой аккаунта, исключая выдачу действующего
// сеанса после запрета входа.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - id: идентификатор пользовательского аккаунта.
//   - created: время создания проверяемого сеанса.
//   - legacy: используется ли токен без идентификатора сеанса.
//   - expected: сведения о ранее проверенной аутентификации или nil.
func lockSessionAccount(tx *gorm.DB, id string, created time.Time, legacy bool, expected *users.AuthSession) error {
	ldapOnly, err := lockAuthenticationMode(tx)
	if err != nil {
		return err
	}
	var user users.User
	err = tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ? AND deleted_at IS NULL", id).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if user.IsLDAP() != ldapOnly {
		return apperrors.ErrUnauthorized
	}
	if expected != nil && expected.ExpectedPasswordHash != "" && user.PasswordHash != expected.ExpectedPasswordHash {
		return apperrors.ErrUnauthorized
	}
	if user.AccessBlocked() || user.GuestConferenceID != nil || user.AuthInvalidBefore != nil && (legacy || !created.After(*user.AuthInvalidBefore)) {
		return apperrors.ErrUnauthorized
	}
	if expected != nil && expected.ExpectedAuthSource != "" && (user.AuthSource != expected.ExpectedAuthSource || user.AuthVersion != expected.ExpectedAuthVersion) {
		return apperrors.ErrUnauthorized
	}
	if user.IsLDAP() {
		if legacy || expected != nil && expected.ExpectedAuthSource != "ldap" {
			return apperrors.ErrUnauthorized
		}

	}
	return nil
}

// RevokeLegacy создаёт неизменяемый маркер отзыва старого токена даже до начала параллельного
// обновления.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - hash: хеш отзываемого токена старого формата.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - expiresAt: момент окончания срока действия отозванного токена.
//
// @returns:
//   - result1: nil в случае успеха или ошибка сохранения маркера отзыва.
func (r *AuthSessionRepository) RevokeLegacy(ctx context.Context, hash, userID string, expiresAt time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Смена режима отзывает SID раньше legacy-токенов. Сначала блокируем настройки,
		// чтобы выход не удерживал legacy-строку, ожидая уже заблокированный SID.
		// Выход разрешён в любом режиме, поэтому проверяем только доступность строки.
		if _, err := lockAuthenticationMode(tx); err != nil {
			return err
		}
		// Блокировка аккаунта и сброс пароля захватывают пользователя до SID и
		// legacy-токена. Не удерживаем legacy-строку, пока они отзывают SID.
		var accountID string
		result := tx.Raw("SELECT id FROM users WHERE id=? FOR SHARE", userID).Scan(&accountID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil // Удаление пользователя уже отозвало все его сессии.
		}
		now := time.Now().UTC()
		legacy := authLegacyToken{TokenHash: hash, UserID: userID, RevokedAt: &now, ExpiresAt: &expiresAt}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&legacy).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("token_hash = ?", hash).Take(&legacy).Error; err != nil {
			return err
		}
		if legacy.UserID != userID {
			return apperrors.ErrUnauthorized
		}
		if err := tx.Model(&authLegacyToken{}).Where("token_hash = ?", hash).Updates(map[string]any{"revoked_at": now, "expires_at": expiresAt}).Error; err != nil {
			return err
		}
		if legacy.SessionID != nil {
			return tx.Exec("UPDATE auth_sessions SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ? AND user_id = ?", now, *legacy.SessionID, userID).Error
		}
		return nil
	})
}

// PruneExpiredRevocations очищает один пакет. Несколько реплик могут выполнять запрос одновременно.
// Строки со сроком, неизвестным до миграции, сохраняются.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (r *AuthSessionRepository) PruneExpiredRevocations(ctx context.Context) error {
	if err := r.db.WithContext(ctx).Exec(`DELETE FROM auth_qr_requests WHERE id IN (
		SELECT id FROM auth_qr_requests WHERE expires_at <= now()
		ORDER BY expires_at LIMIT 1000 FOR UPDATE SKIP LOCKED)`).Error; err != nil {
		return err
	}
	return r.db.WithContext(ctx).Exec(`DELETE FROM auth_legacy_tokens WHERE token_hash IN (
		SELECT token_hash FROM auth_legacy_tokens WHERE revoked_at IS NOT NULL AND expires_at <= ?
		ORDER BY expires_at, token_hash LIMIT 1000 FOR UPDATE SKIP LOCKED)`, time.Now().UTC()).Error
}
