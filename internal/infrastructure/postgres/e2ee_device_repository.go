package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *PersonalRepository) EncryptionDevices(ctx context.Context, userID, sessionID string) (personal.OwnDeviceDirectory, error) {
	out := personal.OwnDeviceDirectory{RootKey: []byte{}, Devices: []personal.OwnDevice{}}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if sessionID != "" {
			var pending bool
			if err := tx.Raw(`SELECT EXISTS (SELECT 1 FROM auth_sessions
				WHERE id=? AND user_id=? AND revoked_at IS NULL AND login_ip IS NOT NULL)`, sessionID, userID).Row().Scan(&pending); err != nil {
				return err
			}
			if pending {
				out.LoginChallenge = personal.DeviceLoginChallenge(sessionID)
			}
		}
		err := tx.Raw("SELECT root_key FROM e2ee_identities WHERE user_id=? FOR SHARE", userID).Row().Scan(&out.RootKey)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Raw(`SELECT d.user_id,d.id AS device_id,d.label,d.public_key,d.certificate,d.revoked_at,
			d.last_login_at, host(d.last_login_ip) AS last_login_ip, d.browser, d.platform,
			(SELECT count(*) FROM e2ee_key_packages k WHERE k.device_id=d.id AND k.data IS NOT NULL
				AND k.created_at > now()-interval '60 days') AS remaining
			FROM e2ee_devices d WHERE d.user_id=? ORDER BY d.created_at,d.id`, userID).Scan(&out.Devices).Error
	})
	return out, err
}

// The first device proving possession of its signing key consumes this
// session's original login details. Concurrent tabs and retries are harmless.
func (r *PersonalRepository) AssociateEncryptionLogin(ctx context.Context, userID, sessionID, deviceID string, signature []byte) error {
	if sessionID == "" {
		return apperrors.ErrForbidden
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var pending bool
		err := tx.Raw(`SELECT login_ip IS NOT NULL FROM auth_sessions
			WHERE id=? AND user_id=? AND revoked_at IS NULL FOR UPDATE`, sessionID, userID).Row().Scan(&pending)
		if errors.Is(err, sql.ErrNoRows) {
			return apperrors.ErrForbidden
		}
		if err != nil {
			return err
		}
		var key []byte
		err = tx.Raw(`SELECT public_key FROM e2ee_devices
			WHERE id=? AND user_id=? AND revoked_at IS NULL FOR UPDATE`, deviceID, userID).Row().Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			return apperrors.ErrForbidden
		}
		if err != nil {
			return err
		}
		if err = personal.VerifyDeviceLogin(userID, deviceID, sessionID, key, signature); err != nil || !pending {
			return err
		}
		// A tab from an older sign-in may finish pairing after a newer one.
		if err = tx.Exec(`UPDATE e2ee_devices d SET last_login_at=s.created_at, last_login_ip=s.login_ip,
			browser=s.login_browser, platform=s.login_platform FROM auth_sessions s
			WHERE s.id=? AND d.id=? AND d.user_id=s.user_id AND (d.last_login_at IS NULL OR d.last_login_at<s.created_at)`,
			sessionID, deviceID).Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE auth_sessions SET login_ip=NULL,login_browser=NULL,login_platform=NULL WHERE id=?", sessionID).Error
	})
}

func (r *PersonalRepository) RegisterEncryptionDevice(ctx context.Context, userID string, req personal.DeviceRegistration) error {
	if err := req.Verify(userID); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize enrollment with account erasure, even if an existing root
		// would make the INSERT below a no-op.
		var ownerID string
		err := tx.Raw(`SELECT id FROM users WHERE id=? AND guest_conference_id IS NULL AND deleted_at IS NULL
			AND NOT is_blocked AND NOT ldap_disabled FOR SHARE`, userID).Row().Scan(&ownerID)
		if errors.Is(err, sql.ErrNoRows) {
			return apperrors.ErrForbidden
		}
		if err != nil {
			return err
		}
		// Pin the first account identity on the server. An ordinary login cannot
		// change it, even if the owner revoked the last enrolled device.
		if err := tx.Exec(`INSERT INTO e2ee_identities(user_id,root_key) VALUES (?,?) ON CONFLICT DO NOTHING`, ownerID, req.RootKey).Error; err != nil {
			return err
		}
		rootKey, err := lockIdentity(tx, userID)
		if err != nil {
			return err
		}
		if !bytes.Equal(rootKey, req.RootKey) {
			return apperrors.New(apperrors.ErrConflict, "encryption identity already exists")
		}
		var active int64
		if err = tx.Table("e2ee_devices").Where("user_id=? AND revoked_at IS NULL", userID).Count(&active).Error; err != nil {
			return err
		}
		if active >= personal.MaxE2EEDevices {
			return apperrors.New(apperrors.ErrConflict, "encryption device limit reached")
		}
		result := tx.Exec(`INSERT INTO e2ee_devices(id,user_id,label,public_key,certificate) VALUES(?,?,?,?,?)
			ON CONFLICT DO NOTHING`, req.DeviceID, userID, req.Label, req.PublicKey, req.Certificate)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return apperrors.ErrConflict
		}
		return insertPackages(tx, req.DeviceID, req.Packages)
	})
}

