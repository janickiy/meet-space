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
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/users"
	"gorm.io/gorm"
)

// TestAuditMessageReactionsInEachChat проверяет операции с реакциями в разных видах чатов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMessageReactionsInEachChat(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	owner, member, outsider := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
	people := NewPersonalRepository(db)
	direct, _, err := people.GetOrCreate(ctx, owner, member)
	if err != nil {
		t.Fatal(err)
	}
	group, _, err := people.CreateGroup(ctx, owner, personal.CreateGroupRequest{ClientRequestID: uuid.NewString(), Name: "Reaction group", MemberIDs: []string{member}})
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, direct.ID, group.ID)
	meeting := uuid.NewString()
	if err := db.Exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,started_at) VALUES(?,?,'Reaction meeting',?,'active',now())", meeting, owner, uuid.NewString()[:32]).Error; err != nil {
		t.Fatal(err)
	}
	for i, account := range []string{owner, member} {
		role := []string{"owner", "participant"}[i]
		if err := db.Exec(`INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,admission_state,joined_at)
			VALUES(?,?,?,'Reaction tester',?,'joined','admitted',now())`, uuid.NewString(), meeting, account, role).Error; err != nil {
			t.Fatal(err)
		}
	}
	personalChat, meetingChat := NewDirectChatRepository(db), NewChatRepository(db)
	for _, scope := range []struct {
		name string
		id   string
		repo *ChatRepository
	}{
		{"direct", direct.ID, personalChat},
		{"group", group.ID, personalChat},
		{"conference", meeting, meetingChat},
	} {
		t.Run(scope.name, func(t *testing.T) {
			message := sendReactionTestMessage(t, scope.repo, owner, scope.id)

			// set изменяет реакцию пользователя и сверяет итоговый список реакций.
			//
			// @Parameters:
			//   - actor: Идентификатор пользователя.
			//   - emoji: Эмодзи реакции или пустая строка для её удаления.
			//   - expected: Ожидаемые реакции после изменения.
			set := func(actor, emoji string, expected ...chat.MessageReaction) {
				t.Helper()
				if expected == nil {
					expected = []chat.MessageReaction{}
				}
				got, err := scope.repo.SetReaction(ctx, actor, scope.id, message.ID, emoji)
				if err != nil || !reflect.DeepEqual(got, expected) {
					t.Fatalf("set %q: got %+v, want %+v, err=%v", emoji, got, expected, err)
				}
			}
			thumb := chat.MessageReaction{Emoji: "👍", Count: 1, Selected: true}
			heart := chat.MessageReaction{Emoji: "❤️", Count: 1, Selected: true}
			set(owner, "👍", thumb)
			set(owner, "👍", thumb)
			set(member, "👍", chat.MessageReaction{Emoji: "👍", Count: 2, Selected: true})
			thumb.Selected = false
			set(member, "❤️", heart, thumb)
			if _, err := scope.repo.SetReaction(ctx, outsider, scope.id, message.ID, "😂"); !errors.Is(err, apperrors.ErrForbidden) {
				t.Fatalf("non-member write: %v", err)
			}
			if _, err := scope.repo.SetReaction(ctx, owner, scope.id, message.ID, "👎"); !errors.Is(err, apperrors.ErrInvalidInput) {
				t.Fatalf("unsupported reaction: %v", err)
			}
			for _, viewer := range []string{owner, member} {
				expected := []chat.MessageReaction{
					{Emoji: "❤️", Count: 1, Selected: viewer == member},
					{Emoji: "👍", Count: 1, Selected: viewer == owner},
				}
				page, err := scope.repo.List(ctx, viewer, scope.id, "", 20)
				if err != nil || len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0].Reactions, expected) || page.Items[0].Version != message.Version {
					t.Fatalf("history for %s: %+v, err=%v", viewer, page, err)
				}
				window, err := scope.repo.ChatMessageContext(ctx, viewer, scope.id, message.ID)
				if err != nil || len(window.Items) != 1 || !reflect.DeepEqual(window.Items[0].Reactions, expected) {
					t.Fatalf("context for %s: %+v, err=%v", viewer, window, err)
				}
			}
			set(member, "", thumb)
			set(member, "", thumb)
			set(owner, "")
			thumb.Selected = true
			set(owner, "👍", thumb)
			item, err := scope.repo.Delete(ctx, owner, scope.id, message.ID)
			if err != nil || item.DeletedAt == nil || len(item.Reactions) != 0 {
				t.Fatalf("delete reacted message: %+v, err=%v", item, err)
			}
			if _, err := scope.repo.SetReaction(ctx, member, scope.id, message.ID, "🙏"); !errors.Is(err, apperrors.ErrNotFound) {
				t.Fatalf("deleted message reaction: %v", err)
			}
			var count int64
			if err := db.Table(scope.repo.reactionTable()).Where("message_id=?", message.ID).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("reaction rows after deletion: count=%d err=%v", count, err)
			}
		})
	}
	groupMessage := sendReactionTestMessage(t, personalChat, owner, group.ID)
	t.Run("concurrent group reactions", func(t *testing.T) {
		type result struct {
			reactions []chat.MessageReaction
			err       error
		}
		ready := make(chan struct{})
		results := make(chan result, 2)
		for _, actor := range []string{owner, member} {
			go func() {
				<-ready
				reactions, err := personalChat.SetReaction(ctx, actor, group.ID, groupMessage.ID, "😂")
				results <- result{reactions, err}
			}()
		}
		close(ready)
		counts := make(map[int]bool)
		for range 2 {
			got := <-results
			if got.err != nil || len(got.reactions) != 1 || got.reactions[0].Emoji != "😂" || !got.reactions[0].Selected {
				t.Errorf("concurrent reaction: %+v, err=%v", got.reactions, got.err)
				continue
			}
			counts[got.reactions[0].Count] = true
		}
		if !counts[1] || !counts[2] {
			t.Fatalf("concurrent transactions should return counts 1 and 2, got %v", counts)
		}
	})
	if item, err := personalChat.Edit(ctx, owner, group.ID, groupMessage.ID, chat.EditRequest{Text: "Edited reaction message"}); err != nil || len(item.Reactions) != 0 {
		t.Fatalf("message event payload includes viewer reactions: %+v, err=%v", item, err)
	}
	if page, err := personalChat.SearchMessagePage(ctx, member, group.ID, "Edited reaction message", "", 20); err != nil || len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0].Reactions, []chat.MessageReaction{{Emoji: "😂", Count: 2, Selected: true}}) {
		t.Fatalf("search did not preserve reactions after edit: %+v, err=%v", page, err)
	}
	if _, err := personalChat.SetReaction(ctx, member, direct.ID, groupMessage.ID, "😂"); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("wrong conversation: %v", err)
	}
	if err := people.LeaveGroup(ctx, member, group.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := personalChat.SetReaction(ctx, member, group.ID, groupMessage.ID, "😂"); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("former group member: %v", err)
	}
	directMessage := sendReactionTestMessage(t, personalChat, owner, direct.ID)
	if _, err := people.ClearDirectHistory(ctx, member, direct.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := personalChat.SetReaction(ctx, member, direct.ID, directMessage.ID, "😂"); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("cleared history message: %v", err)
	}
	call, _, err := NewCallRepository(db).Create(ctx, owner, member, uuid.NewString(), uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	var callMessage chat.Message
	if err := personalChat.messages(db).Where("call_id=?", call.ID).Take(&callMessage).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := personalChat.SetReaction(ctx, member, direct.ID, callMessage.ID, "😂"); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("call-history message: %v", err)
	}
	meetingMessage := sendReactionTestMessage(t, meetingChat, owner, meeting)
	if _, err := meetingChat.SetReaction(ctx, member, meeting, meetingMessage.ID, "🙏"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewConferenceRepository(db).Transition(ctx, meeting, owner, conferences.Finished); err != nil {
		t.Fatal(err)
	}
	for _, emoji := range []string{"😂", ""} {
		if _, err := meetingChat.SetReaction(ctx, member, meeting, meetingMessage.ID, emoji); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("write to finished conference: %v", err)
		}
	}
	page, err := meetingChat.List(ctx, member, meeting, "", 20)
	expected := []chat.MessageReaction{{Emoji: "🙏", Count: 1, Selected: true}}
	if err != nil || len(page.Items) != 2 || page.Items[1].ID != meetingMessage.ID || !reflect.DeepEqual(page.Items[1].Reactions, expected) {
		t.Fatalf("history for finished conference: %+v, err=%v", page, err)
	}
}

