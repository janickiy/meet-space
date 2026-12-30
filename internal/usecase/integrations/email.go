// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package integrations

import (
	"bytes"
	"context"

	d "github.com/janickiy/meet-space/internal/domain/integrations"
)

type emailMode interface {
	// Mode определяет текущий режим отправки электронной почты.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	Mode(context.Context) (string, error)
}

// emailEnabled проверяет доступность отправки писем при текущем режиме работы.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (s *Service) emailEnabled(ctx context.Context) (bool, error) {
	if dynamic, ok := s.adapters.Email.(emailMode); ok {
		mode, err := dynamic.Mode(ctx)
		return mode != "noop" && mode != "", err
	}
	return s.adapters.Email != nil && s.adapters.Capabilities.Email != "noop", nil
}

// templateData содержит только минимальное безопасное представление событий.
type templateData struct{ Subject, Title, Body, URL string }

// RenderEmail создает экранированный HTML и текстовое уведомление по электронной почте на
// основе версионного шаблона и доверенной ссылки UI.
//
// @Parameters:
//   - key: Хранилище, кэш или криптографический ключ, используемый в ходе операции.
//   - to: Конечное состояние или получатель операции.
//   - kind: Подтвержденное событие, задание, категория медиаданных или ресурсов.
//   - title: Подтвержденное название конференции или уведомления.
//   - link: Доверенная ссылка на внешний интерфейс, созданная приложением.
//
// @returns:
//   - result1: Результирующее электронное письмо.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (s *Service) RenderEmail(key, to, kind, title, link string) (d.EmailMessage, error) {
	body := eventText(kind)
	data := templateData{Subject: body, Title: title, Body: body, URL: link}
	var h, t bytes.Buffer
	if err := s.html.Execute(&h, data); err != nil {
		return d.EmailMessage{}, err
	}
	if err := s.text.Execute(&t, data); err != nil {
		return d.EmailMessage{}, err
	}
	return d.EmailMessage{IdempotencyKey: key, To: to, Subject: body, HTML: h.String(), Text: t.String()}, nil
}

// eventText создает текст события с привязкой к календарю на основе сохраненных данных о
// конференции.
//
// @Parameters:
//   - kind: Подтвержденное событие, задание, категория медиаданных или ресурсов.
//
// @returns:
//   - result1: Текст события с привязкой к внешнему календарю.
func eventText(kind string) string {
	switch kind {
	case "conference.invited":
		return "Приглашение на встречу"
	case "conference.rescheduled":
		return "Время встречи изменилось"
	case "conference.cancelled":
		return "Встреча отменена"
	case "conference.soon":
		return "Встреча скоро начнётся"
	case "recording.ready":
		return "Запись встречи готова"
	default:
		return "Обновление встречи"
	}
}
