// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/janickiy/meet-space/internal/buildinfo"
	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/admin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/realtime"
	"github.com/janickiy/meet-space/internal/domain/records"
	healthinfra "github.com/janickiy/meet-space/internal/infrastructure/health"
	postgresinfra "github.com/janickiy/meet-space/internal/infrastructure/postgres"
	"github.com/janickiy/meet-space/internal/operations"
	directoryusecase "github.com/janickiy/meet-space/internal/usecase/directory"
	settingsusecase "github.com/janickiy/meet-space/internal/usecase/settings"
	"gorm.io/gorm"
)

type adminStorage interface {
	// RemoveRecording удаляет из хранилища файлы записи.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: сведения о записи конференции.
	RemoveRecording(context.Context, records.Record) error
}
type adminEvents interface {
	// Broadcast рассылает событие подключённым получателям.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: событие для рассылки участникам.
	Broadcast(context.Context, realtime.Envelope) error
}
type adminCached struct {
	value   any
	expires time.Time
}
type adminResources struct {
	repository     *postgresinfra.AdminRepository
	errorLogs      adminErrorLogRepository
	storage        adminStorage
	events         adminEvents
	settings       *settingsusecase.Service
	directory      *directoryusecase.Service
	settingsErr    error
	staticSettings []admin.Setting
	checks         map[string]operations.Check
	clients        []*healthinfra.HTTPReady
	mu             sync.Mutex
	cache          map[string]adminCached
	cacheGates     map[string]chan struct{}
	cacheEpoch     uint64
}

// newAdminResources связывает панель администратора с БД, службами приложения и хранилищем записей.
//
// @Parameters:
//   - db: подключение к PostgreSQL через GORM.
//   - cfg: исходные настройки приложения.
//   - rtc: параметры соединений в реальном времени.
//   - media: конфигурация медиасервера.
//   - ops: служебные обработчики и метрики процесса.
//   - storage: хранилище файлов записей для удаления из панели.
//   - events: канал публикации изменений для подключённых клиентов.
//   - settings: необязательная служба изменения настроек в панели.
func newAdminResources(db *gorm.DB, cfg config.Config, rtc config.RealtimeConfig, media config.MediaConfig, ops *operations.Runtime, storage adminStorage, events adminEvents, settings ...*settingsusecase.Service) *adminResources {
	r := &adminResources{repository: postgresinfra.NewAdminRepository(db), errorLogs: postgresinfra.NewErrorLogsRepository(db), storage: storage, events: events, cache: map[string]adminCached{}, checks: map[string]operations.Check{}}
	r.checks["API"] = func(context.Context) error {
		if ops.Ready() {
			return nil
		}
		return errors.New("not ready")
	}
	for name, key := range map[string]string{"PostgreSQL": "postgres", "Redis": "redis"} {
		if check := ops.Checks[key]; check != nil {
			r.checks[name] = check
		}
	}
	for name, base := range map[string]string{"Media Worker": media.WorkerInternalURL, "Record Worker": fmt.Sprintf("http://record-worker:%d", cfg.WorkerPort), "Product Worker": fmt.Sprintf("http://product-worker:%d", cfg.StageSeven.Port)} {
		client := healthinfra.NewHTTPReady(base)
		r.clients = append(r.clients, client)
		r.checks[name] = func(ctx context.Context) error {
			if client.Ready(ctx) {
				return nil
			}
			return errors.New("not ready")
		}
	}
	r.staticSettings = adminEffectiveSettings(cfg, rtc).Items
	if len(settings) > 0 && settings[0] != nil {
		r.settings = settings[0]
	} else {
		r.settings, r.settingsErr = runtimeSettingsWithMedia(cfg, media, db)
	}
	if r.settingsErr == nil && r.settings != nil {
		r.directory = newDirectoryService(db, r.settings)
	}
	return r
}

