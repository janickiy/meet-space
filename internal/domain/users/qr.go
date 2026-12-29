package users

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

// QRStart is signed by a fresh key held only by the device requesting access.
// Offer and Data are opaque canonical base64, never interpreted as credentials.
type QRStart struct {
	ID        string `json:"id"`
	PublicKey []byte `json:"publicKey"`
	Offer     string `json:"offer"`
	Signature []byte `json:"signature"`
}

type QRRequest struct {
	QRStart
	Nonce string `json:"nonce"`
}

type QRPair struct {
	DeviceID      string `json:"deviceId"`
	Data          string `json:"data"`
	Signature     []byte `json:"signature"`
	RootSignature []byte `json:"rootSignature"`
}

type QRApproval struct {
	ID string `json:"id"`
	QRPair
}

type QRProof struct {
	ID        string `json:"id"`
	Signature []byte `json:"signature"`
}

type QRPreview struct {
	UserID string `json:"userId"`
	Pair   QRPair `json:"pair"`
}

type QRLoginResponse struct {
	LoginResponse
	Pair QRPair `json:"pair"`
}

// QRState is internal. Neither the session ID nor account information belongs
// in the request shown to another authenticated device.
type QRState struct {
	QRRequest
	QRPreview
	SessionID string `json:"-"`
}

func ValidQRID(id string) bool {
	v, err := uuid.Parse(id)
	return err == nil && v != uuid.Nil && v.String() == id
}

func validQROpaque(s string, maxLen int) bool {
	if len(s) == 0 || len(s) > maxLen || strings.ContainsAny(s, "\r\n") {
		return false
	}
	_, err := base64.StdEncoding.Strict().DecodeString(s)
	return err == nil
}

func (q QRStart) Verify(origin string) error {
	if !ValidQRID(q.ID) || len(q.PublicKey) != ed25519.PublicKeySize || !validQROpaque(q.Offer, 2048) ||
		len(origin) == 0 || len(origin) > 512 || strings.ContainsAny(origin, "\r\n") {
		return apperrors.ErrInvalidInput
	}
	message := strings.Join([]string{"meetspace/qr-start/v1", origin, q.ID, base64.StdEncoding.EncodeToString(q.PublicKey), q.Offer}, "\n")
	if !ed25519.Verify(q.PublicKey, []byte(message), q.Signature) {
		return apperrors.ErrForbidden
	}
	return nil
}

// Preview and redemption must never accept each other's signatures.
func (q QRRequest) VerifyProof(origin string, proof QRProof, finish bool) error {
	prefix := "meetspace/qr-preview/v1"
	if finish {
		prefix = "meetspace/qr-finish/v1"
	}
	message := strings.Join([]string{prefix, origin, q.ID, base64.StdEncoding.EncodeToString(q.PublicKey), q.Offer, q.Nonce}, "\n")
	if proof.ID != q.ID || len(q.PublicKey) != ed25519.PublicKeySize || !ed25519.Verify(q.PublicKey, []byte(message), proof.Signature) {
		return apperrors.ErrForbidden
	}
	return nil
}

func (q QRState) VerifyApproval(origin string, deviceKey, rootKey []byte) error {
	if !ValidQRID(q.UserID) || !ValidQRID(q.SessionID) || !ValidQRID(q.Pair.DeviceID) || !validQROpaque(q.Pair.Data, 8192) ||
		len(deviceKey) != ed25519.PublicKeySize || len(rootKey) != ed25519.PublicKeySize {
		return apperrors.ErrInvalidInput
	}
	body := strings.Join([]string{origin, q.ID, q.UserID, q.Pair.DeviceID, base64.StdEncoding.EncodeToString(q.PublicKey), q.Offer, q.Nonce, q.Pair.Data}, "\n")
	if !ed25519.Verify(deviceKey, []byte("meetspace/qr-approve/v1\n"+body), q.Pair.Signature) ||
		!ed25519.Verify(rootKey, []byte("meetspace/qr-authorize/v1\n"+body), q.Pair.RootSignature) {
		return apperrors.ErrForbidden
	}
	return nil
}
