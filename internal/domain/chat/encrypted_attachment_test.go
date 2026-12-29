package chat

import "testing"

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
