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
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/records"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// recordingStorageFixture подготавливает изолированное хранилище записей на тестовом сервере S3.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func recordingStorageFixture(t *testing.T) (*Client, context.Context) {
	t.Helper()
	endpoint := os.Getenv("MEETSPACE_TEST_S3_ADDR")
	if endpoint == "" {
		t.Skip("set MEETSPACE_TEST_S3_ADDR to a disposable loopback MinIO instance")
	}
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil || host != "127.0.0.1" {
		t.Fatal("object storage test requires a loopback fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	storage, err := NewClient(ctx, endpoint, "fixtureuser", "fixturepassword", "audit-record-"+uuid.NewString(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(storage.Close)
	return storage, ctx
}

// TestRecordingMultipartCleanup проверяет очистку незавершённых составных загрузок записей.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingMultipartCleanup(t *testing.T) {
	storage, ctx := recordingStorageFixture(t)
	bucket := storage.bucket
	endpoint := storage.endpoint
	core := minio.Core{Client: storage.minio}
	room, recordID, old, current, otherRecord := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	prefix := fmt.Sprintf("recordings/%s/%s/artifacts/", room, recordID)
	otherPrefix := fmt.Sprintf("recordings/%s/%s/artifacts/", room, otherRecord)
	publishedKey := prefix + current + "/final.mp4"
	failedKey := prefix + old + "/final.mp4"
	currentKey := prefix + current + "/tracks.zip"
	preservedKey := otherPrefix + old + "/final.mp4"

	// upload загружает одну часть объекта в MinIO и оставляет загрузку незавершённой до очистки
	// теста.
	//
	// @Parameters:
	//   - key: Ключ загружаемого объекта.
	upload := func(key string) {
		t.Helper()
		id, err := core.NewMultipartUpload(ctx, bucket, key, minio.PutObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			_ = core.AbortMultipartUpload(cleanup, bucket, key, id)
		})
		// В MinIO остаётся реальная часть после обрыва процесса до Complete.
		data := bytes.NewReader(make([]byte, 5<<20))
		if _, err := core.PutObjectPart(ctx, bucket, key, id, 1, data, data.Size(), minio.PutObjectPartOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	// uploads подсчитывает незавершённые загрузки на первой странице ответа MinIO.
	//
	// @Parameters:
	//   - key: Префикс ключа для поиска загрузок.
	uploads := func(key string) int {
		t.Helper()
		page, err := core.ListMultipartUploads(ctx, bucket, key, "", "", "", 1000)
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Uploads)
	}
	for _, key := range []string{failedKey, currentKey, preservedKey} {
		upload(key)
		if uploads(key) != 1 {
			t.Fatalf("multipart upload for %s not found after creation", key)
		}
	}
	payload := "verified recording"
	if _, err := storage.minio.PutObject(ctx, bucket, publishedKey, strings.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	record := records.Record{UUID: recordID, ConferenceID: room, PlatformConferenceID: &room, Mode: records.ModeComposite,
		SourceType: "conference", TransportType: "sfu", StorageBucket: &bucket, StorageObjectKey: &publishedKey, Status: records.StatusReady}
	if err := storage.RemoveSupersededArtifacts(ctx, record, current, &old, nil); err != nil {
		t.Fatal(err)
	}
	if gone, kept, unrelated := uploads(failedKey), uploads(currentKey), uploads(preservedKey); gone != 0 || kept != 1 || unrelated != 1 {
		t.Errorf("recovery cleanup: superseded=%d current=%d unrelated=%d", gone, kept, unrelated)
	}

	// request выполняет GET-запрос и возвращает код HTTP и текст ответа.
	//
	// @Parameters:
	//   - url: Адрес для получения объекта.
	request := func(url string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, string(data)
	}
	if code, _ := request("http://" + endpoint + "/" + bucket + "/" + publishedKey); code != http.StatusForbidden {
		t.Fatalf("private object returned HTTP %d without a signature", code)
	}
	url, err := storage.PresignedGetURL(ctx, publishedKey, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, data := request(url); code != http.StatusOK || data != payload {
		t.Fatalf("private artifact could not be read with signature: HTTP %d", code)
	}
}

// TestCancelledRecordingUploadAbortsMultipart проверяет прерывание составной загрузки
// при отмене отправки записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCancelledRecordingUploadAbortsMultipart(t *testing.T) {
	storage, ctx := recordingStorageFixture(t)
	bucket := storage.bucket
	endpoint := storage.endpoint
	core := minio.Core{Client: storage.minio}
	path := t.TempDir() + "/final.mp4"
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(17 << 20); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	object := fmt.Sprintf("recordings/%s/%s/artifacts/%s/final.mp4", uuid.NewString(), uuid.NewString(), uuid.NewString())
	complete := make(chan struct{})
	blockComplete := attachmentCopyTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost && req.URL.Query().Has("uploadId") {
			close(complete)
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		return storage.transport.RoundTrip(req)
	})
	uploader, err := minio.New(endpoint, &minio.Options{
		Creds: credentials.NewStaticV4("fixtureuser", "fixturepassword", ""), Transport: blockComplete,
	})
	if err != nil {
		t.Fatal(err)
	}
	blocked := &Client{minio: uploader, bucket: bucket}
	uploadCtx, abort := context.WithCancel(ctx)
	defer abort()
	done := make(chan error, 1)
	go func() {
		_, err := blocked.UploadFile(uploadCtx, object, path, "video/mp4")
		done <- err
	}()
	select {
	case <-complete:
	case err := <-done:
		t.Fatalf("upload ended before completion gate: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	page, err := core.ListMultipartUploads(ctx, bucket, object, "", "", "", 1000)
	if err != nil || len(page.Uploads) != 1 {
		t.Fatalf("upload not visible before cancellation: %d, %v", len(page.Uploads), err)
	}
	id := page.Uploads[0].UploadID
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_ = core.AbortMultipartUpload(cleanup, bucket, object, id)
	})
	parts, err := core.ListObjectParts(ctx, bucket, object, id, 0, 1000)
	if err != nil || len(parts.ObjectParts) != 2 {
		t.Fatalf("expected two real parts before cancellation: %d, %v", len(parts.ObjectParts), err)
	}
	abort()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation result: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	page, err = core.ListMultipartUploads(ctx, bucket, object, "", "", "", 1000)
	if err != nil || len(page.Uploads) != 0 {
		t.Fatalf("unfinished 17 MiB upload after cancellation: count=%d, error=%v", len(page.Uploads), err)
	}

	saved, err := storage.UploadFile(ctx, object, path, "video/mp4")
	if err != nil || saved.SizeBytes != 17<<20 {
		t.Fatalf("retry of multipart upload: %+v, %v", saved, err)
	}
	signedURL, err := storage.PresignedGetURL(ctx, object, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, signedURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", "bytes=16777215-16777216")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 3))
	if err != nil || response.StatusCode != http.StatusPartialContent || !bytes.Equal(data, []byte{0, 0}) {
		t.Fatalf("range between uploaded parts: HTTP %d, bytes=%d, %v", response.StatusCode, len(data), err)
	}
}

// TestRecordingRollbackRemovesObjectVersions проверяет удаление версий объекта
// при откате загрузки записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingRollbackRemovesObjectVersions(t *testing.T) {
	storage, ctx := recordingStorageFixture(t)
	if err := storage.minio.EnableVersioning(ctx, storage.bucket); err != nil {
		t.Fatal(err)
	}
	generation := fmt.Sprintf("recordings/%s/%s/artifacts/%s/", uuid.NewString(), uuid.NewString(), uuid.NewString())
	published := generation + "final.mp4"
	other := "audit/another-recording"
	for _, key := range []string{published, published, other} {
		if _, err := storage.minio.PutObject(ctx, storage.bucket, key, strings.NewReader("fixture"), 7, minio.PutObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// Одна незавершённая попытка могла оставить несколько версий и маркер удаления.
	if err := storage.minio.RemoveObject(ctx, storage.bucket, published, minio.RemoveObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := storage.RemovePrefix(ctx, generation); err != nil {
		t.Fatal(err)
	}
	for object := range storage.minio.ListObjectsIter(ctx, storage.bucket, minio.ListObjectsOptions{Prefix: generation, Recursive: true, WithVersions: true}) {
		t.Errorf("rollback left a version or delete marker: %s (%v)", object.Key, object.Err)
	}
	if _, err := storage.minio.StatObject(ctx, storage.bucket, other, minio.StatObjectOptions{}); err != nil {
		t.Fatal(err)
	}
}