func lockIdentity(tx *gorm.DB, userID string) ([]byte, error) {
	var key []byte
	err := tx.Raw("SELECT root_key FROM e2ee_identities WHERE user_id=? FOR UPDATE", userID).Row().Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperrors.ErrForbidden
	}
	return key, err
}

func (r *PersonalRepository) AddEncryptionPackages(ctx context.Context, userID, deviceID string, batch personal.PackageBatch) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var key []byte
		err := tx.Raw("SELECT public_key FROM e2ee_devices WHERE user_id=? AND id=? AND revoked_at IS NULL FOR UPDATE", userID, deviceID).Row().Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			return apperrors.ErrForbidden
		}
		if err != nil {
			return err
		}
		if err = batch.Verify(userID, deviceID, key); err != nil {
			return err
		}
		if err = tx.Exec("UPDATE e2ee_key_packages SET data=NULL WHERE device_id=? AND data IS NOT NULL AND created_at<=now()-interval '60 days'", deviceID).Error; err != nil {
			return err
		}
		var remaining int64
		if err = tx.Table("e2ee_key_packages").Where("device_id=? AND data IS NOT NULL", deviceID).Count(&remaining).Error; err != nil {
			return err
		}
		if remaining+int64(len(batch.Packages)) > personal.MaxE2EEPackages {
			return apperrors.New(apperrors.ErrConflict, "encryption key package limit reached")
		}
		return insertPackages(tx, deviceID, batch.Packages)
	})
}

func insertPackages(tx *gorm.DB, deviceID string, packages []personal.KeyPackage) error {
	rows := make([]map[string]any, 0, len(packages))
	for _, pkg := range packages {
		digest := sha256.Sum256(pkg.Data)
		rows = append(rows, map[string]any{"id": pkg.ID, "device_id": deviceID, "digest": digest[:], "data": pkg.Data})
	}
	result := tx.Table("e2ee_key_packages").Clauses(clause.OnConflict{DoNothing: true}).Create(&rows)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(packages)) {
		return apperrors.New(apperrors.ErrConflict, "encryption key package already registered")
	}
	return nil
}

func (r *PersonalRepository) RevokeEncryptionDevice(ctx context.Context, userID, deviceID string, signature []byte) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rootKey, err := lockIdentity(tx, userID)
		if err != nil {
			return err
		}
		if err = personal.VerifyDeviceRevocation(userID, deviceID, rootKey, signature); err != nil {
			return err
		}
		result := tx.Exec(`UPDATE e2ee_devices SET revoked_at=clock_timestamp(),
			last_login_at=NULL,last_login_ip=NULL,browser=NULL,platform=NULL
			WHERE id=? AND user_id=? AND revoked_at IS NULL`, deviceID, userID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return apperrors.ErrNotFound
		}
		// Invalidate outstanding QR replies. Root-signed backups and recovery
		// records remain available even after the last device is revoked.
		if err = tx.Exec("DELETE FROM auth_qr_requests WHERE user_id=? AND device_id=?", userID, deviceID).Error; err != nil {
			return err
		}
		if err = tx.Exec(`UPDATE e2ee_sync SET data=NULL,signature=NULL WHERE user_id=? AND device_id=?
			AND kind IN ('pair','transfer') AND data IS NOT NULL`, userID, deviceID).Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE e2ee_key_packages SET data=NULL WHERE device_id=? AND data IS NOT NULL", deviceID).Error
	})
}

// The account and group memberships are already locked. Keep only the revoked
// public identities needed for shared history. Never retain device names or
// unused KeyPackages after account deletion.
func eraseEncryptionDevices(tx *gorm.DB, userID string) error {
	var shared bool
	err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM conversation_members WHERE user_id=?)
		FROM e2ee_identities WHERE user_id=? FOR UPDATE`, userID, userID).Row().Scan(&shared)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = tx.Exec("DELETE FROM auth_qr_requests WHERE user_id=?", userID).Error; err != nil {
		return err
	}
	if err = tx.Exec("DELETE FROM e2ee_sync WHERE user_id=?", userID).Error; err != nil {
		return err
	}
	if err = tx.Exec(`UPDATE e2ee_devices SET label='Удалённый аккаунт',
		last_login_at=NULL,last_login_ip=NULL,browser=NULL,platform=NULL,
		revoked_at=coalesce(revoked_at,clock_timestamp()) WHERE user_id=?`, userID).Error; err != nil {
		return err
	}
	if shared {
		return tx.Exec(`UPDATE e2ee_key_packages k SET data=NULL FROM e2ee_devices d
			WHERE d.user_id=? AND k.device_id=d.id AND k.data IS NOT NULL`, userID).Error
	}
	if err = tx.Exec(`DELETE FROM e2ee_key_packages k USING e2ee_devices d WHERE d.user_id=? AND k.device_id=d.id`, userID).Error; err != nil {
		return err
	}
	if err = tx.Exec("DELETE FROM e2ee_devices WHERE user_id=?", userID).Error; err != nil {
		return err
	}
	return tx.Exec("DELETE FROM e2ee_identities WHERE user_id=?", userID).Error
}
