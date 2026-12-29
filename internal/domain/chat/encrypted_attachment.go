package chat

// EncryptedAttachmentTagBytes is the authentication tag appended by AES-GCM.
// The IV, key, original name and MIME type travel inside the MLS message.
const EncryptedAttachmentTagBytes = 16

func IsEncryptedAttachment(filename, mimeType string) bool {
	return filename == "encrypted.bin" && mimeType == "application/octet-stream"
}

// ValidAttachmentSize applies the administrator's limit to the plaintext size.
func ValidAttachmentSize(filename, mimeType string, size, limit int64) bool {
	if size <= 0 || limit < 1 || limit > AbsoluteMaxAttachmentBytes {
		return false
	}
	if IsEncryptedAttachment(filename, mimeType) {
		size -= EncryptedAttachmentTagBytes
	}
	return size >= 1 && size <= limit
}
