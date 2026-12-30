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
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/media"
	"gorm.io/gorm"
)

// MediaEncryption возвращает состояние шифрования медиапотоков и доступные участнику данные
// комнаты.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - id: идентификатор конференции.
func (r *ConferenceRepository) MediaEncryption(ctx context.Context, user, id string) (media.EncryptionState, error) {
	state := media.EncryptionState{Roster: []media.EncryptedPeer{}, Envelopes: []media.Envelope{}}
	if !media.ValidID(id) {
		return state, apperrors.ErrInvalidInput
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		room, err := findMediaRoom(tx, id, true)
		if err != nil {
			return err
		}
		p, err := findMembership(tx, id, user)
		if err != nil {
			return membershipError(err)
		}
		if p.IsRejectedOrKicked() {
			return apperrors.ErrForbidden
		}
		state.Enabled = encryptedRoom(room)
		if !state.Enabled || !p.CanParticipate() || room.Status == conferences.Scheduled || room.Status == conferences.Finished || room.Status == conferences.Cancelled {
			return nil
		}
		if err = requireMediaAccount(tx, user); err != nil {
			return err
		}
		if _, err = authorizeRoomSession(tx, id, user, false, "", false); err != nil {
			return err
		}
		state, err = mediaRoster(tx, id)
		return err
	})
	return state, err
}

// mediaRoster сверяет упорядоченный состав устройств с сертификатами. При изменении атомарно
// сбрасывает конверт и обновляет версию, даже если состав уже встречался.
//
// @Parameters:
//   - tx: текущая транзакция PostgreSQL.
//   - id: идентификатор конференции.
func mediaRoster(tx *gorm.DB, id string) (media.EncryptionState, error) {
	out := media.EncryptionState{Enabled: true, Roster: []media.EncryptedPeer{}, Envelopes: []media.Envelope{}}
	err := tx.Raw(`SELECT e.user_id,e.device_id,i.root_key,d.public_key,d.certificate,
        e.peer_id,e.ephemeral,e.signature`+activeMediaPeersSQL+" ORDER BY e.peer_id", id).Scan(&out.Roster).Error
	if err != nil {
		return out, err
	}
	data, err := json.Marshal(out.Roster)
	if err != nil {
		return out, err
	}
	digest := sha256.Sum256(data)
	var old []byte
	var e media.Envelope
	err = tx.Raw(`SELECT roster_digest,version,COALESCE(peer_id::text,''),data,signature
        FROM media_e2ee_state WHERE conference_id=?`, id).Row().Scan(&old, &e.Version, &e.PeerID, &e.Data, &e.Signature)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if bytes.Equal(old, digest[:]) {
		out.Version = e.Version
		if e.PeerID != "" {
			out.Envelopes = append(out.Envelopes, e)
		}
		return out, nil
	}
	out.Version = uuid.NewString()
	err = tx.Exec(`INSERT INTO media_e2ee_state(conference_id,version,roster_digest) VALUES(?,?,?)
        ON CONFLICT(conference_id) DO UPDATE SET version=excluded.version,roster_digest=excluded.roster_digest,
            peer_id=NULL,data=NULL,signature=NULL`, id, out.Version, digest[:]).Error
	return out, err
}

