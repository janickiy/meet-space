package media

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// LocalRecordingMarker is signed like a start manifest. No media or
	// encrypted file keys travel to the server for this recording mode.
	LocalRecordingMarker = "meetspace/local-recording/v1"
	MaxPeers             = 64
	MaxEnvelopeSize      = 128 << 10
	MaxRecordingPartSize = 8 << 20
	MaxRecordingParts    = 20000
	MaxRecordingSize     = 10 << 30
)

// Device is the public registration already verified by the chat key directory.
type Device struct {
	UserID      string `json:"userId"`
	DeviceID    string `json:"deviceId"`
	RootKey     []byte `json:"rootKey"`
	PublicKey   []byte `json:"publicKey"`
	Certificate []byte `json:"certificate"`
}

type EncryptedPeer struct {
	Device
	PeerID    string `json:"peerId"`
	Ephemeral []byte `json:"ephemeral"`
	Signature []byte `json:"signature"`
}

type PeerRegistration struct {
	PeerID    string `json:"peerId"`
	DeviceID  string `json:"deviceId"`
	ClientID  string `json:"clientId,omitempty"`
	Ephemeral []byte `json:"ephemeral"`
	Signature []byte `json:"signature"`
}

type Envelope struct {
	PeerID    string `json:"peerId"`
	Version   string `json:"version"`
	Data      []byte `json:"data"`
	Signature []byte `json:"signature"`
}

type EncryptionState struct {
	Enabled   bool            `json:"enabled"`
	Version   string          `json:"version"`
	Roster    []EncryptedPeer `json:"roster"`
	Envelopes []Envelope      `json:"envelopes"`
}

type RecordingHeader struct {
	ID        string `json:"id,omitempty"`
	DeviceID  string `json:"deviceId"`
	Data      []byte `json:"data"`
	Signature []byte `json:"signature"`
	Parts     int    `json:"parts"`
}

type EncryptedRecording struct {
	Device
	ID           string    `json:"id"`
	ConferenceID string    `json:"conferenceId"`
	Title        string    `json:"title"`
	CreatedAt    time.Time `json:"createdAt"`
	Status       string    `json:"status"`
	Parts        int       `json:"parts"`
	Size         int64     `json:"size"`
	Data         []byte    `json:"data"`
	Signature    []byte    `json:"signature"`
}

type EncryptedStorage interface {
	PutEncryptedPart(context.Context, string, []byte) error
	ReadEncryptedPart(context.Context, string) ([]byte, error)
	RemovePrefix(context.Context, string) error
}

func ValidID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && id == parsed.String()
}

func encoded(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func (d Device) verify(sig []byte, label, conferenceID string, fields ...string) bool {
	if len(d.PublicKey) != ed25519.PublicKeySize {
		return false
	}
	lines := append([]string{"meetspace/media-" + label + "/v1", conferenceID, d.UserID, d.DeviceID}, fields...)
	return ed25519.Verify(d.PublicKey, []byte(strings.Join(lines, "\n")), sig)
}

func (d Device) VerifyRegistration(room string, p PeerRegistration) bool {
	return d.DeviceID == p.DeviceID && ValidID(p.PeerID) && len(p.Ephemeral) >= 32 && len(p.Ephemeral) <= 4096 &&
		d.verify(p.Signature, "peer", room, p.PeerID, encoded(p.Ephemeral))
}

func (p EncryptedPeer) VerifyLeave(room string, signature []byte) bool {
	return p.verify(signature, "leave", room, p.PeerID)
}

func (p EncryptedPeer) VerifyEnvelope(room string, e Envelope) bool {
	return p.PeerID == e.PeerID && ValidID(e.Version) && len(e.Data) > 0 && len(e.Data) <= MaxEnvelopeSize &&
		p.verify(e.Signature, "envelope", room, p.PeerID, e.Version, encoded(e.Data))
}

func (d Device) VerifyRecording(room string, h RecordingHeader, finish bool) bool {
	if !ValidID(h.ID) || h.DeviceID != d.DeviceID || len(h.Data) == 0 || len(h.Data) > MaxEnvelopeSize || len(d.PublicKey) != ed25519.PublicKeySize {
		return false
	}
	action := "start"
	if finish {
		action = "finish"
	}
	if (!finish && h.Parts != 0) || (finish && (h.Parts <= 0 || h.Parts > MaxRecordingParts)) {
		return false
	}
	message := strings.Join([]string{"meetspace/media-recording/v1", room, h.ID, d.UserID, d.DeviceID, action, strconv.Itoa(h.Parts), encoded(h.Data)}, "\n")
	return ed25519.Verify(d.PublicKey, []byte(message), h.Signature)
}
