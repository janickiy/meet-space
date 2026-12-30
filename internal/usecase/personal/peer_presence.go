// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package personal

import (
	"context"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	domain "github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/realtime"
)

// TypingAccess returns the only eligible direct peer or an empty ID. Both
// publication and delivery check current account, membership and block state.
type TypingAccess interface {
	// TypingPeer определяет получателя события набора текста без чтения истории, смены отметок или
	// восстановления скрытого чата.
	//
	// @Parameters:
	//   - ctx: контекст отмены и предельного времени операции.
	//   - actor: идентификатор отправителя события набора текста.
	//   - conversationID: идентификатор переписки.
	TypingPeer(ctx context.Context, actor, conversationID string) (string, error)
}

// PublishTyping передаёт собеседнику состояние набора текста после проверки доступа.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - access: служба проверки доступа к личной переписке.
//   - actor: идентификатор отправителя события набора текста.
//   - id: идентификатор переписки.
//   - typing: true при вводе текста, false при его завершении.
func (e *Events) PublishTyping(ctx context.Context, access TypingAccess, actor, id string, typing bool) error {
	if e == nil || e.Bus == nil {
		return apperrors.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	peer, err := access.TypingPeer(ctx, actor, id)
	if err != nil {
		return apperrors.ErrUnavailable
	}
	// Never disclose another user's block/hidden state through the response.
	if peer == "" || peer == actor {
		return nil
	}
	event := realtime.Event(realtime.ConversationTyping, "", realtime.TypingUpdate{
		ConversationID: id, Type: "direct", UserID: actor, Typing: typing,
	})
	if err := e.Bus.Publish(ctx, peer, event); err != nil {
		return apperrors.ErrUnavailable
	}
	return nil
}

// ConversationReader возвращает проекцию диалога, авторизованную для субъекта.
type ConversationReader interface {
	// Get загружает запрошенный диалог в пределах авторизованной области действия вызывающего
	// абонента.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификатор действующего аккаунта, используемый для ограничения
	//   доступа.
	//   - arg3: Идентификатор ресурса, к которому обращается данная операция.
	//
	// @returns:
	//   - result1: Полученная беседа.
	//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Get(context.Context, string, string) (domain.Conversation, error)
}

// PresenceReader считывает интерактивное состояние без создания или продления сеанса.
type PresenceReader interface {
	// Online возвращает текущее состояние присутствия для запрошенных идентификаторов учетных
	// записей.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификаторы учетных записей или репозиторий учетных записей в
	//   соответствии с их типом.
	//
	// @returns:
	//   - result1: Результирующая карта [строка]bool.
	//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Online(context.Context, []string) (map[string]bool, error)
}

// ReadPeerPresence авторизует прямой диалог перед поиском своего однорангового узла, выбранного
// сервером. Вызывающий абонент предоставляет нормализованные данные участника и диалога UUIDs.
// Неизвестное присутствие недоступно, никогда не отключается от сети; отмена проверяется до и
// после каждого чтения.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - conversations: Авторизованный считыватель сообщений.
//   - presence: Распределенный модуль чтения или записи данных о присутствии учетной записи.
//   - actor: Идентификатор учетной записи, выполняющей операцию.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//
// @returns:
//   - result1: Результирующее присутствие пользователя.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func ReadPeerPresence(ctx context.Context, conversations ConversationReader, presence PresenceReader, actor, id string) (domain.PeerPresence, error) {
	if ctx.Err() != nil {
		return domain.PeerPresence{}, apperrors.ErrUnavailable
	}
	item, err := conversations.Get(ctx, actor, id)
	if err != nil {
		return domain.PeerPresence{}, err
	}
	if item.ID != id || item.Type != "direct" || item.Peer == nil {
		return domain.PeerPresence{}, apperrors.ErrForbidden
	}
	peer, err := chat.UUID(item.Peer.ID)
	if err != nil || peer == actor {
		return domain.PeerPresence{}, apperrors.ErrForbidden
	}
	if ctx.Err() != nil || presence == nil {
		return domain.PeerPresence{}, apperrors.ErrUnavailable
	}
	lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	statuses, err := presence.Online(lookup, []string{peer})
	if err != nil || lookup.Err() != nil || ctx.Err() != nil {
		return domain.PeerPresence{}, apperrors.ErrUnavailable
	}
	online, known := statuses[peer]
	if !known {
		return domain.PeerPresence{}, apperrors.ErrUnavailable
	}
	return domain.PeerPresence{ConversationID: id, PeerID: peer, Online: online}, nil
}
