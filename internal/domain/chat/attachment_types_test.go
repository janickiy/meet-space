// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package chat

import (
	"strings"
	"testing"
)

// TestAttachmentMetadataPolicy проверяет расширения вложений и соответствующие
// варианты MIME-типов браузеров.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAttachmentMetadataPolicy(t *testing.T) {
	for extension, format := range attachmentTypes {
		t.Run(extension, func(t *testing.T) {
			for _, hint := range append([]string{"", "application/octet-stream", format.mime}, format.aliases...) {
				request, err := NormalizeInitWithLimit(InitRequest{
					ClientRequestID: "00000000-0000-4000-8000-000000000001",
					Filename:        "Document" + strings.ToUpper(extension),
					MimeType:        hint,
					Size:            MaxAttachmentBytes,
				}, MaxAttachmentBytes)
				if err != nil || request.MimeType != format.mime {
					t.Fatalf("hint=%q got=%q error=%v", hint, request.MimeType, err)
				}
			}
		})
	}
}

// TestAttachmentMetadataBoundaries проверяет ограничения размера, имени и типа вложения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAttachmentMetadataBoundaries(t *testing.T) {
	for _, filename := range []string{"program.exe", "script.js", "page.html", "image.svg", "no-extension", "../../file.zip", "bad\x00.zip", "file.zip.exe"} {
		if _, err := NormalizeInitWithLimit(InitRequest{ClientRequestID: "00000000-0000-4000-8000-000000000001", Filename: filename, Size: 10}, MaxAttachmentBytes); err == nil {
			t.Errorf("accepted unsafe filename %q", filename)
		}
	}
	for _, size := range []int64{0, -1, MaxAttachmentBytes + 1} {
		if _, err := NormalizeInitWithLimit(InitRequest{ClientRequestID: "00000000-0000-4000-8000-000000000001", Filename: "document.pdf", Size: size}, MaxAttachmentBytes); err == nil {
			t.Errorf("accepted size %d", size)
		}
	}
	if _, err := normalizeAttachmentMIME("document.pdf", "application/zip"); err == nil {
		t.Error("accepted a mismatching MIME hint")
	}
}

// TestEncryptedAttachmentMetadataBoundaries проверяет предельные размеры и
// метаданные зашифрованного вложения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptedAttachmentMetadataBoundaries(t *testing.T) {
	request := InitRequest{
		ClientRequestID: "00000000-0000-4000-8000-000000000001",
		Filename:        "encrypted.bin", MimeType: "application/octet-stream",
	}
	for _, limit := range []int64{1024, MaxAttachmentBytes, AbsoluteMaxAttachmentBytes} {
		for _, size := range []int64{-1, 0, 1, 15, 16, 17, limit, limit + 16, limit + 17} {
			request.Size = size
			_, err := NormalizeInitWithLimit(request, limit)
			if accepted := size > 16 && size <= limit+16; accepted != (err == nil) {
				t.Errorf("size %d under limit %d: want accepted=%v, got %v", size, limit, accepted, err)
			}
		}
	}
	request.Size = 17
	request.MimeType = "image/png"
	if _, err := NormalizeInitWithLimit(request, MaxAttachmentBytes); err == nil {
		t.Fatal("reserved file name without required binary type was accepted")
	}
	request.MimeType = "application/octet-stream"
	request.Filename = "other.bin"
	if _, err := NormalizeInitWithLimit(request, MaxAttachmentBytes); err == nil {
		t.Fatal("unrecognized binary name was accepted")
	}
}