// Close закрывает клиентские подключения панели администратора.
func (r *adminResources) Close() {
	for _, c := range r.clients {
		c.Close()
	}
}

// Query выбирает источник данных для запрошенного раздела панели администратора.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - resource: имя раздела или сводки панели администратора.
//   - q: параметры отбора, сортировки и пагинации.
func (r *adminResources) Query(ctx context.Context, resource string, q admin.Query) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	switch resource {
	case "safety-reports":
		return r.repository.SafetyReports(ctx, q)
	case "conferences":
		return r.repository.Conferences(ctx, q)
	case "recordings":
		return r.repository.Recordings(ctx, q)
	case "settings":
		if r.settingsErr != nil {
			return nil, r.settingsErr
		}
		if r.settings == nil {
			return nil, apperrors.ErrUnavailable
		}
		view, err := r.settings.Admin(ctx)
		if err != nil {
			return nil, err
		}
		view.Items = append(view.Items, r.staticSettings...)
		return view, nil
	case "dashboard", "chats", "files", "system":
		return r.cachedQuery(ctx, resource, func() (any, error) {
			switch resource {
			case "dashboard":
				v, err := r.repository.Dashboard(ctx)
				if err != nil {
					return nil, err
				}
				// Reuse the same bounded probe cache as the System page.
				state, err := r.Query(ctx, "system", admin.Query{})
				if err != nil {
					return nil, err
				}
				v.Services = state.(admin.System).Services
				return v, nil
			case "chats":
				return r.repository.ChatSummary(ctx)
			case "files":
				return r.repository.FileSummary(ctx)
			default:
				return r.system(ctx), nil
			}
		})
	default:
		return nil, apperrors.ErrNotFound
	}
}

// cachedQuery кэширует четыре фиксированные сводки. Ожидание обновления можно отменить отдельно для
// каждого ключа. Общая блокировка не удерживается при вводе-выводе.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - key: ключ кэшируемой сводки.
//   - fetch: функция загрузки свежих данных при промахе кэша.
func (r *adminResources) cachedQuery(ctx context.Context, key string, fetch func() (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if cached, ok := r.cache[key]; ok && time.Now().Before(cached.expires) {
		r.mu.Unlock()
		return cached.value, nil
	}
	if r.cacheGates == nil {
		r.cacheGates = make(map[string]chan struct{}, 4)
	}
	gate := r.cacheGates[key]
	if gate == nil {
		gate = make(chan struct{}, 1)
		r.cacheGates[key] = gate
	}
	r.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case gate <- struct{}{}:
	}
	defer func() { <-gate }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if cached, ok := r.cache[key]; ok && time.Now().Before(cached.expires) {
		r.mu.Unlock()
		return cached.value, nil
	}
	epoch := r.cacheEpoch
	r.mu.Unlock()
	value, err := fetch()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		r.mu.Lock()
		if r.cacheEpoch == epoch {
			if r.cache == nil {
				r.cache = make(map[string]adminCached, 4)
			}
			r.cache[key] = adminCached{value: value, expires: time.Now().Add(10 * time.Second)}
		}
		r.mu.Unlock()
	}
	return value, err
}

// invalidateCache очищает сводки и не даёт старым запросам заполнить новый кэш.
func (r *adminResources) invalidateCache() {
	r.mu.Lock()
	r.cacheEpoch++
	r.cache = map[string]adminCached{}
	r.mu.Unlock()
}