// TestAuditMessageReactionMigrationPreservesExistingMessages проверяет сохранность сообщений
// при миграции таблиц реакций.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMessageReactionMigrationPreservesExistingMessages(t *testing.T) {
	db := auditDatabase(t, 0)
	dir := copyTableMigrations(t, 105)
	if err := RunMigrations(db, dir); err != nil {
		t.Fatal(err)
	}
	owner, member := reactionAccount(t, db), reactionAccount(t, db)
	ctx := context.Background()
	// Use only migration 105 columns. Current conversation projections and
	// message writes also include the later encryption and safety fields.
	direct := personal.Conversation{ID: uuid.NewString()}
	if err := db.Exec(`WITH room AS (
		INSERT INTO conversations(id,user_low_id,user_high_id)
		VALUES(?,least(?::uuid,?::uuid),greatest(?::uuid,?::uuid))
		RETURNING id,user_low_id,user_high_id
	)
	INSERT INTO conversation_members(conversation_id,user_id)
	SELECT id,user_low_id FROM room UNION ALL SELECT id,user_high_id FROM room`,
		direct.ID, owner, member, owner, member).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewDirectChatRepository(db)
	request, fingerprint, err := chat.NormalizeSend(chat.SendRequest{ClientRequestID: uuid.NewString(), Text: "Legacy message"})
	if err != nil {
		t.Fatal(err)
	}
	message := chat.Message{ID: uuid.NewString(), ConversationID: direct.ID, SenderID: owner, ClientRequestID: request.ClientRequestID, RequestFingerprint: fingerprint, Text: request.Text, Version: 1}
	if err := db.Exec(`INSERT INTO conversation_messages(id,conversation_id,sender_user_id,client_request_id,request_fingerprint,text)
		VALUES(?,?,?,?,?,?)`, message.ID, direct.ID, owner, request.ClientRequestID, fingerprint, message.Text).Error; err != nil {
		t.Fatal(err)
	}
	if err := RunMigrations(db, tableMigrationDirectory()); err != nil {
		t.Fatal(err)
	}
	page, err := repo.List(ctx, member, direct.ID, "", 20)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != message.ID || page.Items[0].Text != message.Text || len(page.Items[0].Reactions) != 0 {
		t.Fatalf("legacy history after migration: %+v, err=%v", page, err)
	}
	got, err := repo.SetReaction(ctx, member, direct.ID, message.ID, "😮")
	want := []chat.MessageReaction{{Emoji: "😮", Count: 1, Selected: true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("react to legacy message: got %+v, want %+v, err=%v", got, want, err)
	}
}

// reactionAccount создаёт пользователя для проверки реакций и возвращает его идентификатор.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - db: Подключение к тестовой базе PostgreSQL.
func reactionAccount(t *testing.T, db *gorm.DB) string {
	t.Helper()
	id := uuid.NewString()
	if err := db.Create(&users.User{ID: id, Email: id + "@example.invalid", PasswordHash: "synthetic-not-a-login-hash"}).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

// sendReactionTestMessage отправляет сообщение для проверки реакций в выбранном чате.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - repo: Репозиторий сообщений.
//   - actor: Идентификатор отправителя.
//   - scope: Область переписки для отправки.
func sendReactionTestMessage(t *testing.T, repo *ChatRepository, actor, scope string) chat.Message {
	t.Helper()
	request, fingerprint, err := chat.NormalizeSend(chat.SendRequest{ClientRequestID: uuid.NewString(), Text: "Reaction test message"})
	if err != nil {
		t.Fatal(err)
	}
	message, created, err := repo.Send(context.Background(), actor, scope, request, fingerprint)
	if err != nil || !created {
		t.Fatalf("send: created=%v err=%v", created, err)
	}
	return message
}
