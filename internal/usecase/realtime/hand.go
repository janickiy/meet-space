// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package realtime

import (
	"context"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	domain "github.com/janickiy/meet-space/internal/domain/realtime"
)

// Хранилище атомарно обновляет присутствие и публикует changed при изменении.
type handStore interface {
	// SetHand меняет отметки поднятой руки у выбранных участников в рамках текущего сеанса.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: сеанс участника конференции.
	//   - arg3: идентификаторы участников, для которых изменяется состояние руки.
	//   - arg4: true для поднятия руки, false для её опускания.
	SetHand(context.Context, domain.Session, []string, bool) error
}

// SetHand проверяет сеанс и меняет отметки поднятой руки с учётом роли участника конференции.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - session: сеанс участника конференции.
//   - change: требуемое состояние руки и область действия команды.
func (h *Hub) SetHand(ctx context.Context, session domain.Session, change domain.HandChange) error {
	if change.All && (change.Raised || change.ParticipantID != "") {
		return apperrors.ErrInvalidInput
	}
	if err := h.Check(ctx); err != nil {
		return err
	}
	store, ok := h.store.(handStore)
	if !ok {
		return apperrors.ErrUnavailable
	}
	if err := h.ValidateSession(ctx, session); err != nil {
		return err
	}
	status, roster, err := h.repo.Roster(ctx, session.ConferenceID)
	if err != nil {
		return err
	}
	if status != conferences.Active {
		return apperrors.ErrConflict
	}

	// Роль могла измениться после подключения. Проверяем её по тому же
	// снимку состава, из которого выбираем участников для модерации.
	var actor conferences.Participant
	for _, p := range roster {
		if p.ID == session.ParticipantID && p.ConferenceID == session.ConferenceID && p.UserID != nil && *p.UserID == session.UserID {
			actor = p
			break
		}
	}
	if !actor.CanParticipate() || actor.ChatLeft {
		return apperrors.ErrForbidden
	}
	if !change.All && (change.ParticipantID == "" || change.ParticipantID == actor.ID) {
		return store.SetHand(ctx, session, []string{actor.ID}, change.Raised)
	}
	if change.Raised || (actor.Role != conferences.Owner && actor.Role != conferences.CoHost) {
		return apperrors.ErrForbidden
	}

	var targets []string
	for _, p := range roster {
		if !change.All && p.ID != change.ParticipantID {
			continue
		}
		if p.ConferenceID != actor.ConferenceID || !p.CanParticipate() || p.ChatLeft {
			continue
		}
		if actor.ID == p.ID || actor.Role == conferences.Owner || p.Role == conferences.ParticipantRole {
			targets = append(targets, p.ID)
		}
	}
	if len(targets) == 0 {
		return apperrors.ErrForbidden
	}
	return store.SetHand(ctx, session, targets, false)
}
