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
	"github.com/janickiy/meet-space/internal/domain/folders"
	"github.com/janickiy/meet-space/internal/domain/personal"
	chatusecase "github.com/janickiy/meet-space/internal/usecase/chat"
	assets "github.com/janickiy/meet-space/internal/usecase/personal"
)

// TestAuditE2EEMessages проверяет соответствие сообщений сессии, устройству и
// режиму шифрования переписки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EEMessages(t *testing.T) {
	for _, scope := range []string{"direct", "group"} {
		t.Run(scope, func(t *testing.T) {
			db := auditDatabase(t)
			ctx := context.Background()
			owner, peer, other := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
			people, repo := NewPersonalRepository(db), NewDirectChatRepository(db)
			svc, err := chatusecase.NewService(ctx, repo, &forwardAuditStorage{objects: map[string]forwardAuditObject{}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			var room personal.Conversation
			if scope == "direct" {
				room, _, err = people.GetOrCreate(ctx, owner, peer)
			} else {
				room, _, err = people.CreateGroup(ctx, owner, personal.CreateGroupRequest{
					ClientRequestID: uuid.NewString(), Name: "Protected", MemberIDs: []string{peer},
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			outside, _, err := people.GetOrCreate(ctx, owner, other)
			if err != nil {
				t.Fatal(err)
			}
			legacyChatFixture(t, db, room.ID, outside.ID)
			legacy := sendReactionTestMessage(t, repo, owner, room.ID)
			plain := sendReactionTestMessage(t, repo, owner, outside.ID)
			device, session := setupE2EEConversation(t, db, room.ID, owner, peer)

			// frame формирует имитацию зашифрованного сообщения для проверки хранения и доступа.
			//
			// Synthetic opaque frames exercise storage and authorization. Clients do
			// the MLS authentication and decryption.
			//
			// @Parameters:
			//   - marker: Байт, повторяемый в теле сообщения.
			frame := func(marker byte) []byte {
				return append([]byte{0, 1, 0, 2}, bytes.Repeat([]byte{marker}, 128)...)
			}
			send := chat.SendRequest{
				ClientRequestID: plain.ClientRequestID, Ciphertext: frame(1),
				E2EEDeviceID: device, E2EESessionID: session,
			}
			stale := send
			stale.E2EESessionID = uuid.NewString()
			if _, _, err := svc.Send(ctx, owner, room.ID, stale); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("wrong session: %v", err)
			}
			if _, _, err := svc.Send(ctx, peer, room.ID, send); !errors.Is(err, apperrors.ErrForbidden) {
				t.Fatalf("using another account's device: %v", err)
			}
			invalid := send
			invalid.ClientRequestID = uuid.NewString()
			if _, _, err := svc.Send(ctx, owner, outside.ID, invalid); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("encrypted frame in plaintext room: %v", err)
			}
			if _, _, err := svc.Send(ctx, peer, room.ID, chat.SendRequest{ClientRequestID: uuid.NewString(), Text: "plain"}); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("plaintext in protected room: %v", err)
			}
			if err := db.Exec("UPDATE conversation_messages SET text='stale writer' WHERE id=?", legacy.ID).Error; err == nil {
				t.Fatal("database accepted an old client's plaintext write")
			}
			msg, created, err := svc.Send(ctx, owner, room.ID, send)
			if err != nil || !created || msg.Text != "" || !bytes.Equal(msg.Ciphertext, send.Ciphertext) {
				t.Fatalf("send: created=%v err=%v item=%+v", created, err, msg)
			}
			if outsidePage, err := repo.List(ctx, other, room.ID, "", 10); !errors.Is(err, apperrors.ErrForbidden) || len(outsidePage.Items) != 0 {
				t.Fatalf("non-member history: %v", err)
			}
			if window, err := repo.ChatMessageContext(ctx, other, room.ID, msg.ID); !errors.Is(err, apperrors.ErrForbidden) || len(window.Items) != 0 {
				t.Fatalf("non-member message context: %v", err)
			}
			if _, err := repo.ChatMessageContext(ctx, owner, outside.ID, msg.ID); !errors.Is(err, apperrors.ErrNotFound) {
				t.Fatalf("cross-conversation context: %v", err)
			}
			if ok, err := people.WithConversationMessageDelivery(ctx, room.ID, other, msg.ID, func(bool, int64) error {
				t.Fatal("delivered to a non-member")
				return nil
			}); err != nil || ok {
				t.Fatalf("non-member delivery: %v %v", ok, err)
			}
			if replay, created, err := svc.Send(ctx, owner, room.ID, send); err != nil || created || replay.ID != msg.ID {
				t.Fatalf("retry: created=%v err=%v", created, err)
			}
			changed := send
			changed.Ciphertext = frame(2)
			if _, _, err := svc.Send(ctx, owner, room.ID, changed); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("changed retry: %v", err)
			}
			info, err := people.Get(ctx, peer, room.ID)
			if err != nil || !info.E2EEEnabled || info.Preview != "Зашифрованное сообщение" {
				t.Fatalf("conversation preview: %+v %v", info, err)
			}
			list, err := people.List(ctx, peer, "", 10)
			if err != nil || len(list.Items) != 1 || !list.Items[0].E2EEEnabled || list.Items[0].Preview != info.Preview {
				t.Fatalf("conversation list: %+v %v", list, err)
			}
			candidates, err := NewFolderRepository(db).Candidates(ctx, peer, "", "", 10, folders.Filter{})
			if err != nil || len(candidates.Items) != 1 {
				t.Fatalf("folder candidates: %+v %v", candidates, err)
			}
			if item := candidates.Items[0].Item.(personal.Conversation); !item.E2EEEnabled || item.Preview != info.Preview {
				t.Fatalf("folder preview: %+v", item)
			}
			var metadataOnly bool
			if err := db.Raw(`SELECT payload - ARRAY['conversationId','conversationType','messageId','isReply']::text[] = '{}'::jsonb
				FROM notifications WHERE user_id=? AND dedup_key=?`, peer, "conversation-message:"+msg.ID).Row().Scan(&metadataOnly); err != nil || !metadataOnly {
				t.Fatalf("notification must contain only routing data: %v", err)
			}
			page, err := repo.List(ctx, peer, room.ID, "", 10)
			if err != nil || len(page.Items) != 2 {
				t.Fatalf("expected old and new messages: %v", err)
			}
			for _, m := range page.Items {
				if m.ID == legacy.ID {
					if m.Text != legacy.Text || m.Ciphertext != nil {
						t.Fatal("legacy history changed")
					}
					continue
				}
				if m.ID != msg.ID || m.Text != "" || !bytes.Equal(m.Ciphertext, send.Ciphertext) ||
					m.E2EEDeviceID == nil || *m.E2EEDeviceID != device || m.E2EESessionID == nil ||
					*m.E2EESessionID != session || m.ClientRequestID != send.ClientRequestID {
					t.Fatalf("missing recipient metadata: %+v", m)
				}
			}
			for _, id := range []string{legacy.ID, msg.ID} {
				if _, err := svc.Edit(ctx, owner, room.ID, id, chat.EditRequest{Text: "plaintext edit"}); !errors.Is(err, apperrors.ErrConflict) {
					t.Fatalf("plaintext edit: %v", err)
				}
			}
			edit := chat.EditRequest{ExpectedVersion: 1, Ciphertext: frame(3), E2EESessionID: session, E2EEDeviceID: device}
			for range 2 {
				updated, err := svc.Edit(ctx, owner, room.ID, msg.ID, edit)
				if err != nil || updated.Version != 2 || !bytes.Equal(updated.Ciphertext, edit.Ciphertext) ||
					updated.ClientRequestID != send.ClientRequestID {
					t.Fatalf("edit/retry: %+v %v", updated, err)
				}
			}
			edit.Ciphertext = frame(4)
			if _, err := svc.Edit(ctx, owner, room.ID, msg.ID, edit); !errors.Is(err, apperrors.ErrConflict) {
				t.Fatalf("stale edit: %v", err)
			}
			var sent int
			if err := db.Raw("SELECT sent FROM e2ee_session_senders WHERE session_id=? AND device_id=?", session, device).Row().Scan(&sent); err != nil || sent != 2 {
				t.Fatalf("unexpected sender count after retries: %d %v", sent, err)
			}
			for _, pair := range []struct{ source, target, message string }{
				{outside.ID, room.ID, plain.ID}, {room.ID, outside.ID, msg.ID},
			} {
				_, _, err := svc.Forward(ctx, owner, pair.target, chat.ForwardRequest{
					SourceType: "conversation", SourceID: pair.source, ClientRequestID: uuid.NewString(), MessageIDs: []string{pair.message},
				})
				if !errors.Is(err, apperrors.ErrConflict) {
					t.Fatalf("forward: %v", err)
				}
			}
			if scope == "direct" {
				if _, err := people.ClearDirectHistory(ctx, peer, room.ID); err != nil {
					t.Fatal(err)
				}
			}
			reply := send
			reply.ClientRequestID, reply.ReplyTo, reply.Ciphertext = uuid.NewString(), msg.ID, frame(5)
			if sent, _, err := svc.Send(ctx, owner, room.ID, reply); err != nil ||
				sent.ReplyPreview == nil || sent.ReplyPreview.Text != "Зашифрованное сообщение" {
				t.Fatalf("encrypted reply preview: %+v %v", sent, err)
			}
			if scope == "direct" {
				page, err = repo.List(ctx, peer, room.ID, "", 10)
				if err != nil || len(page.Items) != 1 || page.Items[0].ReplyPreview != nil ||
					page.Items[0].ReplyTo == nil || *page.Items[0].ReplyTo != msg.ID {
					t.Fatalf("authenticated metadata after clearing history: %+v %v", page, err)
				}
			}
			if item, err := svc.Delete(ctx, owner, room.ID, msg.ID); err != nil || item.DeletedAt == nil ||
				item.Ciphertext != nil || item.E2EEDeviceID != nil || item.E2EESessionID != nil {
				t.Fatalf("encrypted delete: %+v %v", item, err)
			}
			var cleared bool
			if err := db.Raw("SELECT ciphertext IS NULL AND e2ee_device_id IS NULL AND e2ee_session_id IS NULL FROM conversation_messages WHERE id=?", msg.ID).Row().Scan(&cleared); err != nil || !cleared {
				t.Fatalf("ciphertext not removed from database: %v", err)
			}
		})
	}
}

