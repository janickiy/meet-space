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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/buildinfo"
	"github.com/janickiy/meet-space/internal/domain/errorlogs"
)

type ErrorRecorder interface {
	// Record ставит очищенное событие ошибки в очередь без ожидания свободного места и сообщает об
	// успехе.
	//
	// @Parameters:
	//   - arg1: событие для записи в журнал ошибок.
	Record(errorlogs.Event) bool
}
type errorRecorderHolder struct{ recorder ErrorRecorder }

var errorRecorder atomic.Pointer[errorRecorderHolder]

// SetErrorRecorder устанавливает приёмник ошибок процесса. Сброс старого приёмника не отключает его
// замену.
//
// @Parameters:
//   - recorder: приёмник событий журнала текущего процесса.
func SetErrorRecorder(recorder ErrorRecorder) func() {
	var next *errorRecorderHolder
	if recorder != nil {
		next = &errorRecorderHolder{recorder: recorder}
	}
	previous := errorRecorder.Swap(next)
	return func() { errorRecorder.CompareAndSwap(next, previous) }
}

type ErrorBatchWriter interface {
	// WriteBatch сохраняет пакет событий с защитой от повторного учёта.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: пакет событий с идентификатором для защиты от повторов.
	WriteBatch(context.Context, errorlogs.Batch) error
}
type ErrorRecorderStats struct {
	Accepted, Written, Dropped uint64
	Queued                     int
}
type ErrorLogRecorder struct {
	gate                       sync.RWMutex
	context                    context.Context
	cancel                     context.CancelFunc
	writer                     ErrorBatchWriter
	queue                      chan errorlogs.Event
	stop                       chan struct{}
	done                       chan struct{}
	once                       sync.Once
	closed                     atomic.Bool
	accepted, written, dropped atomic.Uint64
}

// NewErrorRecorder запускает фоновую запись ошибок отдельно от обработчиков запросов и slog.
// Очередь и пакет повтора вмещают до 256 событий каждый.
//
// @Parameters:
//   - writer: хранилище для пакетной записи ошибок.
func NewErrorRecorder(writer ErrorBatchWriter) *ErrorLogRecorder {
	ctx, cancel := context.WithCancel(context.Background())
	r := &ErrorLogRecorder{context: ctx, cancel: cancel, writer: writer, queue: make(chan errorlogs.Event, errorlogs.MaxBatchSize), stop: make(chan struct{}), done: make(chan struct{})}
	go r.run()
	return r
}

// Record ставит очищенное событие ошибки в очередь без ожидания свободного места и сообщает об
// успехе.
//
// @Parameters:
//   - e: событие для записи в журнал ошибок.
func (r *ErrorLogRecorder) Record(e errorlogs.Event) bool {
	r.gate.RLock()
	defer r.gate.RUnlock()
	if r.closed.Load() {
		r.dropped.Add(1)
		return false
	}
	e = errorlogs.Sanitize(e)
	select {
	case r.queue <- e:
		r.accepted.Add(1)
		return true
	default:
		r.dropped.Add(1)
		return false
	}
}

// Stats возвращает счётчики принятых, записанных, потерянных и ожидающих событий.
func (r *ErrorLogRecorder) Stats() ErrorRecorderStats {
	return ErrorRecorderStats{Accepted: r.accepted.Load(), Written: r.written.Load(), Dropped: r.dropped.Load(), Queued: len(r.queue)}
}

// Close завершает приём событий и дожидается остановки обработчика журнала.
func (r *ErrorLogRecorder) Close() {
	r.once.Do(func() { r.gate.Lock(); r.closed.Store(true); r.cancel(); close(r.stop); r.gate.Unlock() })
	<-r.done
}

// take собирает из очереди ограниченный пакет событий с собственным идентификатором.
func (r *ErrorLogRecorder) take() errorlogs.Batch {
	b := errorlogs.Batch{ID: uuid.NewString(), Events: make([]errorlogs.Event, 0, errorlogs.MaxBatchSize)}
	for len(b.Events) < errorlogs.MaxBatchSize {
		select {
		case e := <-r.queue:
			b.Events = append(b.Events, e)
		default:
			return b
		}
	}
	return b
}

