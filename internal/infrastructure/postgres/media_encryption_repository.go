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
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/media"
	"gorm.io/gorm"
)

const mediaAccountSQL = `u.guest_conference_id IS NULL AND u.deleted_at IS NULL
    AND NOT u.is_blocked AND NOT u.ldap_disabled AND ` + accountAuthenticationModeSQL

// requireMediaAccount проверяет доступ аккаунта к операциям с защищёнными медиаданными.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
func requireMediaAccount(tx *gorm.DB, user string) error {
	var ok bool
	if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM users u WHERE u.id=? AND "+mediaAccountSQL+")", user).Row().Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return apperrors.ErrForbidden
	}
	return nil
}

// mediaDevice находит подтверждённое устройство пользователя для работы с медиа.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - id: идентификатор устройства.
func mediaDevice(tx *gorm.DB, user, id string) (media.Device, error) {
	var d media.Device
	if !media.ValidID(id) {
		return d, apperrors.ErrInvalidInput
	}
	result := tx.Raw(`SELECT d.user_id,d.id AS device_id,i.root_key,d.public_key,d.certificate
        FROM e2ee_devices d JOIN e2ee_identities i ON i.user_id=d.user_id
        JOIN users u ON u.id=d.user_id
        WHERE d.user_id=? AND d.id=? AND d.revoked_at IS NULL AND `+mediaAccountSQL+` FOR SHARE OF d`, user, id).Scan(&d)
	if result.Error != nil {
		return d, result.Error
	}
	if result.RowsAffected != 1 {
		return d, apperrors.ErrForbidden
	}
	return d, nil
}

// encryptedRoom определяет, требуется ли шифрование для комнаты или личного звонка.
//
// @Parameters:
//   - room: сохранённое состояние комнаты.
func encryptedRoom(room conferences.Conference) bool {
	return room.MediaE2EE || room.Kind == "direct_call"
}

// lockMediaPolicy блокирует строку комнаты на время выбора режима шифрования, допуска участников
// или начала записи.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - room: сохранённое состояние комнаты.
func lockMediaPolicy(tx *gorm.DB, room conferences.Conference) error {
	if room.MediaPolicyLocked {
		return nil
	}
	return tx.Exec("UPDATE conferences SET media_policy_locked=true WHERE id=?", room.ID).Error
}

// SetMediaEncryption меняет режим сквозного шифрования медиапотоков конференции.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - id: идентификатор конференции.
//   - enabled: требуется ли сквозное шифрование медиапотоков.
func (r *ConferenceRepository) SetMediaEncryption(ctx context.Context, user, id string, enabled bool) error {
	if !media.ValidID(id) {
		return apperrors.ErrInvalidInput
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		room, err := findMediaRoom(tx, id, true)
		if err != nil {
			return err
		}
		if room.OwnerID != user || room.Kind != "meeting" {
			return apperrors.ErrForbidden
		}
		if err = requireMediaAccount(tx, user); err != nil {
			return err
		}
		if room.MediaPolicyLocked || (room.Status != conferences.Scheduled && room.Status != conferences.Created) {
			return apperrors.ErrConflict
		}
		return tx.Exec("UPDATE conferences SET media_e2ee=?,updated_at=clock_timestamp() WHERE id=?", enabled, id).Error
	})
}

const activeMediaPeersSQL = ` FROM media_e2ee_peers e
    JOIN conference_participants p ON p.conference_id=e.conference_id AND p.user_id=e.user_id
    JOIN e2ee_devices d ON d.id=e.device_id AND d.user_id=e.user_id
    JOIN e2ee_identities i ON i.user_id=d.user_id
    JOIN users u ON u.id=e.user_id
    WHERE e.conference_id=? AND NOT e.departed AND e.touched_at>statement_timestamp()-interval '30 seconds'
        AND p.status='joined' AND p.admission_state='admitted' AND d.revoked_at IS NULL
        AND NOT EXISTS (SELECT 1 FROM conference_chat_preferences pref
            WHERE pref.conference_id=e.conference_id AND pref.user_id=e.user_id AND pref.left_at IS NOT NULL)
        AND ` + mediaAccountSQL

// LockMediaEncryption проверяет участника и фиксирует режим шифрования комнаты при подключении к
// медиасерверу.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - b: связь медиаподключения с участником и конференцией.
func (r *ConferenceRepository) LockMediaEncryption(ctx context.Context, b media.Binding) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		room, err := findMediaRoom(tx, b.ConferenceID, true)
		if err != nil {
			return err
		}
		if encryptedRoom(room) != b.E2EE {
			return apperrors.ErrForbidden
		}
		participant, err := authorizeRoomSession(tx, room.ID, b.UserID, false, "", false)
		if err != nil {
			return err
		}
		if participant.ID != b.ParticipantID {
			return apperrors.ErrForbidden
		}
		if b.E2EE {
			if !media.ValidID(b.E2EEPeerID) {
				return apperrors.ErrForbidden
			}
			var ok bool
			if err = tx.Raw("SELECT EXISTS(SELECT 1"+activeMediaPeersSQL+" AND e.user_id=? AND e.peer_id=?)", room.ID, b.UserID, b.E2EEPeerID).Row().Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return apperrors.ErrForbidden
			}
		}
		return lockMediaPolicy(tx, room)
	})
}
