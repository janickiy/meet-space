// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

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

// RecordLimit возвращает предельное число записей синхронизации данного вида.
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

// ValidID проверяет вид синхронизации и формат идентификатора её записи.
//
// @Parameters:
//   - id: идентификатор записи синхронизации.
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

// Decode декодирует данные синхронизации в каноническом формате Base64, отклоняя в том числе
// переводы строк.
//
// @Parameters:
//   - kind: вид записи синхронизации.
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

// Validate проверяет вид, идентификаторы, ревизию и длину подписи запроса синхронизации.
//
// @Parameters:
//   - kind: вид записи синхронизации.
//   - id: идентификатор записи синхронизации.
func (p SyncProof) Validate(kind SyncKind, id string) error {
	if !kind.ValidID(id) || !validEncryptionID(p.DeviceID) || p.Revision < 1 || p.Revision > 1<<53-1 ||
		len(p.Signature) != ed25519.SignatureSize {
		return apperrors.ErrInvalidInput
	}
	return nil
}

// Verify проверяет подпись записи или удаления заданной ревизии при пустом поле данных. Ключа
// устройства достаточно для ответа на QR-запрос, но для копий и восстановления нужен корневой ключ.
//
// @Parameters:
//   - userID: идентификатор владельца устройств шифрования.
//   - kind: вид записи синхронизации.
//   - id: идентификатор записи синхронизации.
//   - data: содержимое записи в Base64 или пустая строка при удалении.
//   - rootKey: открытый корневой ключ аккаунта.
//   - deviceKey: открытый ключ доверенного устройства.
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
