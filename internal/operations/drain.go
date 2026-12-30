// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package operations

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
)

// ConfigureDrain регистрирует принадлежащие процессу хуки graceful-drain, используемые при
// развертывании.
//
// @Parameters:
//   - begin: Функция обратного вызова, которая останавливает прием новых задач от компонентов.
//   - active: Функция обратного вызова, возвращающая количество активных операций, которые все
//     еще выполняются во время процесса graceful-drain.
func (r *Runtime) ConfigureDrain(begin func(), active func() int) {
	r.beginDrain, r.activeWork = begin, active
}

// StartMaintenance запускает периодические задачи до Run и открытия HTTP. Отдельный контекст
// позволяет остановить планировщики, пока завершаются ранее принятые задания и пользовательские
// запросы.
//
// @Parameters:
//   - parent: родительский контекст фоновых задач процесса.
//   - loops: фоновые циклы, останавливаемые по отмене контекста.
func (r *Runtime) StartMaintenance(parent context.Context, loops ...func(context.Context)) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	r.stopMaintenance, r.maintenanceDone = cancel, done
	var wg sync.WaitGroup
	for _, loop := range loops {
		wg.Go(func() { loop(ctx) })
	}
	go func() {
		wg.Wait()
		close(done)
	}()
}

// WaitMaintenance ожидает остановки задач перед закрытием их зависимостей.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (r *Runtime) WaitMaintenance(ctx context.Context) error {
	if r.maintenanceDone == nil {
		return nil
	}
	select {
	case <-r.maintenanceDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// AdminHandler учитывает второй HTTP-сервер в общем счётчике API. Проверка доступности процесса
// остаётся доступной при остановке.
//
// @Parameters:
//   - next: обработчик запросов административного сервера.
func (r *Runtime) AdminHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/health" {
			r.inflight.Add(1)
			defer r.inflight.Add(-1)
			if r.draining.Load() {
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

// DrainStatus возвращает текущее состояние процесса graceful-drain и количество активных задач.
//
// @Parameters:
//   - w: Ответ HTTP для назначения.
//   - req: Входящий запрос HTTP.
func (r *Runtime) DrainStatus(w http.ResponseWriter, req *http.Request) {
	if !Authorized(req, r.Config.MetricsSecret) {
		http.NotFound(w, req)
		return
	}
	if req.Method == http.MethodPost {
		// Параллельный GET не должен увидеть ноль до остановки приёма задач.
		r.inflight.Add(1)
		r.Drain()
		if r.beginDrain != nil {
			r.beginDrain()
		}
		r.inflight.Add(-1)
	}
	draining := r.draining.Load()
	active := int(r.inflight.Load())
	if draining && r.maintenanceDone != nil {
		select {
		case <-r.maintenanceDone:
		default:
			active++
		}
	}
	if r.activeWork != nil {
		active += r.activeWork()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Draining bool `json:"draining"`
		Active   int  `json:"active"`
		Ready    bool `json:"ready"`
	}{draining, active, r.Ready()})
}
