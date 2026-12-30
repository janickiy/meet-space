// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package chat

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	domain "github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/settings"
)

type attachmentSettings struct {
	limit int64
	err   error
}

// Snapshot возвращает тестовый лимит вложений и заданную ошибку чтения политики.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (s *attachmentSettings) Snapshot(context.Context) (settings.Values, error) {
	return settings.Values{AttachmentMaxBytes: s.limit}, s.err
}

type attachmentPolicyRepo struct {
	Repository
	attachment           domain.Attachment
	aborted, initialized bool
}

// InitAttachment отмечает инициализацию вложения и возвращает его заявленный размер.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - request: Метаданные загружаемого вложения.
func (r *attachmentPolicyRepo) InitAttachment(_ context.Context, _, _ string, request domain.InitRequest) (domain.Attachment, bool, error) {
	r.initialized = true
	return domain.Attachment{Size: request.Size}, true, nil
}

// ClaimUpload возвращает тестовое вложение для начала загрузки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - arg4: Идентификатор вложения.
//   - arg5: Токен попытки загрузки.
func (r *attachmentPolicyRepo) ClaimUpload(context.Context, string, string, string, string) (domain.Attachment, error) {
	return r.attachment, nil
}

// AbortUpload отмечает вызов отмены загрузки вложения.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор вложения.
//   - arg3: Токен отменяемой попытки.
func (r *attachmentPolicyRepo) AbortUpload(context.Context, string, string) error {
	r.aborted = true
	return nil
}

// CompleteUpload возвращает тестовое вложение после имитации завершения загрузки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - arg4: Идентификатор вложения.
//   - arg5: Токен попытки загрузки.
//   - arg6: Контрольная сумма файла.
func (r *attachmentPolicyRepo) CompleteUpload(context.Context, string, string, string, string, string) (domain.Attachment, error) {
	return r.attachment, nil
}

// AttachmentForFinalize возвращает метаданные вложения для окончательной проверки загрузки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - arg4: Идентификатор вложения.
func (r *attachmentPolicyRepo) AttachmentForFinalize(context.Context, string, string, string) (domain.Attachment, error) {
	return r.attachment, nil
}

// DownloadAttachment возвращает тестовое вложение для проверки права скачивания.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - arg4: Идентификатор вложения.
func (r *attachmentPolicyRepo) DownloadAttachment(context.Context, string, string, string) (domain.Attachment, error) {
	return r.attachment, nil
}

type attachmentPolicyStorage struct {
	Storage
	writes int
	size   int64
}

// PutAttachment вычитывает поток и сверяет число полученных байтов с заявленным размером.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Ключ файла.
//   - r: Поток данных вложения.
//   - size: Ожидаемое число байтов.
//   - arg5: Тип содержимого.
//   - arg6: Контрольная сумма файла.
func (s *attachmentPolicyStorage) PutAttachment(_ context.Context, _ string, r io.Reader, size int64, _, _ string) error {
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return err
	}
	if n != size {
		return errors.New("wrong upload size")
	}
	s.writes++
	return nil
}

// StatAttachment имитирует чтение размера и MIME-типа текстового объекта.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Ключ объекта.
func (s *attachmentPolicyStorage) StatAttachment(context.Context, string) (int64, string, string, error) {
	return s.size, "text/plain", "", nil
}

// AttachmentDownloadURL возвращает тестовую ссылку скачивания вложения.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Ключ объекта.
//   - arg3: Имя файла для скачивания.
//   - arg4: Срок действия ссылки.
func (s *attachmentPolicyStorage) AttachmentDownloadURL(context.Context, string, string, time.Duration) (string, error) {
	return "https://example.invalid/signed", nil
}

type failedForwardUpload struct {
	Repository
	attachment                     domain.Attachment
	token, abortedID, abortedToken string
}

// InitAttachment возвращает подготовленное вложение для пересылки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор целевой конференции.
//   - arg4: Метаданные копии вложения.
func (r *failedForwardUpload) InitAttachment(context.Context, string, string, domain.InitRequest) (domain.Attachment, bool, error) {
	return r.attachment, true, nil
}

// ClaimUpload сохраняет токен захвата загрузки для последующей сверки при отмене.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - arg4: Идентификатор вложения.
//   - token: Токен попытки загрузки.
func (r *failedForwardUpload) ClaimUpload(_ context.Context, _, _, _, token string) (domain.Attachment, error) {
	r.token = token
	return r.attachment, nil
}

