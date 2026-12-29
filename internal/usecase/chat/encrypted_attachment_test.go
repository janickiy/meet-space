package chat

import (
	"bytes"
	"testing"

	domain "github.com/janickiy/meet-space/internal/domain/chat"
)

func TestEncryptedAttachmentSizeAndScope(t *testing.T) {
	const limit = 1024
	data := bytes.Repeat([]byte{0}, limit+domain.EncryptedAttachmentTagBytes)
	a := domain.Attachment{
		ConversationID: "conversation", Filename: "encrypted.bin",
		MimeType: "application/octet-stream", Size: int64(len(data)),
	}
	if err := validateContentLimit(data, a, limit); err != nil {
		t.Fatal("valid opaque size rejected", err)
	}
	if validateContentLimit(data[1:], a, limit) == nil || validateContentLimit(data, a, limit-1) == nil {
		t.Fatal("mismatched or excessive ciphertext size accepted")
	}
	a.ConferenceID = "meeting"
	a.ConversationID = ""
	if validateContentLimit(data, a, limit) == nil {
		t.Fatal("conference accepted an opaque attachment")
	}
	a.Filename, a.MimeType = "notes.txt", "text/plain"
	if validateContentLimit(data, a, int64(len(data))) == nil {
		t.Fatal("ordinary attachment did not undergo content validation")
	}
}
