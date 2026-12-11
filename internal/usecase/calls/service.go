// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package calls

import (
	"context"
	"log/slog"
	"time"

	domain "github.com/janickiy/meet-space/internal/domain/calls"
	"github.com/janickiy/meet-space/internal/domain/realtime"
)

type Repository interface {
	// Create создает и сохраняет новый прямой вызов для действующей учетной записи.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификатор учетной записи, выполняющей операцию.
	//   - arg3: Целевое состояние, учетная запись или декодированное значение в
	//   соответствии с типом.
	//   - arg4: Валидированный запрос приложения или входящие параметры операции.
	//   - arg5: Идентификация медиа-клиента браузера или зависимость от транспорта,
	//   определяемая его типом.
	//
	// @returns:
	//   - result1: Результирующий вызов.
	//   - result2: Указывает, создал ли этот запрос новое состояние или повторно
	//   использовал идемпотентный результат.
	//   - result3: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Create(context.Context, string, string, string, string) (domain.Call, bool, error)
	// Get загружает запрошенный прямой вызов в рамках авторизованной области действия
	// вызывающей стороны.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификатор учетной записи, выполняющей операцию.
	//   - arg3: Идентификатор ресурса, к которому обращается данная операция.
	//
	// @returns:
	//   - result1: Результирующий вызов.
	//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Get(context.Context, string, string) (domain.Call, error)
	// Active возвращает текущий неконечный прямой вызов аккаунта, если таковой имеется.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификатор учетной записи, выполняющей операцию.
	//
	// @returns:
	//   - result1: Сформированный или загруженный вызов.
	//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Active(context.Context, string) (*domain.Call, error)
	// Change применяет запрошенное действие жизненного цикла прямого вызова и возвращает его
	// обновленное состояние.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификатор учетной записи, выполняющей операцию.
	//   - arg3: Идентификатор ресурса, к которому обращается данная операция.
	//   - arg4: Запрошенное действие по управлению жизненным циклом или модерации.
	//   - arg5: Идентификация медиа-клиента браузера или зависимость от транспорта,
	//   определяемая его типом.
	//
	// @returns:
	//   - result1: Результирующий вызов.
	//   - result2: Указывает, выполняется ли задокументированное условие операции и
	//   произошло ли успешное изменение ее условного состояния.
	//   - result3: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Change(context.Context, string, string, string, string) (domain.Call, bool, error)
	// Expiring возвращает прямые вызовы, которые могут быть обработаны по истечении времени
	// ожидания.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//
	// @returns:
	//   - result1: Собранные строковые значения.
	//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Expiring(context.Context) ([]string, error)
}
type Bus interface {
	// Publish — при публикации сохраненное изменение прямого вызова публикуется через настроенный
	// транспорт событий или команд.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификатор действующего аккаунта, используемый для ограничения
	//   доступа.
	//   - arg3: Доверенное событие для публикации или обработки.
	//
	// @returns:
	//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
	//   передачи данных или сохранения.
	Publish(context.Context, string, realtime.Envelope) error
}
type Observer interface {
	// ConferenceChanged уведомляет подключенные сеансы или наблюдателей об изменении состояния
	// конференции.
	//
	// @Parameters:
	//   - arg1: Контекст, контролирующий отмену, сроки и продолжительность выполнения
	//   операции.
	//   - arg2: Идентификатор конференции, ограничивающий область действия операции.
	ConferenceChanged(context.Context, string)
}
type Service struct {
	Repo     Repository
	Bus      Bus
	Observer Observer
}

