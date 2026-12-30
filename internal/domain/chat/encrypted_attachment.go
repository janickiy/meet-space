// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package chat

// EncryptedAttachmentTagBytes is the authentication tag appended by AES-GCM.
// The IV, key, original name and MIME type travel inside the MLS message.
const EncryptedAttachmentTagBytes = 16

// IsEncryptedAttachment распознаёт зашифрованное вложение по служебному имени и MIME-типу.
//
// @Parameters:
//   - filename: имя вложения с расширением.
//   - mimeType: заявленный MIME-тип вложения.
func IsEncryptedAttachment(filename, mimeType string) bool {
	return filename == "encrypted.bin" && mimeType == "application/octet-stream"
}

// ValidAttachmentSize проверяет лимит размера исходного файла с поправкой на тег шифрования.
//
// @Parameters:
//   - filename: имя вложения с расширением.
//   - mimeType: заявленный MIME-тип вложения.
//   - size: размер передаваемого файла в байтах с учётом тега шифрования.
//   - limit: максимальный размер исходного файла в байтах.
func ValidAttachmentSize(filename, mimeType string, size, limit int64) bool {
	if size <= 0 || limit < 1 || limit > AbsoluteMaxAttachmentBytes {
		return false
	}
	if IsEncryptedAttachment(filename, mimeType) {
		size -= EncryptedAttachmentTagBytes
	}
	return size >= 1 && size <= limit
}
