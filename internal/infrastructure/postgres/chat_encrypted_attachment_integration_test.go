// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/users"
	chatusecase "github.com/janickiy/meet-space/internal/usecase/chat"
)

// TestAuditEncryptedAttachmentActivation проверяет допустимые форматы вложений и отмену
// незавершённых загрузок при включении шифрования.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditEncryptedAttachmentActivation(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	owner, peer := uuid.NewString(), uuid.NewString()
	for _, id := range []string{owner, peer} {
		if err := db.Create(&users.User{ID: id, Email: id + "@example.invalid", PasswordHash: "synthetic-not-a-login-hash"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	personalRepo := NewPersonalRepository(db)
	group, _, err := personalRepo.CreateGroup(ctx, owner, personal.CreateGroupRequest{
		ClientRequestID: uuid.NewString(), Name: "Group", MemberIDs: []string{peer},
	})
	if err != nil {
		t.Fatal(err)
	}
	direct, _, err := personalRepo.GetOrCreate(ctx, owner, peer)
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, group.ID, direct.ID)
	store := &forwardAuditStorage{objects: map[string]forwardAuditObject{}}
	repo := NewDirectChatRepository(db)
	svc, err := chatusecase.NewService(ctx, repo, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{direct.ID, group.ID} {
		encrypted := chat.InitRequest{ClientRequestID: uuid.NewString(), Filename: "encrypted.bin", MimeType: "application/octet-stream", Size: 17}
		plain := chat.InitRequest{ClientRequestID: uuid.NewString(), Filename: "notes.txt", MimeType: "text/plain", Size: 1}
		if _, _, err := svc.InitAttachment(ctx, owner, scope, encrypted); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatal("unprotected conversation allowed opaque files", err)
		}
		old, _, err := svc.InitAttachment(ctx, owner, scope, plain)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("UPDATE conversations SET e2ee_enabled=true WHERE id=?", scope).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Upload(ctx, owner, scope, old.ID, bytes.NewReader([]byte("x"))); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatal("stale upload survived activation", err)
		}
		plain.ClientRequestID = uuid.NewString()
		if _, _, err := svc.InitAttachment(ctx, owner, scope, plain); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatal("protected conversation allowed plaintext uploads", err)
		}
		file, _, err := svc.InitAttachment(ctx, owner, scope, encrypted)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Upload(ctx, owner, scope, file.ID, bytes.NewReader(make([]byte, 17))); err != nil {
			t.Fatal(err)
		}
		ready, err := svc.FinalizeAttachment(ctx, owner, scope, file.ID)
		if err != nil || ready.Status != "ready" || ready.ConversationID != scope || ready.Size != 17 || !chat.IsEncryptedAttachment(ready.Filename, ready.MimeType) {
			t.Fatal("opaque attachment failed finalization", err)
		}
		encrypted.ClientRequestID = uuid.NewString()
		encrypted.Size = chat.AbsoluteMaxAttachmentBytes + chat.EncryptedAttachmentTagBytes
		if _, _, err := repo.InitAttachment(ctx, owner, scope, encrypted); err != nil {
			t.Fatal("database rejected max-size ciphertext", err)
		}
	}
}