// notify публикует зафиксированные изменения в прямом вызове для авторизованных участников.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - c: Значение вызова, обработанное в ходе этой операции.
func (s *Service) notify(ctx context.Context, c domain.Call) {
	event := realtime.Event("call.updated", "", map[string]any{"call": c})
	// Pubsub Это лишь ускорение процесса: каждый клиент также восстанавливает достоверное
	// состояние после повторного подключения и периодически во время отображения вызова.
	for _, user := range []string{c.CallerUserID, c.CalleeUserID} {
		if s.Bus != nil {
			if err := s.Bus.Publish(ctx, user, event); err != nil {
				slog.Warn("call delivery failed", "call_id", c.ID, "error", err)
			}
			_ = s.Bus.Publish(ctx, user, realtime.Event("conversation.updated", "", map[string]any{"conversationId": c.ConversationID, "type": "direct"}))
		}
	}
	if c.ConferenceID != nil && s.Observer != nil {
		s.Observer.ConferenceChanged(ctx, *c.ConferenceID)
	}
}

// Create создает и сохраняет новый прямой вызов для действующей учетной записи.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - actor: Идентификатор учетной записи, выполняющей операцию.
//   - target: Целевое состояние, учетная запись или декодированное значение в соответствии с
//     типом.
//   - request: Сгенерированный клиентом ключ идемпотентности, идентифицирующий этот запрос на
//     прямой вызов.
//   - client: Идентификация медиа-клиента браузера или зависимость от транспорта, определяемая
//     его типом.
//
// @returns:
//   - result1: Результирующий вызов.
//   - result2: Указывает, создал ли этот запрос новое состояние или повторно использовал
//     идемпотентный результат.
//   - result3: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (s *Service) Create(ctx context.Context, actor, target, request, client string) (domain.Call, bool, error) {
	c, created, err := s.Repo.Create(ctx, actor, target, request, client)
	if err == nil && created {
		s.notify(ctx, c)
	}
	return c, created, err
}

// Get загружает запрошенный прямой вызов в рамках авторизованной области действия вызывающей
// стороны.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - actor: Идентификатор учетной записи, выполняющей операцию.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//
// @returns:
//   - result1: Результирующий вызов.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (s *Service) Get(ctx context.Context, actor, id string) (domain.Call, error) {
	c, err := s.Repo.Get(ctx, actor, id)
	if err != nil || !c.Expired(time.Now().UTC()) {
		return c, err
	}
	return s.Change(ctx, actor, id, "expire", "")
}

// Active возвращает текущий неконечный прямой вызов аккаунта, если таковой имеется.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - actor: Идентификатор учетной записи, выполняющей операцию.
//
// @returns:
//   - result1: Сформированный или загруженный вызов.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (s *Service) Active(ctx context.Context, actor string) (*domain.Call, error) {
	c, err := s.Repo.Active(ctx, actor)
	if err != nil || c == nil || !c.Expired(time.Now().UTC()) {
		return c, err
	}
	// После первого чтения другой клиент мог принять вызов или продлить аренду.
	current, err := s.Change(ctx, actor, c.ID, "expire", "")
	if err != nil || !current.Active() {
		return nil, err
	}
	return &current, nil
}

// Change применяет запрошенное действие жизненного цикла прямого вызова и возвращает его
// обновленное состояние.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - actor: Идентификатор учетной записи, выполняющей операцию.
//   - id: Идентификатор ресурса, к которому обращается данная операция.
//   - action: Запрошенное действие по управлению жизненным циклом или модерации.
//   - client: Идентификация медиа-клиента браузера или зависимость от транспорта, определяемая
//     его типом.
//
// @returns:
//   - result1: Результирующий вызов.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (s *Service) Change(ctx context.Context, actor, id, action, client string) (domain.Call, error) {
	c, changed, err := s.Repo.Change(ctx, actor, id, action, client)
	if err == nil && changed {
		s.notify(ctx, c)
	}
	return c, err
}

// Run управляет жизненным циклом прямого вызова до тех пор, пока контекст не будет отменён или
// пока не произойдёт сбой при обработке.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		op, cancel := context.WithTimeout(ctx, 10*time.Second)
		ids, err := s.Repo.Expiring(op)
		if err != nil && ctx.Err() == nil {
			slog.Warn("call expiry failed", "error", err)
		}
		for _, id := range ids {
			if _, err := s.Change(op, "", id, "expire", ""); err != nil && ctx.Err() == nil {
				slog.Warn("call expiry failed", "call_id", id, "error", err)
			}
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
