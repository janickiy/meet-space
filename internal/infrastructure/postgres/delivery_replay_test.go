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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	api "github.com/janickiy/meet-space/internal/domain/integrations"
	"github.com/janickiy/meet-space/internal/domain/jobs"
	u "github.com/janickiy/meet-space/internal/usecase/integrations"
)

type countingDelivery struct{ count int }

// Send подсчитывает отправки писем при повторной обработке задания.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Письмо из задания доставки.
func (m *countingDelivery) Send(context.Context, api.EmailMessage) error { m.count++; return nil }

// TestDeliveryFencesExpiredAndCompletedAttempts проверяет защиту от повторной доставки по
// истёкшим и завершённым попыткам.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDeliveryFencesExpiredAndCompletedAttempts(t *testing.T) {
	db := auditDatabase(t)
	ctx := t.Context()

	// exec выполняет SQL-команду в тестовой базе и останавливает тест при ошибке.
	//
	// @Parameters:
	//   - sql: Текст SQL-команды.
	//   - args: Значения параметров команды.
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	user, meeting, notification := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,'fixture')", user, user+"@example.invalid")
	exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,scheduled_at) VALUES(?,?,'fixture',?,'scheduled',now()+interval '1 hour')", meeting, user, uuid.NewString()[:32])
	exec("INSERT INTO conference_participants(conference_id,user_id,display_name,role) VALUES(?,?,'owner','owner')", meeting, user)
	exec("INSERT INTO notification_preferences(user_id,email) VALUES(?,TRUE)", user)
	exec("INSERT INTO notifications(id,user_id,type,payload,dedup_key) VALUES(?,?,'conference.soon',jsonb_build_object('conferenceId',?::uuid),?)", notification, user, meeting, notification)
	exec("UPDATE background_jobs SET available_at=now()+interval '1 hour' WHERE kind='integrations.delivery' AND payload->>'channel'='push'")
	repo := NewJobRepository(db)

	// claim берёт из очереди задание доставки уведомления с арендой на одну минуту.
	claim := func() jobs.Job {
		t.Helper()
		j, ok, err := repo.Claim(ctx, "integrations.delivery", time.Minute)
		if !ok || err != nil {
			t.Fatalf("claim: %v %v", ok, err)
		}
		return j
	}

	// expire переносит срок окончания аренды задания в прошлое для проверки повторной выдачи.
	//
	// @Parameters:
	//   - j: Выданное задание.
	expire := func(j jobs.Job) {
		t.Helper()
		exec("UPDATE background_jobs SET lease_until=now()-interval '1 second' WHERE id=?", j.ID)
	}
	provider := &countingDelivery{}
	service, err := u.NewService(NewIntegrationRepository(db), api.Providers{Email: provider, Capabilities: api.Capabilities{Email: "mock"}}, nil, u.Options{PublicURL: "https://example.invalid"})
	if err != nil {
		t.Fatal(err)
	}
	first := claim()
	var exhausted jobs.Error
	if err := service.RecoverDelivery(ctx, first); !errors.As(err, &exhausted) || exhausted.Code != "attempts_exhausted" || provider.count != 0 {
		t.Fatalf("recovery without a receipt: calls=%d, error=%v", provider.count, err)
	}
	expire(first)
	second := claim()
	if err = service.Handle(ctx, first); !errors.Is(err, jobs.ErrLeaseLost) || provider.count != 0 {
		t.Errorf("old lease reached provider: calls=%d, error=%v", provider.count, err)
	}
	if err = service.Handle(ctx, second); err != nil {
		t.Fatal(err)
	}
	before := provider.count
	expire(second)
	third := claim()
	if err = service.Handle(ctx, third); err != nil {
		t.Fatal(err)
	}
	if provider.count != before {
		t.Errorf("persisted delivery sent again: calls %d -> %d", before, provider.count)
	}
	if err = service.RecoverDelivery(ctx, third); err != nil || provider.count != before {
		t.Fatalf("recovery of the final attempt: calls=%d, error=%v", provider.count, err)
	}
	if err = repo.Finish(ctx, third, "done", "", nil); err != nil {
		t.Fatal(err)
	}
}

