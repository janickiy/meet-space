package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"gorm.io/gorm"
)

func (r *PersonalRepository) ListEncryptionSync(ctx context.Context, userID string, kind personal.SyncKind) ([]personal.SyncRecord, error) {
	if kind.RecordLimit() == 0 || kind == personal.SyncPair || kind == personal.SyncTransfer {
		return nil, apperrors.ErrInvalidInput
	}
	items := []personal.SyncRecord{}
	err := r.db.WithContext(ctx).Raw(`SELECT id,device_id,revision,updated_at FROM e2ee_sync
		WHERE user_id=? AND kind=? AND data IS NOT NULL ORDER BY updated_at DESC,id`, userID, kind).Scan(&items).Error
	return items, err
}

func (r *PersonalRepository) EncryptionSync(ctx context.Context, userID string, kind personal.SyncKind, id string) (personal.SyncRecord, error) {
	var item personal.SyncRecord
	if !kind.ValidID(id) {
		return item, apperrors.ErrInvalidInput
	}
	query := `SELECT id,device_id,revision,updated_at,data,signature FROM e2ee_sync
		WHERE user_id=? AND kind=? AND id=? AND data IS NOT NULL`
	if kind == personal.SyncPair {
		// Lock before returning the old payload. Only one concurrent poll can
		// consume it. Expired and revoked responses are discarded unseen.
		query = `WITH candidate AS (
			SELECT * FROM e2ee_sync WHERE user_id=? AND kind=? AND id=? AND data IS NOT NULL FOR UPDATE
		), consumed AS (
			UPDATE e2ee_sync s SET data=NULL, signature=NULL FROM candidate c
			WHERE (s.user_id,s.kind,s.id)=(c.user_id,c.kind,c.id) RETURNING c.*
		)
		SELECT c.id,c.device_id,c.revision,c.updated_at,c.data,c.signature FROM consumed c
		JOIN e2ee_devices d ON d.id=c.device_id AND d.user_id=c.user_id
		WHERE c.updated_at > clock_timestamp()-interval '5 minutes' AND d.revoked_at IS NULL`
	} else if kind == personal.SyncTransfer {
		// Interruptions are recoverable until the receiver signs deletion.
		query = `SELECT s.id,s.device_id,s.revision,s.updated_at,s.data,s.signature FROM e2ee_sync s
			JOIN e2ee_devices d ON d.id=s.device_id AND d.user_id=s.user_id
			WHERE s.user_id=? AND s.kind=? AND s.id=? AND s.data IS NOT NULL AND d.revoked_at IS NULL
			AND s.updated_at > clock_timestamp()-interval '15 minutes'`
	}
	result := r.db.WithContext(ctx).Raw(query, userID, kind, id).Scan(&item)
	if result.Error == nil && result.RowsAffected == 0 {
		return item, apperrors.ErrNotFound
	}
	return item, result.Error
}

// Serialize all writes and quota checks for one account with device revocation
// and erasure. Only a currently enrolled device may use the pinned root key.
func authorizeSync(tx *gorm.DB, userID string, kind personal.SyncKind, id, data string, proof personal.SyncProof) error {
	rootKey, err := lockIdentity(tx, userID)
	if err != nil {
		return err
	}
	var deviceKey []byte
	err = tx.Raw(`SELECT public_key FROM e2ee_devices WHERE user_id=? AND id=? AND revoked_at IS NULL`,
		userID, proof.DeviceID).Row().Scan(&deviceKey)
	if errors.Is(err, sql.ErrNoRows) {
		return apperrors.ErrForbidden
	}
	if err != nil {
		return err
	}
	return proof.Verify(userID, kind, id, data, rootKey, deviceKey)
}

func (r *PersonalRepository) PutEncryptionSync(ctx context.Context, userID string, kind personal.SyncKind, id string, req personal.SyncWrite) error {
	if err := req.Validate(kind, id); err != nil {
		return err
	}
	data, err := req.Decode(kind)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := authorizeSync(tx, userID, kind, id, req.Data, req.SyncProof); err != nil {
			return err
		}
		if kind == personal.SyncPair || kind == personal.SyncTransfer {
			if err := tx.Exec(`UPDATE e2ee_sync SET data=NULL,signature=NULL WHERE user_id=? AND kind=? AND `+expiredTransientSync, userID, kind).Error; err != nil {
				return err
			}
		}
		var count, size int64
		err := tx.Raw(`SELECT count(*),coalesce(sum(octet_length(data)),0) FROM e2ee_sync
			WHERE user_id=? AND kind=? AND data IS NOT NULL AND id<>?`, userID, kind, id).Row().Scan(&count, &size)
		if err != nil {
			return err
		}
		size += int64(len(data))
		if count >= kind.RecordLimit() || (kind == personal.SyncChunk && size > personal.MaxSyncChunkTotal) ||
			(kind == personal.SyncTransfer && size > personal.MaxSyncTransferTotal) {
			return apperrors.New(apperrors.ErrConflict, "encrypted storage limit reached")
		}

		var result *gorm.DB
		if req.Revision == 1 {
			result = tx.Exec(`INSERT INTO e2ee_sync(user_id,kind,id,device_id,revision,data,signature)
				VALUES(?,?,?,?,1,?,?) ON CONFLICT DO NOTHING`, userID, kind, id, req.DeviceID, data, req.Signature)
		} else if kind == personal.SyncBackup {
			result = tx.Exec(`UPDATE e2ee_sync SET data=?,signature=?,revision=?,updated_at=clock_timestamp()
				WHERE user_id=? AND kind=? AND id=? AND device_id=? AND revision=? AND data IS NOT NULL`,
				data, req.Signature, req.Revision, userID, kind, id, req.DeviceID, req.Revision-1)
		} else {
			return apperrors.ErrConflict
		}
		return syncMutationResult(result)
	})
}

func (r *PersonalRepository) DeleteEncryptionSync(ctx context.Context, userID string, kind personal.SyncKind, id string, proof personal.SyncProof) error {
	if err := proof.Validate(kind, id); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := authorizeSync(tx, userID, kind, id, "", proof); err != nil {
			return err
		}
		return syncMutationResult(tx.Exec(`UPDATE e2ee_sync SET data=NULL,signature=NULL
			WHERE user_id=? AND kind=? AND id=? AND revision=? AND data IS NOT NULL`, userID, kind, id, proof.Revision))
	})
}

func syncMutationResult(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return apperrors.ErrConflict
	}
	return nil
}

const expiredTransientSync = `data IS NOT NULL AND kind IN ('pair','transfer')
	AND updated_at<=now()-interval '5 minutes'
	AND (kind='pair' OR updated_at<=now()-interval '15 minutes')`

// Erase expired payloads even if the account never signs in again. Tombstones
// prevent replayed signatures from reviving a transferred history.
func (r *PersonalRepository) PruneExpiredEncryptionSync(ctx context.Context) error {
	return r.db.WithContext(ctx).Exec(`WITH expired AS (
		SELECT user_id,kind,id FROM e2ee_sync WHERE ` + expiredTransientSync + `
		ORDER BY updated_at LIMIT 256 FOR UPDATE SKIP LOCKED
	) UPDATE e2ee_sync s SET data=NULL,signature=NULL FROM expired e
	  WHERE (s.user_id,s.kind,s.id)=(e.user_id,e.kind,e.id)`).Error
}