// run отправляет пакеты ошибок в хранилище и повторяет неудачные попытки записи.
func (r *ErrorLogRecorder) run() {
	defer close(r.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var pending errorlogs.Batch
	attempts := 0
	lastPrune := time.Time{}
	for {
		select {
		case <-r.stop:
			// One shared deadline also bounds flushing two full batches on shutdown.
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			for {
				if len(pending.Events) == 0 {
					pending = r.take()
				}
				if len(pending.Events) == 0 {
					break
				}
				if ctx.Err() != nil || r.writer.WriteBatch(ctx, pending) != nil {
					r.dropped.Add(uint64(len(pending.Events)))
					break
				}
				r.written.Add(uint64(len(pending.Events)))
				pending = errorlogs.Batch{}
			}
			cancel()
			for {
				select {
				case <-r.queue:
					r.dropped.Add(1)
				default:
					return
				}
			}
		case <-tick.C:
			if len(pending.Events) == 0 {
				pending = r.take()
				attempts = 0
			}
			if len(pending.Events) == 0 && time.Since(lastPrune) < time.Minute {
				continue
			}
			ctx, cancel := context.WithTimeout(r.context, 3*time.Second)
			err := r.writer.WriteBatch(ctx, pending)
			cancel()
			if err != nil {
				attempts++
				if attempts >= 5 {
					r.dropped.Add(uint64(len(pending.Events)))
					pending = errorlogs.Batch{}
					attempts = 0
				}
				continue
			}
			lastPrune = time.Now()
			r.written.Add(uint64(len(pending.Events)))
			pending = errorlogs.Batch{}
			attempts = 0
		}
	}
}

type errorHandler struct {
	base   slog.Handler
	attrs  []slog.Attr
	groups []string
}

// NewErrorHandler подключает сохранение ошибок к основному обработчику slog.
//
// @Parameters:
//   - base: основной обработчик журнала slog.
func NewErrorHandler(base slog.Handler) slog.Handler { return &errorHandler{base: base} }

// Enabled проверяет, включён ли указанный уровень у основного обработчика журнала.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - level: проверяемый уровень журналирования.
func (h *errorHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

// WithAttrs возвращает обработчик с дополнительными атрибутами событий slog.
//
// @Parameters:
//   - attrs: добавляемые к журналу атрибуты slog.
func (h *errorHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	all := append([]slog.Attr(nil), h.attrs...)
	if len(h.groups) == 0 {
		all = append(all, attrs...)
	}
	return &errorHandler{base: h.base.WithAttrs(attrs), attrs: all, groups: append([]string(nil), h.groups...)}
}

// WithGroup возвращает обработчик с новой группой атрибутов slog.
//
// @Parameters:
//   - name: имя группы атрибутов журнала.
func (h *errorHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &errorHandler{base: h.base.WithGroup(name), attrs: append([]slog.Attr(nil), h.attrs...), groups: append(append([]string(nil), h.groups...), name)}
}

// Handle передаёт запись основному обработчику и независимо отправляет ошибки в журнал.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - record: событие журнала slog.
func (h *errorHandler) Handle(ctx context.Context, record slog.Record) error {
	// Keep the original stdout behavior independent of the persistent store.
	err := h.base.Handle(ctx, record)
	sink := errorRecorder.Load()
	if sink == nil {
		return err
	}
	attrs := map[string]slog.Value{}
	for _, a := range h.attrs {
		attrs[a.Key] = a.Value.Resolve()
	}
	if len(h.groups) == 0 {
		record.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.Resolve(); return true })
	}
	// str возвращает строковый атрибут журнала или пустую строку при его отсутствии или другом
	// типе.
	//
	// @Parameters:
	//   - key: имя атрибута записи slog.
	str := func(key string) string {
		v := attrs[key]
		if v.Kind() == slog.KindString {
			return v.String()
		}
		return ""
	}
	code := str("code")
	eventType := str("event_type")
	client := record.Message == "client error" || eventType == "client.error"
	if record.Level < slog.LevelError && !(record.Level >= slog.LevelWarn && client) {
		return err
	}
	event := errorlogs.Event{ID: uuid.NewString(), Service: str("service"), Instance: str("instance_id"), Level: "ERROR", Code: code, Route: str("route"), RequestID: str("request_id"), Release: buildinfo.Current().Version, FirstSeen: record.Time, LastSeen: record.Time}
	if str("release") != "" {
		event.Release = str("release")
	}
	if event.Service == "" {
		event.Service = "api"
	}
	if client {
		event.Level = "WARN"
		if event.Service != "admin-frontend" {
			event.Service = "frontend"
		}
		if !strings.HasPrefix(code, "client.") {
			event.Code = "client." + code
		}
		if str("version") != "" {
			event.Release = str("version")
		}
		event.Browser = str("browser")
		// Type-erased input is decoded only into a fixed, validated asset-position
		// schema; arbitrary stack strings and function names are never retained.
		if v := attrs["stack"]; v.Kind() == slog.KindAny {
			raw, e := json.Marshal(v.Any())
			if e == nil && len(raw) <= 4096 {
				_ = json.Unmarshal(raw, &event.Stack)
			}
		}
	} else if event.Code == "" {
		switch eventType {
		case "server.panic", "http.5xx", "component.error", "dependency.failed", "worker.failed", "recording.failed", "storage.failed", "media.failed", "smtp.failed":
			event.Code = eventType
		default:
			switch record.Message {
			case "panic recovered", "request panic":
				event.Code = "server.panic"
			case "request failed", "administrative request failed":
				event.Code = "http.5xx"
			default:
				location := "unknown"
				if record.PC != 0 {
					frames := runtime.CallersFrames([]uintptr{record.PC})
					frame, _ := frames.Next()
					location = frame.Function + ":" + strconv.Itoa(frame.Line)
				}
				digest := sha256.Sum256([]byte(location))
				event.Code = "go.error." + hex.EncodeToString(digest[:6])
			}
		}
	}
	sink.recorder.Record(errorlogs.Sanitize(event))
	return err
}
