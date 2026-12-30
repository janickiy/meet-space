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
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/admin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/personal"
)

// TestAuditBlocksPrivateContactAndPreservesHistory проверяет ограничения личного общения после
// блокировки и сохранность истории.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditBlocksPrivateContactAndPreservesHistory(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	alice, bob := reactionAccount(t, db), reactionAccount(t, db)
	people := NewPersonalRepository(db)
	messaging := NewDirectChatRepository(db)
	safety := NewChatSafetyRepository(db)
	calls := NewCallRepository(db)
	dm, _, err := people.GetOrCreate(ctx, alice, bob)
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, dm.ID)
	history := sendReactionTestMessage(t, messaging, alice, dm.ID)
	call, _, err := calls.Create(ctx, alice, bob, uuid.NewString(), uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := safety.SetUserBlock(ctx, alice, bob, true); err != nil {
			t.Fatal(err)
		}
	}
	if blocked, err := safety.BlockedByCaller(ctx, alice, bob); !blocked || err != nil {
		t.Fatalf("blocking actor state: %v, %v", blocked, err)
	}
	if blocked, err := safety.BlockedByCaller(ctx, bob, alice); blocked || err != nil {
		t.Fatalf("counterpart's private setting was revealed: %v, %v", blocked, err)
	}
	if _, _, err := calls.Change(ctx, bob, call.ID, "accept", uuid.NewString()); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("blocked incoming call accepted: %v", err)
	}
	if _, _, err := calls.Change(ctx, alice, call.ID, "cancel", call.CallerClientID); err != nil {
		t.Fatalf("cannot cancel blocked call: %v", err)
	}
	for _, pair := range [][2]string{{alice, bob}, {bob, alice}} {
		if _, _, err := calls.Create(ctx, pair[0], pair[1], uuid.NewString(), uuid.NewString()); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("direct call bypassed the block: %v", err)
		}
		request := chat.SendRequest{ClientRequestID: uuid.NewString(), Text: "blocked message"}
		if _, _, err := messaging.Send(ctx, pair[0], dm.ID, request, strings.Repeat("0", 64)); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("direct chat bypassed the block: %v", err)
		}
	}
	if _, err := messaging.Edit(ctx, alice, dm.ID, history.ID, chat.EditRequest{Text: "blocked edit"}); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("direct message edit bypassed the block: %v", err)
	}
	if _, err := messaging.SetReaction(ctx, bob, dm.ID, history.ID, "👍"); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("direct reaction bypassed the block: %v", err)
	}
	forward := chat.ForwardRequest{ClientRequestID: uuid.NewString(), SourceType: "conversation", SourceID: dm.ID, MessageIDs: []string{history.ID}}
	if _, err := messaging.PrepareForward(ctx, alice, dm.ID, forward, strings.Repeat("f", 64)); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("forward bypassed the block: %v", err)
	}
	if page, err := messaging.List(ctx, bob, dm.ID, "", 20); err != nil || len(page.Items) < 1 {
		t.Fatalf("block hid history: %+v, %v", page, err)
	}
	group, _, err := people.CreateGroup(ctx, alice, personal.CreateGroupRequest{ClientRequestID: uuid.NewString(), Name: "Shared group", MemberIDs: []string{bob}})
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, group.ID)
	sendReactionTestMessage(t, messaging, bob, group.ID)
	if err := safety.SetUserBlock(ctx, bob, alice, false); err != nil {
		t.Fatal(err)
	}
	if blocked, err := safety.BlockedByCaller(ctx, alice, bob); !blocked || err != nil {
		t.Fatalf("counterpart changed Alice's block: %v, %v", blocked, err)
	}
	if err := safety.SetUserBlock(ctx, alice, bob, false); err != nil {
		t.Fatal(err)
	}
	sendReactionTestMessage(t, messaging, bob, dm.ID)
	if _, _, err := calls.Create(ctx, bob, alice, uuid.NewString(), uuid.NewString()); err != nil {
		t.Fatalf("unblock did not restore direct calls: %v", err)
	}
}

