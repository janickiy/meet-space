// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package s3

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// TestEncryptedMediaPartUsesPrivateAuthenticatedS3 проверяет авторизованную отправку и чтение
// закрытых частей зашифрованной записи в S3.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEncryptedMediaPartUsesPrivateAuthenticatedS3(t *testing.T) {
	const bucket = "private-bucket"
	key := "e2ee-recordings/" + uuid.NewString() + "/00000.bin"
	cipher := bytes.Repeat([]byte{0x00, 0x01, 0xff}, 1024)
	uploaded := false
	client, err := minio.New("fixture.invalid", &minio.Options{
		Creds: credentials.NewStaticV4("fixture", "fixture", ""), Region: "us-east-1", Secure: true,
		Transport: attachmentCopyTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/"+bucket+"/"+key || r.Header.Get("Authorization") == "" || r.Header.Get("X-Amz-Acl") != "" || r.URL.Query().Has("X-Amz-Signature") {
				t.Errorf("wrong path or access mode: %s", r.URL.Path)
			}
			var body []byte
			switch r.Method {
			case http.MethodPut:
				content, err := io.ReadAll(r.Body)
				if err != nil || !bytes.Contains(content, cipher) || r.Header.Get("Content-Type") != "application/octet-stream" {
					t.Errorf("upload metadata or payload: %v", err)
				}
				uploaded = true
			case http.MethodGet:
				body = cipher
			default:
				t.Errorf("unexpected S3 request %s", r.Method)
			}
			header := make(http.Header)
			header.Set("ETag", `"synthetic"`)
			header.Set("Last-Modified", "Tue, 29 Dec 2026 10:00:00 GMT")
			header.Set("Content-Length", strconv.Itoa(len(body)))
			header.Set("Content-Type", "application/octet-stream")
			return &http.Response{StatusCode: 200, Status: "200 OK", Header: header, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	storage := &Client{minio: client, bucket: bucket}
	if err = storage.PutEncryptedPart(t.Context(), key, cipher); err != nil || !uploaded {
		t.Fatalf("put: %v", err)
	}
	data, err := storage.ReadEncryptedPart(t.Context(), key)
	if err != nil || !bytes.Equal(data, cipher) {
		t.Fatalf("read: %v", err)
	}
}
