// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package s3

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/records"
	"github.com/minio/minio-go/v7"
)

// recordingPrefixes вычисляет допустимые префиксы по идентификаторам записи.
//
// @Parameters:
//   - record: сведения о записи конференции.
func recordingPrefixes(record records.Record) ([]string, error) {
	if !canonicalUUID(record.UUID) {
		return nil, fmt.Errorf("invalid recording UUID")
	}
	prefixes := []string{"records/" + record.UUID + "/"}
	if records.IsComposite(record) {
		prefix, err := conferenceRecordingPrefix(record)
		if err != nil {
			return nil, err
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

// canonicalUUID проверяет каноническое строковое представление UUID.
//
// @Parameters:
//   - s: строка с проверяемым UUID.
func canonicalUUID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id.String() == s
}

// conferenceRecordingPrefix формирует префикс записи в хранилище по проверенным UUID записи и
// конференции.
//
// @Parameters:
//   - record: сведения о записи конференции.
func conferenceRecordingPrefix(record records.Record) (string, error) {
	if !canonicalUUID(record.UUID) || !canonicalUUID(record.ConferenceID) {
		return "", fmt.Errorf("invalid recording or conference UUID")
	}
	return "recordings/" + record.ConferenceID + "/" + record.UUID + "/", nil
}

// RemoveRecording удаляет все артефакты, включая исторические версии объектов.  При повторной
// попытке отсутствующие объекты не будут затронуты; ошибки при извлечении и удалении
// распространяются.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - record: Запись и сохраненные метаданные ее жизненного цикла.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (c *Client) RemoveRecording(ctx context.Context, record records.Record) error {
	if record.StorageBucket != nil && *record.StorageBucket != c.bucket {
		return fmt.Errorf("recording storage bucket mismatch")
	}
	prefixes, err := recordingPrefixes(record)
	if err != nil {
		return err
	}
	listing, cancel := context.WithCancel(ctx)
	defer cancel()
	for _, prefix := range prefixes {
		for object := range c.minio.ListObjectsIter(listing, c.bucket, minio.ListObjectsOptions{
			Prefix: prefix, Recursive: true, WithVersions: true,
		}) {
			if object.Err != nil {
				return fmt.Errorf("list recording artifacts: %w", object.Err)
			}
			if err := c.minio.RemoveObject(ctx, c.bucket, object.Key, minio.RemoveObjectOptions{VersionID: object.VersionID}); err != nil {
				return fmt.Errorf("remove recording artifact: %w", err)
			}
		}
	}
	return ctx.Err()
}

// RemoveSupersededArtifacts очищает файлы старых попыток после подтверждения новой публикации.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - record: сведения о записи конференции.
//   - token: маркер текущей публикации записи.
//   - previousToken: маркер предыдущей попытки публикации, если он известен.
//   - files: ключи файлов действующей публикации, которые нужно сохранить.
func (c *Client) RemoveSupersededArtifacts(ctx context.Context, record records.Record, token string, previousToken *string, files []string) error {
	if !records.IsSFURecording(record) || record.Status != records.StatusReady || record.StorageBucket == nil || *record.StorageBucket != c.bucket {
		return fmt.Errorf("recording publication is not ready in this bucket")
	}
	root, err := conferenceRecordingPrefix(record)
	if err != nil {
		return err
	}
	prefix := root + "artifacts/"
	current := prefix + token + "/final.mp4"
	if !canonicalUUID(token) || record.StorageObjectKey == nil || *record.StorageObjectKey != current {
		return fmt.Errorf("unexpected primary recording object")
	}
	keep := map[string]bool{token: true}
	if record.PreviewObjectKey != nil {
		files = append(files, *record.PreviewObjectKey)
	}
	for _, key := range files {
		if suffix, ok := strings.CutPrefix(key, prefix); ok {
			generation, _, _ := strings.Cut(suffix, "/")
			keep[generation] = true
		}
	}
	for object := range c.minio.ListObjectsIter(ctx, c.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true, WithVersions: true}) {
		if object.Err != nil {
			return object.Err
		}
		suffix, ok := strings.CutPrefix(object.Key, prefix)
		if !ok {
			continue
		}
		generation, artifact, _ := strings.Cut(suffix, "/")
		if keep[generation] || (artifact != "final.mp4" && artifact != "preview.jpg" && artifact != "tracks.zip") {
			continue
		}
		if !canonicalUUID(generation) {
			continue
		}
		if err := c.minio.RemoveObject(ctx, c.bucket, object.Key, minio.RemoveObjectOptions{VersionID: object.VersionID}); err != nil {
			return err
		}
	}
	if previousToken != nil && canonicalUUID(*previousToken) && !keep[*previousToken] {
		// MinIO ищет multipart по точному ключу. Токен предыдущей аренды
		// известен даже тогда, когда попытка не завершила загрузку ни одного файла.
		for _, artifact := range []string{"final.mp4", "preview.jpg", "tracks.zip"} {
			key := prefix + *previousToken + "/" + artifact
			if err := c.abortIncompleteUpload(ctx, key); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

// abortIncompleteUpload прерывает незавершённую загрузку объекта и допускает отсутствие такой
// загрузки.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - key: ключ объекта в хранилище.
func (c *Client) abortIncompleteUpload(ctx context.Context, key string) error {
	err := c.minio.RemoveIncompleteUpload(ctx, c.bucket, key)
	if err != nil && minio.ToErrorResponse(err).Code != minio.NoSuchUpload {
		return fmt.Errorf("abort multipart recording upload: %w", err)
	}
	return nil
}