// TestAuditChatReportsRequireVisibleTargetsAndAreReviewable проверяет видимость объекта жалобы в
// чате и доступность жалобы для рассмотрения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditChatReportsRequireVisibleTargetsAndAreReviewable(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	alice, bob, outsider := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
	dm, _, err := NewPersonalRepository(db).GetOrCreate(ctx, alice, bob)
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, dm.ID)
	message := sendReactionTestMessage(t, NewDirectChatRepository(db), bob, dm.ID)
	safety := NewChatSafetyRepository(db)
	report := chat.SafetyReportRequest{UserID: bob, ConversationID: dm.ID, MessageID: &message.ID, Reason: "Спам"}
	if err := safety.SubmitSafetyReport(ctx, outsider, report); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("outsider could report private message: %v", err)
	}
	incorrect := report
	incorrect.UserID = outsider
	if err := safety.SubmitSafetyReport(ctx, alice, incorrect); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("false author accepted: %v", err)
	}
	for range 2 {
		if err := safety.SubmitSafetyReport(ctx, alice, report); err != nil {
			t.Fatal(err)
		}
	}
	userReport := report
	userReport.MessageID = nil
	if err := safety.SubmitSafetyReport(ctx, alice, userReport); err != nil {
		t.Fatal(err)
	}
	adminRepo := NewAdminRepository(db)
	page, err := adminRepo.SafetyReports(ctx, admin.Query{})
	if err != nil || len(page.Items) != 2 || page.Total != 2 {
		t.Fatalf("expected exactly two pending reports: %+v, %v", page, err)
	}
	for _, row := range page.Items {
		if row.ReporterUserID != alice || row.TargetUserID != bob || row.Reason != "Спам" || row.ReviewedAt != nil {
			t.Fatalf("unexpected report: %+v", row)
		}
		if row.MessageID != nil && (row.MessagePreview == nil || *row.MessagePreview != message.Text) {
			t.Fatalf("missing reported message excerpt: %+v", row)
		}
	}
	if err := adminRepo.ReviewSafetyReport(ctx, page.Items[0].ID, admin.AuditInput{Username: "test-admin"}); err != nil {
		t.Fatal(err)
	}
	reviewed, err := adminRepo.SafetyReports(ctx, admin.Query{Status: "reviewed"})
	if err != nil || reviewed.Total != 1 || reviewed.Items[0].ReviewedAt == nil {
		t.Fatalf("reviewed report unavailable: %+v, %v", reviewed, err)
	}
}

// TestAuditConferenceReportsRequireAdmissionAndCorrectAuthor проверяет допуск в конференцию и
// соответствие автора при жалобе на сообщение.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditConferenceReportsRequireAdmissionAndCorrectAuthor(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	owner, member, outsider := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
	conference := uuid.NewString()
	if err := db.Exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,started_at) VALUES(?,?,'Meeting',?,'active',now())", conference, owner, uuid.NewString()[:32]).Error; err != nil {
		t.Fatal(err)
	}
	for account, role := range map[string]string{owner: "owner", member: "participant"} {
		if err := db.Exec(`INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,admission_state,joined_at)
			VALUES(?,?,?,'Tester',?,'joined','admitted',now())`, uuid.NewString(), conference, account, role).Error; err != nil {
			t.Fatal(err)
		}
	}
	msg := sendReactionTestMessage(t, NewChatRepository(db), member, conference)
	safety := NewChatSafetyRepository(db)
	report := chat.SafetyReportRequest{UserID: member, ConferenceID: conference, MessageID: &msg.ID, Reason: "Нарушение правил"}
	if err := safety.SubmitSafetyReport(ctx, outsider, report); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("outsider could report private meeting: %v", err)
	}
	incorrect := report
	incorrect.UserID = outsider
	if err := safety.SubmitSafetyReport(ctx, owner, incorrect); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("false author accepted: %v", err)
	}
	for range 2 {
		if err := safety.SubmitSafetyReport(ctx, owner, report); err != nil {
			t.Fatal(err)
		}
	}
	report.MessageID = nil
	if err := safety.SubmitSafetyReport(ctx, owner, report); err != nil {
		t.Fatal(err)
	}
	page, err := NewAdminRepository(db).SafetyReports(ctx, admin.Query{})
	if err != nil || len(page.Items) != 2 || page.Total != 2 {
		t.Fatalf("expected exactly two pending reports: %+v, %v", page, err)
	}
	for _, row := range page.Items {
		if row.ConferenceID == nil || *row.ConferenceID != conference || row.ConversationID != nil {
			t.Fatalf("incorrect meeting scope: %+v", row)
		}
		if row.MessageID != nil && (row.MessagePreview == nil || *row.MessagePreview != msg.Text) {
			t.Fatalf("missing meeting message excerpt: %+v", row)
		}
	}
}