// TestAuditE2EEAttachmentBinding проверяет привязку зашифрованного файла к сообщению при
// отправке, правке и скачивании.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EEAttachmentBinding(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	owner, peer := reactionAccount(t, db), reactionAccount(t, db)
	room, _, err := NewPersonalRepository(db).GetOrCreate(ctx, owner, peer)
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, room.ID)
	svc, err := chatusecase.NewService(ctx, NewDirectChatRepository(db), &forwardAuditStorage{objects: map[string]forwardAuditObject{}}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// upload загружает вложение, завершает загрузку и возвращает идентификатор файла.
	//
	// @Parameters:
	//   - name: Имя файла.
	//   - mime: MIME-тип вложения.
	//   - data: Содержимое файла.
	upload := func(name, mime string, data []byte) string {
		t.Helper()
		item, _, err := svc.InitAttachment(ctx, owner, room.ID, chat.InitRequest{
			ClientRequestID: uuid.NewString(), Filename: name, MimeType: mime, Size: int64(len(data)),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Upload(ctx, owner, room.ID, item.ID, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.FinalizeAttachment(ctx, owner, room.ID, item.ID); err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	old := upload("draft.txt", "text/plain", []byte("plain draft"))
	device, session := setupE2EEConversation(t, db, room.ID, owner, peer)
	request := chat.SendRequest{
		ClientRequestID: uuid.NewString(), E2EEDeviceID: device, E2EESessionID: session,
		Ciphertext: append([]byte{0, 1, 0, 2}, bytes.Repeat([]byte{42}, 64)...), AttachmentIDs: []string{old},
	}
	if _, _, err := svc.Send(ctx, owner, room.ID, request); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("plaintext draft accepted after activation: %v", err)
	}
	file := upload("encrypted.bin", "application/octet-stream", bytes.Repeat([]byte{77}, 64))
	request.AttachmentIDs = []string{file}
	message, created, err := svc.Send(ctx, owner, room.ID, request)
	if err != nil || !created || len(message.Attachments) != 1 || message.Attachments[0].ID != file {
		t.Fatalf("encrypted file send: %+v %v", message, err)
	}
	edit := chat.EditRequest{
		ExpectedVersion: message.Version, E2EEDeviceID: device, E2EESessionID: session,
		Ciphertext: append([]byte{0, 1, 0, 2}, bytes.Repeat([]byte{43}, 64)...),
	}
	updated, err := svc.Edit(ctx, owner, room.ID, message.ID, edit)
	if err != nil || len(updated.Attachments) != 1 || updated.Attachments[0].ID != file || updated.ClientRequestID != message.ClientRequestID {
		t.Fatalf("attachment metadata after edit: %+v %v", updated, err)
	}
	files := NewPersonalAssetRepository(db)
	if handled, asset, err := files.GroupAttachment(ctx, peer, room.ID, file); err != nil || !handled || asset.Size != 64 {
		t.Fatal("encrypted direct download must use the authenticated content route", err)
	}

	// visit проверяет доступ пользователя к зашифрованному файлу и сверяет его имя и размер при
	// успешном чтении.
	//
	// @Parameters:
	//   - user: Идентификатор пользователя.
	visit := func(user string) error {
		return files.VisitAsset(ctx, user, room.ID, file, func(a assets.Asset) error {
			if a.Size != 64 || a.Filename != "encrypted.bin" {
				t.Fatal("unexpected encrypted file")
			}
			return nil
		})
	}
	if err := visit(peer); err != nil {
		t.Fatal(err)
	}
	if err := visit(reactionAccount(t, db)); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatal("non-member downloaded an attachment", err)
	}
	if _, err := NewPersonalRepository(db).ClearDirectHistory(ctx, peer, room.ID); err != nil {
		t.Fatal(err)
	}
	if err := visit(peer); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatal("cleared history exposed encrypted file", err)
	}
	if err := visit(owner); err != nil {
		t.Fatal("clearing peer history affected owner", err)
	}
}
