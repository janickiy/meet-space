// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// TestConferenceMaterialsContinuePastConsumedMessage проверяет продолжение выдачи материалов
// конференции после обработанного сообщения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestConferenceMaterialsContinuePastConsumedMessage(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	owner, meeting := uuid.NewString(), uuid.NewString()
	if err := db.Create(&users.User{ID: owner, Email: "owner@example.invalid", PasswordHash: "synthetic"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,started_at) VALUES(?,?,'Materials',?,'active',now())", meeting, owner, uuid.NewString()[:32]).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,admission_state,joined_at)
		VALUES(?,?,?,'Owner','owner','joined','admitted',now())`, uuid.NewString(), meeting, owner).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewChatRepository(db)
	for _, body := range []string{
		"https://example.invalid/old",
		"https://example.invalid/middle",
		"Шаблон адреса https://<домен>",
		"https://example.invalid/first https://example.invalid/second",
	} {
		request, fingerprint, err := chat.NormalizeSend(chat.SendRequest{ClientRequestID: uuid.NewString(), Text: body})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := repo.Send(ctx, owner, meeting, request, fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	var cursor string
	for i, path := range []string{"first", "second", "middle", "old"} {
		if i > 0 && cursor == "" {
			t.Fatalf("pagination ended after %d of 4 links", i)
		}
		page, err := repo.ChatMaterials(ctx, owner, meeting, "link", cursor, 1)
		if err != nil || len(page.Items) != 1 || page.Items[0].URL != "https://example.invalid/"+path {
			t.Fatalf("page %d: want %s, got %+v, err=%v", i+1, path, page, err)
		}
		cursor = page.NextCursor
	}
	if cursor != "" {
		t.Fatal("unexpected cursor after the last link")
	}
}