// TestInvitationReplayPreservesStatusAndManualRetry проверяет сохранение статуса приглашения и
// ручного повтора при повторной обработке.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestInvitationReplayPreservesStatusAndManualRetry(t *testing.T) {
	db := auditDatabase(t)
	ctx := t.Context()
	owner, room := uuid.NewString(), uuid.NewString()
	if err := db.Exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,'fixture')", owner, owner+"@example.invalid").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO conferences(id,owner_id,title,invite_code,status,scheduled_at) VALUES(?,?,'fixture',?,'scheduled',now()+interval '1 hour')", room, owner, uuid.NewString()[:32]).Error; err != nil {
		t.Fatal(err)
	}
	invitations := NewConferenceInvitationRepository(db)
	request := conferences.InvitationRequest{Emails: []string{"guest@example.invalid"}}

	// invite приглашает участника в конференцию и возвращает статус приглашения.
	invite := func() string {
		t.Helper()
		results, err := invitations.Invite(ctx, owner, room, request)
		if err != nil || len(results) != 1 {
			t.Fatalf("invite: %v %v", results, err)
		}
		return results[0].Status
	}
	queue := NewJobRepository(db)

	// claim берёт из очереди задание отправки приглашения с арендой на одну минуту.
	claim := func() jobs.Job {
		t.Helper()
		j, ok, err := queue.Claim(ctx, "integrations.invitation", time.Minute)
		if !ok || err != nil {
			t.Fatalf("claim: %v %v", ok, err)
		}
		return j
	}

	// expire переносит срок окончания аренды задания в прошлое для проверки повторной выдачи.
	//
	// @Parameters:
	//   - j: Выданное задание.
	expire := func(j jobs.Job) {
		t.Helper()
		if err := db.Exec("UPDATE background_jobs SET lease_until=now()-interval '1 second' WHERE id=?", j.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	provider := &countingDelivery{}
	ir := NewIntegrationRepository(db)
	service, err := u.NewService(ir, api.Providers{Email: provider, Capabilities: api.Capabilities{Email: "mock"}}, nil, u.Options{PublicURL: "https://example.invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if status := invite(); status != "queued" {
		t.Fatalf("first invite: %s", status)
	}
	first := claim()
	var failure jobs.Error
	if err := service.RecoverDelivery(ctx, first); !errors.As(err, &failure) || failure.Code != "attempts_exhausted" || provider.count != 0 {
		t.Fatalf("recovery sent a pending invite: calls=%d err=%v", provider.count, err)
	}
	if err := service.FailJob(ctx, first, "provider_failed"); err != nil {
		t.Fatal(err)
	}
	expire(first)
	replay := claim()
	if err := service.Handle(ctx, replay); !errors.As(err, &failure) || failure.Code != "provider_failed" {
		t.Fatalf("persisted failure changed: %v", err)
	}
	if err := service.RecoverDelivery(ctx, replay); !errors.As(err, &failure) || failure.Code != "provider_failed" {
		t.Fatalf("could not restore failed invite on the final attempt: %v", err)
	}
	if err := queue.Finish(ctx, replay, "failed", failure.Code, nil); err != nil {
		t.Fatal(err)
	}
	if status := invite(); status != "queued" {
		t.Fatalf("failed invite could not be retried: %s", status)
	}
	retry := claim()
	if err := service.Handle(ctx, retry); err != nil {
		t.Fatal(err)
	}
	expire(retry)
	replay = claim()
	if err := service.Handle(ctx, replay); err != nil || provider.count != 1 {
		t.Fatalf("cannot restore sent invite: calls=%d err=%v", provider.count, err)
	}
	if err := service.RecoverDelivery(ctx, replay); err != nil || provider.count != 1 {
		t.Fatalf("cannot restore sent invite on the final attempt: calls=%d err=%v", provider.count, err)
	}
}
