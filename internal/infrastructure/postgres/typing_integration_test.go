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
	"github.com/janickiy/meet-space/internal/domain/personal"
)

// TestAuditTypingOnlyBetweenActiveUnblockedDirectPeers проверяет доставку статуса набора только
// активным собеседникам личного чата без блокировки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditTypingOnlyBetweenActiveUnblockedDirectPeers(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	alice, bob, other := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
	repo := NewPersonalRepository(db)
	safety := NewChatSafetyRepository(db)
	dm, _, err := repo.GetOrCreate(ctx, alice, bob)
	if err != nil {
		t.Fatal(err)
	}
	group, _, err := repo.CreateGroup(ctx, alice, personal.CreateGroupRequest{ClientRequestID: uuid.NewString(), Name: "Group", MemberIDs: []string{bob}})
	if err != nil {
		t.Fatal(err)
	}

	// check проверяет выбор получателя события набора текста в чате.
	//
	// @Parameters:
	//   - actor: Идентификатор отправителя события.
	//   - id: Идентификатор чата.
	//   - want: Ожидаемый идентификатор собеседника.
	check := func(actor, id, want string) {
		t.Helper()
		peer, err := repo.TypingPeer(ctx, actor, id)
		if err != nil || peer != want {
			t.Fatalf("unexpected peer %q, want %q: %v", peer, want, err)
		}
	}
	check(alice, dm.ID, bob)
	check(bob, dm.ID, alice)
	check(other, dm.ID, "")
	check(alice, group.ID, "")
	check(alice, uuid.NewString(), "")
	if err := safety.SetUserBlock(ctx, bob, alice, true); err != nil {
		t.Fatal(err)
	}
	check(alice, dm.ID, "")
	check(bob, dm.ID, "")
	if err := safety.SetUserBlock(ctx, bob, alice, false); err != nil {
		t.Fatal(err)
	}
	check(alice, dm.ID, bob)
	if _, err := repo.HideDirectConversation(ctx, bob, dm.ID); err != nil {
		t.Fatal(err)
	}
	check(alice, dm.ID, "")
	check(bob, dm.ID, "")
}