// system собирает сведения о доступности сервисов и хранилищ.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (r *adminResources) system(ctx context.Context) admin.System {
	names := []string{"API", "Media Worker", "Record Worker", "Product Worker", "PostgreSQL", "Redis"}
	out := admin.System{Services: make([]admin.ServiceHealth, len(names))}
	var wg sync.WaitGroup
	for i, name := range names {
		out.Services[i] = admin.ServiceHealth{Name: name, Status: "unknown"}
		check := r.checks[name]
		if check == nil {
			continue
		}
		wg.Add(1)
		go func(i int, check operations.Check) {
			defer wg.Done()
			op, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			start := time.Now()
			err := check(op)
			elapsed := time.Since(start).Milliseconds()
			now := time.Now().UTC()
			status := "healthy"
			if err != nil {
				status = "unavailable"
			}
			out.Services[i].Status = status
			out.Services[i].LatencyMS = &elapsed
			out.Services[i].CheckedAt = &now
		}(i, check)
	}
	wg.Wait()
	if version := buildinfo.Current().Version; version != "" {
		out.Services[0].Version = &version
	}
	// Host/container CPU, RAM and remote object-store capacity are not measured by
	// this API. A process heap or local API filesystem would be misleading here.
	return out
}

// DeleteRecording удаляет запись от имени администратора и уведомляет о результате.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - id: идентификатор записи конференции.
//   - audit: сведения об инициаторе и запросе для журнала аудита.
func (r *adminResources) DeleteRecording(ctx context.Context, id string, audit admin.AuditInput) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	record, err := r.repository.DeleteAdminRecording(ctx, id, audit, r.storage.RemoveRecording)
	if err != nil {
		return err
	}
	if record.UUID == "" {
		return nil // An idempotent retry must not publish a second deletion event.
	}
	r.invalidateCache()
	if r.events != nil && record.PlatformConferenceID != nil {
		_ = r.events.Broadcast(ctx, realtime.Event("recording.deleted", *record.PlatformConferenceID, map[string]any{"recordingId": record.UUID, "conferenceId": *record.PlatformConferenceID, "status": records.PublicStatus(record.Status), "mode": record.Mode, "requestedBy": record.RequestedBy}))
	}
	return nil
}

// UpdateSettings применяет изменения настроек через панель администратора.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - data: JSON с ожидаемой ревизией и изменениями настроек.
//   - audit: сведения об инициаторе и запросе для журнала аудита.
func (r *adminResources) UpdateSettings(ctx context.Context, data json.RawMessage, audit admin.AuditInput) (any, error) {
	if r.settingsErr != nil {
		return nil, r.settingsErr
	}
	if r.settings == nil {
		return nil, apperrors.ErrUnavailable
	}
	input, err := settingsusecase.DecodePatch(data)
	if err != nil {
		return nil, err
	}
	view, err := r.settings.Update(ctx, input, audit)
	if err != nil {
		return nil, err
	}
	view.Items = append(view.Items, r.staticSettings...)
	return view, nil
}

// adminEffectiveSettings готовит для панели значения настроек, заданных при запуске сервера.
//
// @Parameters:
//   - cfg: исходные настройки приложения.
//   - rtc: параметры соединений в реальном времени.
func adminEffectiveSettings(cfg config.Config, rtc config.RealtimeConfig) admin.Settings {
	server := "Задаётся на сервере; изменение требует перезапуска соответствующего сервиса."
	return admin.Settings{Items: []admin.Setting{
		{Key: "registration", Label: "Регистрация пользователей", Description: "Регистрация включена в текущей версии платформы.", Value: true, Type: "boolean", Group: "general", Configured: true},
		{Key: "publicUrl", Label: "Адрес платформы", Description: server, Value: cfg.StageSeven.PublicURL, Type: "string", Group: "general", Configured: true},
		{Key: "iceServerCount", Label: "Количество STUN/TURN серверов", Description: server, Value: len(rtc.ICE.ICEServers), Type: "number", Group: "network", Configured: true},
	}}
}

// ReviewSafetyReport отмечает жалобу рассмотренной и фиксирует действие в журнале аудита.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - id: идентификатор рассматриваемой жалобы.
//   - audit: сведения об инициаторе и запросе для журнала аудита.
func (r *adminResources) ReviewSafetyReport(ctx context.Context, id string, audit admin.AuditInput) error {
	return r.repository.ReviewSafetyReport(ctx, id, audit)
}