// CompleteUpload имитирует истечение срока фиксации загрузки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - arg4: Идентификатор вложения.
//   - arg5: Токен попытки загрузки.
//   - arg6: Контрольная сумма файла.
func (r *failedForwardUpload) CompleteUpload(context.Context, string, string, string, string, string) (domain.Attachment, error) {
	return domain.Attachment{}, context.DeadlineExceeded
}

// AbortUpload запоминает вложение и токен освобождённой попытки загрузки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - id: Идентификатор вложения.
//   - token: Токен отменяемой попытки.
func (r *failedForwardUpload) AbortUpload(_ context.Context, id, token string) error {
	r.abortedID, r.abortedToken = id, token
	return nil
}

type forwardCopyStorage struct{ Storage }

// CopyAttachment имитирует успешное копирование вложения в хранилище.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Ключ исходного объекта.
//   - arg3: Ключ копии.
func (forwardCopyStorage) CopyAttachment(context.Context, string, string) error { return nil }

// TestForwardReleasesClaimOnUploadCommitFailure проверяет освобождение исходного захвата загрузки
// при ошибке фиксации пересланного вложения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestForwardReleasesClaimOnUploadCommitFailure(t *testing.T) {
	dest := domain.Attachment{ID: uuid.NewString(), Status: "pending"}
	repo := &failedForwardUpload{attachment: dest}
	svc := &Service{repo: repo, storage: forwardCopyStorage{}}
	source := domain.Attachment{ID: uuid.NewString(), Filename: "notes.txt", MimeType: "text/plain", Size: 5}
	_, err := svc.copyForwardAttachment(context.Background(), "user", "target", uuid.NewString(), source)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("expected upload commit error", err)
	}
	if repo.abortedID != dest.ID || repo.token == "" || repo.abortedToken != repo.token {
		t.Fatalf("failed to release original upload claim: got id=%q, want %q", repo.abortedID, dest.ID)
	}
}

// TestLiveAttachmentPolicyMetadataBodyAndExistingDownload проверяет применение текущего лимита к
// метаданным и телу загрузки с сохранением доступа к ранее загруженным файлам.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestLiveAttachmentPolicyMetadataBodyAndExistingDownload(t *testing.T) {
	ctx := context.Background()
	policy := &attachmentSettings{limit: 20 << 20}
	repo := &attachmentPolicyRepo{}
	storage := &attachmentPolicyStorage{}
	svc := (&Service{repo: repo, storage: storage, uploads: make(chan struct{}, 4)}).WithSettings(policy)
	request := domain.InitRequest{ClientRequestID: uuid.NewString(), Filename: "notes.txt", MimeType: "text/plain", Size: (10 << 20) + 1}
	if _, _, err := svc.InitAttachment(ctx, "user", "scope", request); err != nil {
		t.Fatal("raised metadata limit rejected", err)
	}
	repo.attachment = domain.Attachment{Filename: request.Filename, MimeType: request.MimeType, Size: request.Size}
	body := bytes.Repeat([]byte("a"), int(request.Size))
	if _, err := svc.Upload(ctx, "user", "scope", "attachment", bytes.NewReader(body)); err != nil || storage.writes != 1 {
		t.Fatal("raised body limit rejected", err)
	}
	policy.limit = 1024
	if _, _, err := svc.InitAttachment(ctx, "user", "scope", request); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("lowered metadata limit ignored", err)
	}
	if _, err := svc.Upload(ctx, "user", "scope", "attachment", bytes.NewReader(body)); !errors.Is(err, apperrors.ErrInvalidInput) || storage.writes != 1 {
		t.Fatal("lowered upload limit ignored", err)
	}
	storage.size = request.Size
	if _, err := svc.FinalizeAttachment(ctx, "user", "scope", "attachment"); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatal("lowered finalize limit ignored", err)
	}
	if _, _, err := svc.Download(ctx, "user", "scope", "attachment"); err != nil {
		t.Fatal("existing attachment became unreadable", err)
	}
	repo.attachment.Size = 1024
	if _, err := svc.Upload(ctx, "user", "scope", "attachment", bytes.NewReader(bytes.Repeat([]byte("x"), 1025))); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("oversized body with valid metadata accepted", err)
	}
	policy.err = errors.New("settings unavailable")
	repo.initialized = false
	if _, _, err := svc.InitAttachment(ctx, "user", "scope", request); !errors.Is(err, apperrors.ErrUnavailable) || repo.initialized {
		t.Fatal("failed settings read did not close new operation", err)
	}
}
