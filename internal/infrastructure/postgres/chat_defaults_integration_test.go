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
	chatusecase "github.com/janickiy/meet-space/internal/usecase/chat"
	"gorm.io/gorm"
)

// legacyChatFixture воссоздаёт состояние чатов до миграции 113 для проверки открытой
// истории и перехода к шифрованию.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - db: Подключение к тестовой базе PostgreSQL.
//   - ids: Идентификаторы чатов с прежними настройками.
func legacyChatFixture(t *testing.T, db *gorm.DB, ids ...string) {
	t.Helper()
	result := db.Exec("UPDATE conversations SET e2ee_enabled=false WHERE id IN ? AND e2ee_session_id IS NULL", ids)
	if result.Error != nil || result.RowsAffected != int64(len(ids)) {
		t.Fatalf("prepare legacy chats: rows=%d err=%v", result.RowsAffected, result.Error)
	}
}

// TestAuditNewChatEncryptionDefaults проверяет включение шифрования по умолчанию в новых чатах.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditNewChatEncryptionDefaults(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewPersonalRepository(db)
	svc, err := chatusecase.NewService(ctx, NewDirectChatRepository(db), &forwardAuditStorage{objects: map[string]forwardAuditObject{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"direct", "group", "call"} {
		t.Run(scope, func(t *testing.T) {
			owner, peer := reactionAccount(t, db), reactionAccount(t, db)
			var room personal.Conversation
			var err error
			switch scope {
			case "direct":
				room, _, err = repo.GetOrCreate(ctx, owner, peer)
			case "group":
				room, _, err = repo.CreateGroup(ctx, owner, personal.CreateGroupRequest{
					ClientRequestID: uuid.NewString(), Name: "Encrypted", MemberIDs: []string{peer},
				})
			case "call":
				call, _, callErr := NewCallRepository(db).Create(ctx, owner, peer, uuid.NewString(), uuid.NewString())
				if callErr != nil {
					t.Fatal(callErr)
				}
				room, err = repo.Get(ctx, peer, call.ConversationID)
			}
			if err != nil || !room.E2EEEnabled {
				t.Fatalf("new conversation: encrypted=%t err=%v", room.E2EEEnabled, err)
			}
			directory, err := repo.EncryptionDirectory(ctx, peer, room.ID)
			if err != nil || !directory.Enabled || directory.SessionID != nil {
				t.Fatalf("expected encryption pending the first session: %v", err)
			}
			plain := chat.SendRequest{ClientRequestID: uuid.NewString(), Text: "plaintext"}
			if _, _, err := svc.Send(ctx, peer, room.ID, plain); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("plaintext before enrollment: %v", err)
			}
			file := chat.InitRequest{ClientRequestID: uuid.NewString(), Filename: "plain.txt", MimeType: "text/plain", Size: 1}
			if _, _, err := svc.InitAttachment(ctx, peer, room.ID, file); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("plaintext file before enrollment: %v", err)
			}
			sender := newEncryptionDevice(t, db, peer, nil)
			incomplete := testSessionRequest(t, db, room.ID, sender)
			if err := repo.CreateEncryptionSession(ctx, peer, room.ID, incomplete); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("session missing an unenrolled member: %v", err)
			}
			// A member can send first once the owner has enrolled, without
			// the owner having to start a session for this chat.
			newEncryptionDevice(t, db, owner, nil)
			if err := repo.CreateEncryptionSession(ctx, peer, room.ID, incomplete); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("session omitted an enrolled member: %v", err)
			}
			session := testSessionRequest(t, db, room.ID, sender)
			if err := repo.CreateEncryptionSession(ctx, peer, room.ID, session); err != nil {
				t.Fatal(err)
			}
			frame := append([]byte{0, 1, 0, 2}, bytes.Repeat([]byte{1}, 128)...)
			msg, created, err := svc.Send(ctx, peer, room.ID, chat.SendRequest{
				ClientRequestID: uuid.NewString(), Ciphertext: frame, E2EEDeviceID: sender.deviceID, E2EESessionID: session.SessionID,
			})
			if err != nil || !created || msg.Text != "" || !bytes.Equal(msg.Ciphertext, frame) {
				t.Fatalf("first encrypted message: created=%t err=%v", created, err)
			}
		})
	}
}

