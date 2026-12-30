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
	"encoding/json"
	"errors"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"gorm.io/gorm"
)

// conversationEncrypted читает признак шифрования, который остаётся включённым и без активного
// сеанса MLS. Вызывающий код уже удерживает блокировку чата.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - conversationID: идентификатор переписки.
func conversationEncrypted(tx *gorm.DB, conversationID string) (bool, error) {
	var enabled bool
	err := tx.Raw("SELECT e2ee_enabled FROM conversations WHERE id=? AND deleted_at IS NULL", conversationID).Row().Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, apperrors.ErrForbidden
	}
	return enabled, err
}

// lockDirectories блокирует каталоги устройств по порядку UUID. После ожидания ревизии сверяются
// отдельным запросом, чтобы увидеть изменения при READ COMMITTED.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - conversationID: идентификатор переписки.
func lockDirectories(tx *gorm.DB, conversationID string) (int, error) {
	var users []string
	err := tx.Raw(`SELECT i.user_id FROM e2ee_identities i
		JOIN conversation_members m ON m.user_id=i.user_id
		WHERE m.conversation_id=? AND m.left_at IS NULL
		ORDER BY i.user_id FOR SHARE OF i`, conversationID).Scan(&users).Error
	return len(users), err
}

const directoryRevisions = `SELECT jsonb_object_agg(m.user_id, i.revision)
	FROM conversation_members m JOIN users u ON u.id=m.user_id
	LEFT JOIN e2ee_identities i ON i.user_id=m.user_id
	WHERE m.conversation_id=? AND m.left_at IS NULL`

// currentSession находит текущий сеанс MLS данной переписки.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - conversationID: идентификатор переписки.
func currentSession(tx *gorm.DB, conversationID string) (*string, error) {
	var id *string
	err := tx.Raw(`SELECT (SELECT s.id FROM conversations c JOIN e2ee_sessions s ON c.e2ee_session_id=s.id
		WHERE c.id=? AND s.revisions=(`+directoryRevisions+`
			HAVING bool_and(u.guest_conference_id IS NULL AND u.deleted_at IS NULL AND NOT u.is_blocked AND NOT u.ldap_disabled)))`,
		conversationID, conversationID).Row().Scan(&id)
	return id, err
}

// validateE2EESend проверяет отправку или правку после проверки повтора. При отказе изменение
// счётчика поколения откатывается вместе с сообщением.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - conversationID: идентификатор переписки.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - deviceID: идентификатор устройства участника.
//   - sessionID: идентификатор сеанса шифрования переписки.
func validateE2EESend(tx *gorm.DB, conversationID, userID, deviceID, sessionID string) error {
	enabled, err := conversationEncrypted(tx, conversationID)
	if err != nil {
		return err
	}
	if !enabled && deviceID == "" && sessionID == "" {
		return nil
	}
	if !enabled || deviceID == "" || sessionID == "" {
		return apperrors.New(apperrors.ErrConflict, "encryption mode changed")
	}
	if _, err = lockDirectories(tx, conversationID); err != nil {
		return err
	}
	current, err := currentSession(tx, conversationID)
	if err != nil {
		return err
	}
	if current == nil || *current != sessionID {
		return apperrors.New(apperrors.ErrConflict, "encryption session changed")
	}
	var sent int
	err = tx.Raw(`INSERT INTO e2ee_session_senders (session_id,device_id,sent)
		SELECT ?,d.id,1 FROM e2ee_devices d JOIN conversation_members m ON m.user_id=d.user_id
		WHERE d.id=? AND d.user_id=? AND d.revoked_at IS NULL AND m.conversation_id=? AND m.left_at IS NULL
		ON CONFLICT (session_id,device_id) DO UPDATE SET sent=e2ee_session_senders.sent+1
		WHERE e2ee_session_senders.sent<512 RETURNING sent`, sessionID, deviceID, userID, conversationID).Row().Scan(&sent)
	if errors.Is(err, sql.ErrNoRows) {
		return apperrors.ErrForbidden
	}
	if err != nil {
		return err
	}
	if sent == 512 {
		return tx.Exec("UPDATE conversations SET e2ee_session_id=NULL WHERE id=? AND e2ee_session_id=?", conversationID, sessionID).Error
	}
	return nil
}

// EncryptionDirectory возвращает состав чата и сведения об устройствах для установки сеанса MLS.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - conversationID: идентификатор переписки.
func (r *PersonalRepository) EncryptionDirectory(ctx context.Context, userID, conversationID string) (personal.EncryptionDirectory, error) {
	var directory personal.EncryptionDirectory
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repo := NewDirectChatRepository(tx)
		if _, err := repo.authorize(tx, userID, conversationID, false, false); err != nil {
			return err
		}
		if _, err := lockDirectories(tx, conversationID); err != nil {
			return err
		}
		var err error
		directory.Enabled, err = conversationEncrypted(tx, conversationID)
		if err != nil {
			return err
		}
		if directory.Enabled {
			directory.SessionID, err = currentSession(tx, conversationID)
			if err != nil {
				return err
			}
		}
		// Reading/sending in an existing session needs only the public roster.
		directory.Members, err = sessionMembers(tx, conversationID, directory.SessionID == nil)
		return err
	})
	return directory, err
}

