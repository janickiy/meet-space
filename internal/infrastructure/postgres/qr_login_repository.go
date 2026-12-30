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
	"database/sql"
	"errors"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
)

// StartQR сохраняет ограниченный по времени запрос на вход по QR-коду.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - q: подписанный запрос нового устройства.
func (r *AuthSessionRepository) StartQR(ctx context.Context, origin string, q users.QRRequest) error {
	result := r.db.WithContext(ctx).Exec(`INSERT INTO auth_qr_requests (id, nonce, origin, public_key, offer, signature)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (id) DO NOTHING`, q.ID, q.Nonce, origin, q.PublicKey, q.Offer, q.Signature)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return apperrors.ErrConflict
	}
	return nil
}

// LoadQR загружает состояние запроса на вход для указанного адреса сервера.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - id: идентификатор запроса на вход по QR-коду.
func (r *AuthSessionRepository) LoadQR(ctx context.Context, origin, id string) (users.QRState, error) {
	var q users.QRState
	err := r.db.WithContext(ctx).Raw(`SELECT id, nonce, public_key, offer, signature,
		COALESCE(user_id::text,''), COALESCE(session_id::text,''), COALESCE(device_id::text,''),
		COALESCE(approval,''), device_signature, root_signature FROM auth_qr_requests
		WHERE id = ? AND origin = ? AND expires_at > clock_timestamp()`, id, origin).Row().Scan(
		&q.ID, &q.Nonce, &q.PublicKey, &q.Offer, &q.Signature, &q.UserID, &q.SessionID,
		&q.Pair.DeviceID, &q.Pair.Data, &q.Pair.Signature, &q.Pair.RootSignature)
	if errors.Is(err, sql.ErrNoRows) {
		return users.QRState{}, apperrors.ErrNotFound
	}
	if err != nil {
		return users.QRState{}, err
	}
	return q, q.QRStart.Verify(origin)
}

// checkQRSource проверяет сертификат устройства, полномочия, исходный сеанс и привязку к каталогу в
// рамках одной транзакции. Блокировки согласуют вход с выходом из сеанса, блокировкой аккаунта и
// отзывом устройства.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - q: состояние запроса на вход по QR-коду.
func checkQRSource(tx *gorm.DB, origin string, q users.QRState) (string, error) {
	var rootKey, deviceKey, certificate []byte
	var externalID string
	err := tx.Raw(`SELECT i.root_key, d.public_key, d.certificate, COALESCE(l.external_id,'')
		FROM users u JOIN auth_sessions s ON s.user_id = u.id
		JOIN e2ee_identities i ON i.user_id = u.id JOIN e2ee_devices d ON d.user_id = u.id
		LEFT JOIN ldap_identities l ON l.user_id = u.id AND u.auth_source='ldap'
		WHERE u.id = ? AND s.id = ? AND d.id = ? AND d.revoked_at IS NULL AND s.revoked_at IS NULL
		AND u.deleted_at IS NULL AND u.guest_conference_id IS NULL AND NOT u.is_blocked AND NOT u.ldap_disabled
		AND (u.auth_invalid_before IS NULL OR s.created_at > u.auth_invalid_before) AND `+accountAuthenticationModeSQL+`
		FOR SHARE OF u, s, i, d`, q.UserID, q.SessionID, q.Pair.DeviceID).Row().Scan(&rootKey, &deviceKey, &certificate, &externalID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", apperrors.ErrForbidden
	}
	if err != nil {
		return "", err
	}
	if err := personal.VerifyDeviceCertificate(q.UserID, q.Pair.DeviceID, deviceKey, rootKey, certificate); err != nil {
		return "", err
	}
	return externalID, q.VerifyApproval(origin, deviceKey, rootKey)
}

// CheckQRSource повторно проверяет полномочия устройства и аккаунта, одобривших вход по QR-коду.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - q: состояние запроса на вход по QR-коду.
func (r *AuthSessionRepository) CheckQRSource(ctx context.Context, origin string, q users.QRState) (string, error) {
	return checkQRSource(r.db.WithContext(ctx), origin, q)
}

// ApproveQR фиксирует одобрение запроса на вход доверенным устройством.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - q: состояние запроса на вход по QR-коду.
func (r *AuthSessionRepository) ApproveQR(ctx context.Context, origin string, q users.QRState) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := checkQRSource(tx, origin, q); err != nil {
			return err
		}
		result := tx.Exec(`UPDATE auth_qr_requests
			SET user_id = ?, session_id = ?, device_id = ?, approval = ?, device_signature = ?, root_signature = ?
			WHERE id = ? AND origin = ? AND nonce = ? AND user_id IS NULL AND expires_at > clock_timestamp()`,
			q.UserID, q.SessionID, q.Pair.DeviceID, q.Pair.Data, q.Pair.Signature, q.Pair.RootSignature, q.ID, origin, q.Nonce)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return apperrors.ErrConflict
		}
		return nil
	})
}

// CreateQRSession атомарно создаёт сеанс и погашает одноразовое подтверждение входа. При сбое
// откатывает обе операции, включая сохранение хеша токена обновления.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - q: состояние запроса на вход по QR-коду.
//   - externalID: неизменяемый идентификатор пользователя в корпоративном каталоге.
//   - session: создаваемый сеанс входа пользователя.
func (r *AuthSessionRepository) CreateQRSession(ctx context.Context, origin string, q users.QRState, externalID string, session users.AuthSession) error {
	if session.UserID != q.UserID {
		return apperrors.ErrForbidden
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := createAuthSession(tx, session); err != nil {
			return err
		}
		currentID, err := checkQRSource(tx, origin, q)
		if err != nil {
			return err
		}
		if currentID != externalID || (session.ExpectedAuthSource == "ldap" && externalID == "") {
			return apperrors.ErrForbidden
		}
		result := tx.Exec(`DELETE FROM auth_qr_requests WHERE id = ? AND nonce = ? AND origin = ?
			AND user_id = ? AND session_id = ? AND device_id = ? AND device_signature = ? AND root_signature = ?
			AND expires_at > clock_timestamp()`, q.ID, q.Nonce, origin, q.UserID, q.SessionID, q.Pair.DeviceID, q.Pair.Signature, q.Pair.RootSignature)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return apperrors.ErrNotFound
		}
		return nil
	})
}
