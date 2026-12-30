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
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

const (
	MaxE2EEDevices  = 5
	MaxE2EEPackages = 128
	MaxE2EEBatch    = 64
)

type KeyPackage struct {
	ID   string `json:"id"`
	Data []byte `json:"data"`
}

type Device struct {
	UserID      string      `json:"userId"`
	DeviceID    string      `json:"deviceId"`
	Label       string      `json:"label,omitempty"`
	PublicKey   []byte      `json:"publicKey"`
	Certificate []byte      `json:"certificate"`
	Remaining   int         `json:"remaining"`
	RevokedAt   *time.Time  `json:"revokedAt,omitempty"`
	Package     *KeyPackage `json:"package,omitempty" gorm:"-"`
}

type DeviceDirectory struct {
	RootKey []byte   `json:"rootKey"`
	Devices []Device `json:"devices"`
}

// Keep private login details out of the Device values shared in chat and
// conference directories, including their serialized membership snapshots.
type OwnDevice struct {
	Device
	LastLoginAt *time.Time `json:"lastLoginAt,omitempty"`
	LastLoginIP string     `json:"lastLoginIp,omitempty"`
	Browser     string     `json:"browser,omitempty"`
	Platform    string     `json:"platform,omitempty"`
}

type OwnDeviceDirectory struct {
	RootKey        []byte      `json:"rootKey"`
	Devices        []OwnDevice `json:"devices"`
	LoginChallenge string      `json:"loginChallenge,omitempty"`
}

// DeviceLoginChallenge формирует проверочное значение для одного входа. В каталог не передаются
// токены доступа, обновления или сам идентификатор сеанса.
//
// @Parameters:
//   - sessionID: идентификатор авторизованного сеанса входа.
func DeviceLoginChallenge(sessionID string) string {
	digest := sha256.Sum256([]byte("meetspace/device-login-challenge/v1\n" + sessionID))
	return base64.StdEncoding.EncodeToString(digest[:])
}

// VerifyDeviceLogin проверяет, что устройство подписало подтверждение привязки к данному сеансу.
//
// @Parameters:
//   - userID: идентификатор владельца устройств шифрования.
//   - deviceID: идентификатор устройства участника.
//   - sessionID: идентификатор авторизованного сеанса входа.
//   - publicKey: открытый ключ подписи устройства.
//   - signature: подпись устройства для подтверждения входа.
func VerifyDeviceLogin(userID, deviceID, sessionID string, publicKey, signature []byte) error {
	transcript := "meetspace/device-login/v1\n" + userID + "\n" + deviceID + "\n" + DeviceLoginChallenge(sessionID)
	if sessionID == "" || len(publicKey) != ed25519.PublicKeySize || !ed25519.Verify(publicKey, []byte(transcript), signature) {
		return apperrors.ErrForbidden
	}
	return nil
}

type DeviceRegistration struct {
	RootKey     []byte       `json:"rootKey"`
	DeviceID    string       `json:"deviceId"`
	Label       string       `json:"label"`
	PublicKey   []byte       `json:"publicKey"`
	Certificate []byte       `json:"certificate"`
	Packages    []KeyPackage `json:"packages"`
}

type PackageBatch struct {
	Packages  []KeyPackage `json:"packages"`
	Signature []byte       `json:"signature"`
}

type SessionMember struct {
	UserID string `json:"userId"`
	DeviceDirectory
}

type EncryptionDirectory struct {
	Enabled   bool            `json:"enabled"`
	SessionID *string         `json:"sessionId"`
	Members   []SessionMember `json:"members"`
}

type SessionRecipient struct {
	DeviceID  string `json:"deviceId"`
	PackageID string `json:"packageId"`
}

type SessionRequest struct {
	SessionID  string             `json:"sessionId"`
	DeviceID   string             `json:"deviceId"`
	Welcome    []byte             `json:"welcome"`
	Signature  []byte             `json:"signature"`
	Recipients []SessionRecipient `json:"recipients"`
}

type Session struct {
	SessionRequest
	Members []SessionMember `json:"members"`
}

// validEncryptionID проверяет, что идентификатор записан как ненулевой UUID в каноническом формате.
//
// @Parameters:
//   - s: строка с проверяемым UUID.
func validEncryptionID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

// validPackages проверяет количество, размеры и уникальность пакетов ключей MLS.
//
// @Parameters:
//   - packages: одноразовые пакеты ключей MLS.
func validPackages(packages []KeyPackage) bool {
	if len(packages) < 1 || len(packages) > MaxE2EEBatch {
		return false
	}
	seen := make(map[string]bool, len(packages))
	for _, pkg := range packages {
		if !validEncryptionID(pkg.ID) || seen[pkg.ID] || len(pkg.Data) < 1 || len(pkg.Data) > 4096 {
			return false
		}
		seen[pkg.ID] = true
	}
	return true
}