// TestAuditSoloGroupEncryption проверяет шифрование группы с единственным участником.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditSoloGroupEncryption(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewPersonalRepository(db)
	owner, peer := reactionAccount(t, db), reactionAccount(t, db)
	device := newEncryptionDevice(t, db, owner, nil)
	newEncryptionDevice(t, db, peer, nil)
	group, _, err := repo.CreateGroup(ctx, owner, personal.CreateGroupRequest{
		ClientRequestID: uuid.NewString(), Name: "Private notes",
	})
	if err != nil || !group.E2EEEnabled {
		t.Fatalf("create solo group: %v", err)
	}
	session := testSessionRequest(t, db, group.ID, device)
	invalid := session
	invalid.Welcome = []byte("modified commit")
	if err := repo.CreateEncryptionSession(ctx, owner, group.ID, invalid); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("accepted unsigned solo commit: %v", err)
	}
	if err := repo.CreateEncryptionSession(ctx, owner, group.ID, session); err != nil {
		t.Fatalf("start solo session: %v", err)
	}
	svc, err := chatusecase.NewService(ctx, NewDirectChatRepository(db), &forwardAuditStorage{objects: map[string]forwardAuditObject{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	send := chat.SendRequest{
		ClientRequestID: uuid.NewString(), Ciphertext: append([]byte{0, 1, 0, 2}, bytes.Repeat([]byte{3}, 64)...),
		E2EEDeviceID: device.deviceID, E2EESessionID: session.SessionID,
	}
	if _, created, err := svc.Send(ctx, owner, group.ID, send); err != nil || !created {
		t.Fatalf("solo send: %v", err)
	}
	if _, _, err := repo.AddGroupMembers(ctx, owner, group.ID, []string{peer}); err != nil {
		t.Fatal(err)
	}
	directory, err := repo.EncryptionDirectory(ctx, owner, group.ID)
	if err != nil || !directory.Enabled || directory.SessionID != nil {
		t.Fatalf("adding a member did not invalidate the solo session: %v", err)
	}
	send.ClientRequestID = uuid.NewString()
	if _, _, err := svc.Send(ctx, owner, group.ID, send); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("reused solo session after adding member: %v", err)
	}

	// checkRecipients проверяет, что для создания сеанса шифрования группы нужен полный список
	// получателей.
	checkRecipients := func() {
		t.Helper()
		full := testSessionRequest(t, db, group.ID, device)
		omitted := full
		omitted.Recipients = nil
		if err := repo.CreateEncryptionSession(ctx, owner, group.ID, omitted); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("omitted recipient: %v", err)
		}
		if err := repo.CreateEncryptionSession(ctx, owner, group.ID, full); err != nil {
			t.Fatalf("full roster rejected: %v", err)
		}
	}
	checkRecipients()
	if err := repo.LeaveGroup(ctx, peer, group.ID); err != nil {
		t.Fatal(err)
	}
	// An owner alone in the group still has to include their other device.
	newEncryptionDevice(t, db, owner, device.root)
	checkRecipients()
}

// TestAuditChatDefaultMigrationPreservesExistingChats проверяет сохранение режима существующих
// чатов после смены настроек по умолчанию.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditChatDefaultMigrationPreservesExistingChats(t *testing.T) {
	db := auditDatabase(t, 0)
	if err := RunMigrations(db, copyTableMigrations(t, 112)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, peer, other := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
	repo := NewPersonalRepository(db)
	direct, _, err := repo.GetOrCreate(ctx, owner, peer)
	if err != nil {
		t.Fatal(err)
	}
	req := personal.CreateGroupRequest{ClientRequestID: uuid.NewString(), Name: "Legacy group", MemberIDs: []string{peer}}
	group, _, err := repo.CreateGroup(ctx, owner, req)
	if err != nil {
		t.Fatal(err)
	}
	messages := NewDirectChatRepository(db)
	history := sendReactionTestMessage(t, messages, owner, direct.ID)
	protected, _, err := repo.GetOrCreate(ctx, owner, other)
	if err != nil {
		t.Fatal(err)
	}
	_, session := setupE2EEConversation(t, db, protected.ID, owner, other)
	if err := RunMigrations(db, tableMigrationDirectory()); err != nil {
		t.Fatal(err)
	}
	if room, created, err := repo.GetOrCreate(ctx, peer, owner); err != nil || created || room.ID != direct.ID || room.E2EEEnabled {
		t.Fatalf("reopened direct chat changed: %v", err)
	}
	if room, created, err := repo.CreateGroup(ctx, owner, req); err != nil || created || room.ID != group.ID || room.E2EEEnabled {
		t.Fatalf("retried group creation changed encryption: %v", err)
	}
	if page, err := messages.List(ctx, peer, direct.ID, "", 10); err != nil || len(page.Items) != 1 || page.Items[0].Text != history.Text {
		t.Fatalf("lost existing messages: %v", err)
	}
	directory, err := repo.EncryptionDirectory(ctx, owner, protected.ID)
	if err != nil || !directory.Enabled || directory.SessionID == nil || *directory.SessionID != session {
		t.Fatalf("prior encrypted session changed: %v", err)
	}
	if room, created, err := repo.GetOrCreate(ctx, peer, other); err != nil || !created || !room.E2EEEnabled {
		t.Fatalf("new chat after upgrade failed to require encryption: %v", err)
	}
}