// sessionMembers формирует снимок участников, выбирая по индексу следующий свободный пакет ключей
// каждого устройства. При создании сеанса состав проверяется заново.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - conversationID: идентификатор переписки.
//   - includePackages: включать ли доступные одноразовые пакеты ключей устройств.
func sessionMembers(tx *gorm.DB, conversationID string, includePackages bool) ([]personal.SessionMember, error) {
	var rows []struct {
		UserID      string
		RootKey     []byte
		DeviceID    *string
		PublicKey   []byte
		Certificate []byte
		PackageID   *string
		Data        []byte
	}
	// Device names are private to the owner's settings, including in the
	// immutable public roster attached to historical Welcomes.
	err := tx.Raw(`SELECT m.user_id,i.root_key,d.id AS device_id,d.public_key,d.certificate,k.id AS package_id,k.data
		FROM conversation_members m JOIN users u ON u.id=m.user_id
		LEFT JOIN e2ee_identities i ON i.user_id=m.user_id
		LEFT JOIN e2ee_devices d ON d.user_id=m.user_id AND d.revoked_at IS NULL AND u.guest_conference_id IS NULL
			AND u.deleted_at IS NULL AND NOT u.is_blocked AND NOT u.ldap_disabled
		LEFT JOIN LATERAL (
			SELECT id,data FROM e2ee_key_packages WHERE ? AND device_id=d.id AND data IS NOT NULL
				AND created_at > now()-interval '60 days' ORDER BY created_at,id LIMIT 1
		) k ON TRUE
		WHERE m.conversation_id=? AND m.left_at IS NULL ORDER BY m.user_id,d.id`, includePackages, conversationID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	members := make([]personal.SessionMember, 0)
	for _, row := range rows {
		if len(members) == 0 || members[len(members)-1].UserID != row.UserID {
			if row.RootKey == nil {
				row.RootKey = []byte{}
			}
			members = append(members, personal.SessionMember{UserID: row.UserID, DeviceDirectory: personal.DeviceDirectory{RootKey: row.RootKey, Devices: []personal.Device{}}})
		}
		if row.DeviceID == nil {
			continue
		}
		device := personal.Device{UserID: row.UserID, DeviceID: *row.DeviceID, PublicKey: row.PublicKey, Certificate: row.Certificate}
		if row.PackageID != nil {
			device.Package = &personal.KeyPackage{ID: *row.PackageID, Data: row.Data}
		}
		member := &members[len(members)-1]
		member.Devices = append(member.Devices, device)
	}
	return members, nil
}

// CreateEncryptionSession создаёт сеанс MLS для проверенного состава участников чата.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - conversationID: идентификатор переписки.
//   - request: состав устройств и подписанные данные нового сеанса MLS.
func (r *PersonalRepository) CreateEncryptionSession(ctx context.Context, userID, conversationID string, request personal.SessionRequest) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repo := NewDirectChatRepository(tx)
		if err := repo.checkConversationBlock(tx, userID, conversationID); err != nil {
			return err
		}
		if _, err := repo.authorize(tx, userID, conversationID, true, true); err != nil {
			return err
		}
		var allowed, groupOwner bool
		err := tx.Raw(`SELECT c.e2ee_enabled OR c.type='direct' OR m.role IN ('owner','admin'),
			c.type='group' AND m.role='owner'
			FROM conversations c JOIN conversation_members m ON m.conversation_id=c.id
			WHERE c.id=? AND m.user_id=?`, conversationID, userID).Row().Scan(&allowed, &groupOwner)
		if err != nil {
			return err
		}
		if !allowed {
			return apperrors.ErrForbidden
		}
		locked, err := lockDirectories(tx, conversationID)
		if err != nil {
			return err
		}
		current, err := currentSession(tx, conversationID)
		if err != nil {
			return err
		}
		if current != nil {
			return apperrors.New(apperrors.ErrConflict, "encryption session already active")
		}
		members, err := sessionMembers(tx, conversationID, true)
		if err != nil {
			return err
		}
		if locked != len(members) {
			return apperrors.New(apperrors.ErrConflict, "missing encryption devices")
		}
		if err = verifyRoster(members, userID, conversationID, groupOwner, request); err != nil {
			return err
		}

		// All rows selected for this Welcome must still be unused. Consuming
		// them in one transaction also handles competing sessions in other chats.
		packageIDs := make([]string, 0, len(request.Recipients))
		for _, recipient := range request.Recipients {
			packageIDs = append(packageIDs, recipient.PackageID)
		}
		if len(packageIDs) > 0 {
			result := tx.Exec(`UPDATE e2ee_key_packages SET data=NULL WHERE id IN
				(SELECT id FROM e2ee_key_packages WHERE id IN ? AND data IS NOT NULL
				AND created_at > now()-interval '60 days' ORDER BY id FOR UPDATE)`, packageIDs)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(len(packageIDs)) {
				return apperrors.New(apperrors.ErrConflict, "encryption key package was consumed")
			}
		}
		for i := range members {
			for j := range members[i].Devices {
				members[i].Devices[j].Package = nil
			}
		}
		snapshot, err := json.Marshal(members)
		if err != nil {
			return err
		}
		recipients, err := json.Marshal(request.Recipients)
		if err != nil {
			return err
		}
		result := tx.Exec(`INSERT INTO e2ee_sessions(id,conversation_id,device_id,welcome,signature,members,recipients,revisions)
			VALUES (?,?,?,?,?,?::jsonb,?::jsonb,(`+directoryRevisions+`)) ON CONFLICT DO NOTHING`,
			request.SessionID, conversationID, request.DeviceID, request.Welcome, request.Signature, string(snapshot), string(recipients), conversationID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return apperrors.ErrConflict
		}
		return tx.Exec("UPDATE conversations SET e2ee_enabled=true,e2ee_session_id=? WHERE id=?", request.SessionID, conversationID).Error
	})
}