// Verify проверяет сертификат и подпись устройства. Для подписи используются канонические
// идентификаторы, Base64 с дополнением и разделители LF. Метка устройства нужна только интерфейсу.
//
// @Parameters:
//   - userID: идентификатор владельца устройств шифрования.
func (r DeviceRegistration) Verify(userID string) error {
	if !validEncryptionID(r.DeviceID) || len(r.RootKey) != ed25519.PublicKeySize || len(r.PublicKey) != ed25519.PublicKeySize ||
		r.Label == "" || strings.TrimSpace(r.Label) != r.Label || utf8.RuneCountInString(r.Label) > 64 ||
		strings.IndexFunc(r.Label, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) }) >= 0 || !validPackages(r.Packages) {
		return apperrors.ErrInvalidInput
	}
	return VerifyDeviceCertificate(userID, r.DeviceID, r.PublicKey, r.RootKey, r.Certificate)
}

// VerifyDeviceCertificate проверяет подпись корневым ключом аккаунта под сертификатом устройства.
//
// @Parameters:
//   - userID: идентификатор владельца устройств шифрования.
//   - deviceID: идентификатор устройства участника.
//   - publicKey: открытый ключ подписи устройства.
//   - rootKey: открытый корневой ключ аккаунта.
//   - certificate: подпись корневым ключом аккаунта под открытым ключом устройства.
func VerifyDeviceCertificate(userID, deviceID string, publicKey, rootKey, certificate []byte) error {
	transcript := "meetspace/device/v1\n" + userID + "\n" + deviceID + "\n" + base64.StdEncoding.EncodeToString(publicKey)
	if len(rootKey) != ed25519.PublicKeySize || len(publicKey) != ed25519.PublicKeySize || !ed25519.Verify(rootKey, []byte(transcript), certificate) {
		return apperrors.ErrForbidden
	}
	return nil
}

// Verify проверяет состав и подпись новой партии пакетов ключей MLS.
//
// @Parameters:
//   - userID: идентификатор владельца устройств шифрования.
//   - deviceID: идентификатор устройства участника.
//   - publicKey: открытый ключ подписи устройства.
func (b PackageBatch) Verify(userID, deviceID string, publicKey []byte) error {
	if !validPackages(b.Packages) {
		return apperrors.ErrInvalidInput
	}
	var transcript strings.Builder
	transcript.WriteString("meetspace/packages/v1\n" + userID + "\n" + deviceID)
	for _, pkg := range b.Packages {
		transcript.WriteString("\n" + pkg.ID + ":" + base64.StdEncoding.EncodeToString(pkg.Data))
	}
	if len(publicKey) != ed25519.PublicKeySize || !ed25519.Verify(publicKey, []byte(transcript.String()), b.Signature) {
		return apperrors.ErrForbidden
	}
	return nil
}

// VerifyDeviceRevocation проверяет подпись аккаунта под запросом на отзыв устройства.
//
// @Parameters:
//   - userID: идентификатор владельца устройств шифрования.
//   - deviceID: идентификатор устройства участника.
//   - rootKey: открытый корневой ключ аккаунта.
//   - signature: подпись владельца аккаунта под отзывом устройства.
func VerifyDeviceRevocation(userID, deviceID string, rootKey, signature []byte) error {
	transcript := "meetspace/revoke/v1\n" + userID + "\n" + deviceID
	if len(rootKey) != ed25519.PublicKeySize || !ed25519.Verify(rootKey, []byte(transcript), signature) {
		return apperrors.ErrForbidden
	}
	return nil
}

// Verify проверяет структуру запроса на сеанс MLS и подпись устройства-инициатора.
//
// @Parameters:
//   - conversationID: идентификатор переписки.
//   - publicKey: открытый ключ подписи устройства.
func (s SessionRequest) Verify(conversationID string, publicKey []byte) error {
	if !validEncryptionID(s.SessionID) || !validEncryptionID(s.DeviceID) || len(s.Welcome) == 0 ||
		len(s.Welcome) > 640<<10 || len(s.Recipients) >= MaxGroupMembers*MaxE2EEDevices {
		return apperrors.ErrInvalidInput
	}
	seen := map[string]bool{s.DeviceID: true}
	for _, recipient := range s.Recipients {
		if !validEncryptionID(recipient.DeviceID) || !validEncryptionID(recipient.PackageID) || seen[recipient.DeviceID] {
			return apperrors.ErrInvalidInput
		}
		seen[recipient.DeviceID] = true
	}
	transcript := "meetspace/session/v1\n" + conversationID + "\n" + s.SessionID + "\n" + s.DeviceID + "\n" + base64.StdEncoding.EncodeToString(s.Welcome)
	if len(publicKey) != ed25519.PublicKeySize || !ed25519.Verify(publicKey, []byte(transcript), s.Signature) {
		return apperrors.ErrForbidden
	}
	return nil
}