// RegisterMediaPeer регистрирует подписанное подключение устройства в защищённой комнате.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - id: идентификатор конференции.
//   - req: подписанные данные медиаподключения.
func (r *ConferenceRepository) RegisterMediaPeer(ctx context.Context, user, id string, req media.PeerRegistration) error {
	if !media.ValidID(id) || !media.ValidID(req.PeerID) || (req.ClientID != "" && !media.ValidID(req.ClientID)) {
		return apperrors.ErrInvalidInput
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		room, err := findMediaRoom(tx, id, true)
		if err != nil {
			return err
		}
		if !encryptedRoom(room) {
			return apperrors.ErrForbidden
		}
		if _, err = authorizeRoomSession(tx, id, user, false, req.ClientID, true); err != nil {
			return err
		}
		d, err := mediaDevice(tx, user, req.DeviceID)
		if err != nil {
			return err
		}
		if !d.VerifyRegistration(id, req) {
			return apperrors.ErrForbidden
		}
		if err = lockMediaPolicy(tx, room); err != nil {
			return err
		}

		// A refresh is idempotent and cannot repurpose another peer's ID.
		update := tx.Exec(`UPDATE media_e2ee_peers SET touched_at=clock_timestamp()
            WHERE conference_id=? AND peer_id=? AND user_id=? AND device_id=? AND ephemeral=? AND signature=?
            AND NOT departed AND touched_at>clock_timestamp()-interval '30 seconds'`, id, req.PeerID, user, req.DeviceID, req.Ephemeral, req.Signature)
		if update.Error != nil || update.RowsAffected == 1 {
			return update.Error
		}
		if room.Kind == "direct_call" {
			// A clientId also occurs in call notifications. Do not treat it
			// as proof of device possession or add a third device to a call.
			var otherDevice bool
			if err = tx.Raw(`SELECT EXISTS(SELECT 1 FROM media_e2ee_peers
				WHERE conference_id=? AND user_id=? AND device_id<>?)`, id, user, d.DeviceID).Row().Scan(&otherDevice); err != nil {
				return err
			}
			if otherDevice {
				return apperrors.ErrForbidden
			}
			// A page reload on the same device supersedes its previous tab.
			if err = tx.Exec(`UPDATE media_e2ee_peers SET departed=true
				WHERE conference_id=? AND user_id=? AND peer_id<>? AND NOT departed`, id, user, req.PeerID).Error; err != nil {
				return err
			}
		}
		var count int
		if err = tx.Raw("SELECT count(*)"+activeMediaPeersSQL, id).Row().Scan(&count); err != nil {
			return err
		}
		if count >= media.MaxPeers {
			return apperrors.ErrConflict
		}
		insert := tx.Exec(`INSERT INTO media_e2ee_peers AS p(conference_id,peer_id,user_id,device_id,ephemeral,signature)
            VALUES(?,?,?,?,?,?) ON CONFLICT(conference_id,peer_id) DO UPDATE SET touched_at=clock_timestamp()
            WHERE NOT p.departed AND p.user_id=excluded.user_id AND p.device_id=excluded.device_id
                AND p.ephemeral=excluded.ephemeral AND p.signature=excluded.signature`, id, req.PeerID, user, d.DeviceID, req.Ephemeral, req.Signature)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected != 1 {
			return apperrors.ErrConflict
		}
		// Even when nobody polled during an expiry, force a new version.
		return tx.Exec("DELETE FROM media_e2ee_state WHERE conference_id=?", id).Error
	})
}

// LeaveMediaPeer исключает медиаподключение из комнаты по подписанному запросу.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - id: идентификатор конференции.
//   - peerID: идентификатор закрываемого медиаподключения.
//   - signature: подпись запроса на выход из комнаты.
func (r *ConferenceRepository) LeaveMediaPeer(ctx context.Context, user, id, peerID string, signature []byte) error {
	if !media.ValidID(id) || !media.ValidID(peerID) {
		return apperrors.ErrInvalidInput
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := findMediaRoom(tx, id, true); err != nil {
			return err
		}
		var deviceID string
		err := tx.Raw("SELECT device_id FROM media_e2ee_peers WHERE conference_id=? AND peer_id=? AND user_id=?", id, peerID, user).Row().Scan(&deviceID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		device, err := mediaDevice(tx, user, deviceID)
		if err != nil {
			return err
		}
		peer := media.EncryptedPeer{Device: device, PeerID: peerID}
		if !peer.VerifyLeave(id, signature) {
			return apperrors.ErrForbidden
		}
		changed := tx.Exec("UPDATE media_e2ee_peers SET departed=true WHERE conference_id=? AND peer_id=? AND NOT departed", id, peerID)
		if changed.Error != nil || changed.RowsAffected == 0 {
			return changed.Error
		}
		return tx.Exec("DELETE FROM media_e2ee_state WHERE conference_id=?", id).Error
	})
}

// PublishMediaEnvelope публикует зашифрованные данные ключа для текущего состава комнаты.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - user: идентификатор пользователя, от имени которого выполняется запрос.
//   - id: идентификатор конференции.
//   - e: подписанный конверт с данными ключа.
func (r *ConferenceRepository) PublishMediaEnvelope(ctx context.Context, user, id string, e media.Envelope) error {
	if !media.ValidID(id) {
		return apperrors.ErrInvalidInput
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		room, err := findMediaRoom(tx, id, true)
		if err != nil {
			return err
		}
		if !encryptedRoom(room) {
			return apperrors.ErrForbidden
		}
		if _, err = authorizeRoomSession(tx, id, user, false, "", false); err != nil {
			return err
		}
		state, err := mediaRoster(tx, id)
		if err != nil {
			return err
		}
		if len(state.Roster) == 0 || state.Version != e.Version {
			return apperrors.ErrConflict
		}
		leader := state.Roster[0]
		if leader.UserID != user || !leader.VerifyEnvelope(id, e) {
			return apperrors.ErrForbidden
		}
		if len(state.Envelopes) != 0 {
			previous := state.Envelopes[0]
			if bytes.Equal(previous.Data, e.Data) && bytes.Equal(previous.Signature, e.Signature) {
				return nil
			}
			return apperrors.ErrConflict
		}
		return tx.Exec(`UPDATE media_e2ee_state SET peer_id=?,data=?,signature=? WHERE conference_id=? AND version=?`, e.PeerID, e.Data, e.Signature, id, e.Version).Error
	})
}