// verifyRoster сверяет заявленный состав сеанса с доступными устройствами и проверяет право
// инициатора.
//
// @Parameters:
//   - members: фактический состав участников и их устройств.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - conversationID: идентификатор переписки.
//   - groupOwner: является ли создатель сеанса владельцем группы.
//   - request: состав устройств и подписанные данные нового сеанса MLS.
func verifyRoster(members []personal.SessionMember, userID, conversationID string, groupOwner bool, request personal.SessionRequest) error {
	var signingKey []byte
	expected := map[string]string{}
	for _, member := range members {
		if len(member.Devices) == 0 {
			return apperrors.New(apperrors.ErrConflict, "missing encryption devices")
		}
		for _, device := range member.Devices {
			if device.DeviceID == request.DeviceID && member.UserID == userID {
				signingKey = device.PublicKey
				continue
			}
			if device.Package == nil {
				return apperrors.New(apperrors.ErrConflict, "encryption key packages exhausted")
			}
			expected[device.DeviceID] = device.Package.ID
		}
	}
	if err := request.Verify(conversationID, signingKey); err != nil {
		return err
	}
	// Only a group consisting solely of the owner's signing device has
	// nobody to welcome. The signed commit is still required above.
	solo := groupOwner && len(members) == 1 && len(members[0].Devices) == 1
	if (!solo && len(expected) == 0) || len(expected) != len(request.Recipients) {
		return apperrors.ErrConflict
	}
	for _, recipient := range request.Recipients {
		if expected[recipient.DeviceID] != recipient.PackageID {
			return apperrors.New(apperrors.ErrConflict, "encryption roster changed")
		}
	}
	return nil
}

// EncryptionSession возвращает сведения о сеансе MLS для данного устройства.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - conversationID: идентификатор переписки.
//   - deviceID: идентификатор устройства участника.
//   - sessionID: идентификатор сеанса шифрования переписки.
func (r *PersonalRepository) EncryptionSession(ctx context.Context, userID, conversationID, deviceID, sessionID string) (personal.Session, error) {
	var session personal.Session
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := NewDirectChatRepository(tx).authorize(tx, userID, conversationID, false, false); err != nil {
			return err
		}
		var members, recipients []byte
		err := tx.Raw(`SELECT s.id,s.device_id,s.welcome,s.signature,s.members,s.recipients
			FROM e2ee_sessions s JOIN e2ee_devices d ON d.id=? AND d.user_id=? AND d.revoked_at IS NULL
			WHERE s.id=? AND s.conversation_id=? AND (s.device_id=d.id OR
				s.recipients @> jsonb_build_array(jsonb_build_object('deviceId',d.id))) FOR SHARE OF d`,
			deviceID, userID, sessionID, conversationID).Row().Scan(&session.SessionID, &session.DeviceID, &session.Welcome, &session.Signature, &members, &recipients)
		if errors.Is(err, sql.ErrNoRows) {
			return apperrors.ErrNotFound
		}
		if err != nil {
			return err
		}
		if err = json.Unmarshal(members, &session.Members); err != nil {
			return err
		}
		return json.Unmarshal(recipients, &session.Recipients)
	})
	return session, err
}
