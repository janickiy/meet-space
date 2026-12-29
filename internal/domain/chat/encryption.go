package chat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

// MaxCiphertextBytes bounds a binary RFC 9420 frame, including protected file metadata.
const MaxCiphertextBytes = 48 << 10

// Ciphertext accepts only canonical, padded base64 on the JSON API.
type Ciphertext []byte

// HideReplyPreview removes inaccessible history. Encrypted messages authenticate
// the reply target UUID, so changing it would also invalidate the new message.
func (m *Message) HideReplyPreview() {
	m.ReplyPreview = nil
	if m.Ciphertext == nil {
		m.ReplyTo = nil
	}
}

func (c *Ciphertext) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || len(s) == 0 ||
		len(s) > base64.StdEncoding.EncodedLen(MaxCiphertextBytes) || strings.ContainsAny(s, "\r\n") {
		return apperrors.ErrInvalidInput
	}
	data, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return apperrors.ErrInvalidInput
	}
	*c = data
	return nil
}

// UUIDs in the authenticated content must survive a round trip byte-for-byte.
func messageUUID(value string, protected bool) (string, error) {
	canonical, err := UUID(value)
	if err != nil {
		return "", err
	}
	if protected && canonical != value {
		return "", apperrors.New(apperrors.ErrInvalidInput, "expected a canonical message metadata ID")
	}
	return canonical, nil
}

// validateEnvelope only checks public framing. The recipient authenticates and
// decrypts the application message with the MLS state for this session.
func validateEnvelope(text string, ciphertext Ciphertext, sessionID, deviceID string) error {
	if ciphertext == nil && sessionID == "" && deviceID == "" {
		return nil
	}
	if text != "" || len(ciphertext) < 32 || len(ciphertext) > MaxCiphertextBytes ||
		!bytes.HasPrefix(ciphertext, []byte{0, 1, 0, 2}) {
		return apperrors.New(apperrors.ErrInvalidInput, "expected an MLS 1.0 private message without plaintext")
	}
	for _, id := range []string{sessionID, deviceID} {
		if _, err := messageUUID(id, true); err != nil {
			return err
		}
	}
	return nil
}

func NormalizeEdit(request EditRequest) (EditRequest, error) {
	if err := validateEnvelope(request.Text, request.Ciphertext, request.E2EESessionID, request.E2EEDeviceID); err != nil {
		return request, err
	}
	if request.Ciphertext != nil && request.ExpectedVersion < 1 {
		return request, apperrors.New(apperrors.ErrInvalidInput, "encrypted edits require the current message version")
	}
	text, err := NormalizeText(request.Text, true)
	request.Text = text
	return request, err
}
