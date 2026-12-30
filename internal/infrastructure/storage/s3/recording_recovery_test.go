// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package s3

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/records"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// TestRecoveryCleanupPreservesReferencedGenerations проверяет сохранение используемых поколений
// файлов при очистке после восстановления.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecoveryCleanupPreservesReferencedGenerations(t *testing.T) {
	bucket := "audit-recordings"
	room, recording, published := uuid.NewString(), uuid.NewString(), uuid.NewString()
	prefix := "recordings/" + room + "/" + recording + "/artifacts/"
	primary := prefix + published + "/final.mp4"
	preview := prefix + uuid.NewString() + "/preview.jpg"
	archive := prefix + uuid.NewString() + "/tracks.zip"
	old := prefix + uuid.NewString()
	keys := []string{primary, preview, archive, old + "/final.mp4", old + "/preview.jpg", old + "/local-notes",
		prefix + "other/final.mp4", prefix + uuid.NewString() + "/nested/final.mp4", "records/" + recording + "/final.mp4"}
	var removed []string
	requests := 0
	client, err := minio.New("fixture.invalid", &minio.Options{Region: "us-east-1", Creds: credentials.NewStaticV4("fixture", "fixture", ""), Transport: attachmentCopyTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		body := ""
		status := http.StatusOK
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("prefix") != prefix || !r.URL.Query().Has("versions") {
				t.Fatalf("unexpected object listing: %s", r.URL)
			}
			var xml strings.Builder
			xml.WriteString("<ListVersionsResult>")
			for _, key := range keys {
				fmt.Fprintf(&xml, "<Version><Key>%s</Key><VersionId>version1</VersionId><LastModified>2026-01-01T00:00:00Z</LastModified></Version>", key)
			}
			xml.WriteString("</ListVersionsResult>")
			body = xml.String()
		case http.MethodDelete:
			if r.URL.Query().Get("versionId") != "version1" {
				t.Fatal("object version was lost")
			}
			removed = append(removed, strings.TrimPrefix(r.URL.Path, "/"+bucket+"/"))
			status = http.StatusNoContent
		default:
			t.Fatalf("unexpected method %s", r.Method)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {"application/xml"}}, Request: r}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	storage := &Client{minio: client, bucket: bucket}
	record := records.Record{UUID: recording, ConferenceID: room, PlatformConferenceID: &room, Mode: records.ModeComposite, SourceType: "conference", TransportType: "sfu", StorageBucket: &bucket, StorageObjectKey: &primary, PreviewObjectKey: &preview}
	record.Status = records.StatusUploading
	if err := storage.RemoveSupersededArtifacts(t.Context(), record, published, nil, nil); err == nil || requests != 0 {
		t.Fatal("cleanup started before publication")
	}
	record.Status = records.StatusReady
	if err := storage.RemoveSupersededArtifacts(t.Context(), record, uuid.NewString(), nil, nil); err == nil || requests != 0 {
		t.Fatal("a different generation started cleanup")
	}
	wrongBucket := "another-bucket"
	other := record
	other.StorageBucket = &wrongBucket
	if err := storage.RemoveSupersededArtifacts(t.Context(), other, published, nil, nil); err == nil || requests != 0 {
		t.Fatal("cleanup started in a different bucket")
	}
	if err := storage.RemoveSupersededArtifacts(t.Context(), record, published, nil, []string{primary, archive}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, []string{old + "/final.mp4", old + "/preview.jpg"}) {
		t.Fatalf("removed unexpected objects: %v", removed)
	}
}
