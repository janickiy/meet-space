package personal

import (
	"crypto/ed25519"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

type SyncKind string

const (
	SyncPair             SyncKind = "pair"
	SyncTransfer         SyncKind = "transfer"
	MaxSyncTransferTotal          = 64 << 20
	SyncRecovery         SyncKind = "recovery"
	SyncBackup           SyncKind = "backup"
	SyncChunk            SyncKind = "chunk"
	MaxSyncChunkTotal             = 40 << 20
)

func (k SyncKind) RecordLimit() int64 {
	switch k {
	case SyncPair:
		return 8
	case SyncRecovery:
		return 5
	case SyncBackup:
		return 10
	case SyncChunk, SyncTransfer:
		return 128
	default:
		return 0
	}
}

func (k SyncKind) ValidID(id string) bool {
	return k.RecordLimit() > 0 && validEncryptionID(id)
}

type SyncRecord struct {
	ID        string    `json:"id"`
	DeviceID  string    `json:"deviceId"`
	Revision  int64     `json:"revision"`
	UpdatedAt time.Time `json:"updatedAt"`
	Data      []byte    `json:"data,omitempty"`
	Signature []byte    `json:"signature,omitempty"`
}

type SyncProof struct {
	DeviceID  string `json:"deviceId"`
	Revision  int64  `json:"revision"`
	Signature []byte `json:"signature"`
}

type SyncWrite struct {
	SyncProof
	Data string `json:"data"`
}

// Require a canonical padded base64 transcript. Strict still accepts newlines.
func (w SyncWrite) Decode(kind SyncKind) ([]byte, error) {
	limit := 8 << 10
	if kind == SyncBackup || kind == SyncChunk || kind == SyncTransfer {
		limit = 640 << 10
	}
	if len(w.Data) == 0 || len(w.Data) > base64.StdEncoding.EncodedLen(limit) || strings.ContainsAny(w.Data, "\r\n") {
		return nil, apperrors.ErrInvalidInput
	}
	data, err := base64.StdEncoding.Strict().DecodeString(w.Data)
	if err != nil || len(data) > limit {
		return nil, apperrors.ErrInvalidInput
	}
	return data, nil
}

func (p SyncProof) Validate(kind SyncKind, id string) error {
	if !kind.ValidID(id) || !validEncryptionID(p.DeviceID) || p.Revision < 1 || p.Revision > 1<<53-1 ||
		len(p.Signature) != ed25519.SignatureSize {
		return apperrors.ErrInvalidInput
	}
	return nil
}

// An empty final field authorizes deletion of exactly this revision. A device
// alone may answer a QR request, but cannot modify recovery or backup data.
func (p SyncProof) Verify(userID string, kind SyncKind, id, data string, rootKey, deviceKey []byte) error {
	key := rootKey
	if kind == SyncPair || kind == SyncTransfer {
		key = deviceKey
	}
	transcript := strings.Join([]string{"meetspace/sync/v1", userID, string(kind), id,
		p.DeviceID, strconv.FormatInt(p.Revision, 10), data}, "\n")
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, []byte(transcript), p.Signature) {
		return apperrors.ErrForbidden
	}
	return nil
}
