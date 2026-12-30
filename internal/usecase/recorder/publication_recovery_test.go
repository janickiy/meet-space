// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package recorder

import (
	"context"
	"errors"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/records"
	s3storage "github.com/janickiy/meet-space/internal/infrastructure/storage/s3"
)

type artifactFixture struct {
	CompositeRepository
	stored                map[string]bool
	finalKey              string
	commit, lookupOffline bool
}

// UploadFile отмечает загрузку файла и возвращает сведения о тестовом объекте.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - key: Ключ объекта.
//   - arg3: Локальный путь к файлу.
//   - arg4: Тип содержимого.
func (f *artifactFixture) UploadFile(_ context.Context, key, _, _ string) (s3storage.UploadedObject, error) {
	f.stored[key] = true
	return s3storage.UploadedObject{Bucket: "fixture", ObjectKey: key}, nil
}

// RemovePrefix удаляет из тестового хранилища ключи с указанным префиксом.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - prefix: Начало ключа удаляемых объектов.
func (f *artifactFixture) RemovePrefix(_ context.Context, prefix string) error {
	for key := range f.stored {
		if strings.HasPrefix(key, prefix) {
			delete(f.stored, key)
		}
	}
	return nil
}

// SaveCompositeArtifacts имитирует потерю ответа при публикации с
// настраиваемой фиксацией результата.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор записи.
//   - arg3: Токен аренды.
//   - final: Итоговый файл.
//   - arg5: Необязательная обложка.
//   - arg6: Опубликованные сегменты.
func (f *artifactFixture) SaveCompositeArtifacts(_ context.Context, _, _ string, final records.RecordFile, _ *records.RecordFile, _ []records.RecordSegment) error {
	if f.commit {
		f.finalKey = final.ObjectKey
	}
	return io.ErrUnexpectedEOF
}

// CompositeArtifactsCommitted проверяет наличие ключа итогового файла с возможностью
// имитировать недоступность базы.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор записи.
//   - key: Ключ итогового объекта.
func (f *artifactFixture) CompositeArtifactsCommitted(_ context.Context, _, key string) (bool, error) {
	if f.lookupOffline {
		return false, io.ErrUnexpectedEOF
	}
	return key == f.finalKey, nil
}

// TestRecordingCommitResponseLoss проверяет сохранение или удаление загруженных файлов при потере
// ответа о фиксации публикации.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingCommitResponseLoss(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		committed, offline, success bool
		objects                     int
	}{
		{"committed", true, false, true, 2}, {"rolled-back", false, false, false, 0}, {"unknown", true, true, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &artifactFixture{stored: make(map[string]bool), commit: tc.committed, lookupOffline: tc.offline}
			pub := (compositeArtifactPublisher{repository: f, storage: f}).begin(compositeArtifactCommand{record: sfuTestRecord(records.ModeComposite), token: "attempt", dir: t.TempDir()})
			err := pub.Publish(t.Context())
			pub.Close()
			pub.Close()
			if (err == nil) != tc.success || len(f.stored) != tc.objects {
				t.Fatalf("publish success=%t, retained objects=%d, want %t/%d", err == nil, len(f.stored), tc.success, tc.objects)
			}
		})
	}
}

type recordingLifecycleFixture struct {
	CompositeRepository
	entered  chan struct{}
	status   string
	events   []string
	releases int
}

// FindByUUID сообщает о начале чтения записи и ожидает отмены контекста.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - arg2: Идентификатор записи.
func (f *recordingLifecycleFixture) FindByUUID(ctx context.Context, _ string) (records.Record, error) {
	close(f.entered)
	<-ctx.Done()
	return records.Record{}, ctx.Err()
}

// ClaimComposite имитирует получение аренды на обработку записи.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Исходная запись.
//   - arg3: Токен аренды.
//   - arg4: Идентификатор обработчика.
//   - arg5: Срок аренды.
func (f *recordingLifecycleFixture) ClaimComposite(context.Context, records.Record, string, string, time.Duration) (bool, error) {
	return true, nil
}

// ReleaseComposite подсчитывает освобождения аренды обработки записи.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор записи.
//   - arg3: Токен аренды.
func (f *recordingLifecycleFixture) ReleaseComposite(context.Context, string, string) error {
	f.releases++
	return nil
}

// TransitionComposite запоминает целевое состояние записи и возвращает тестовую
// ошибку для остановки обработки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор записи.
//   - arg3: Токен аренды.
//   - status: Новое состояние.
//   - arg5: Причина перехода при ошибке.
func (f *recordingLifecycleFixture) TransitionComposite(_ context.Context, _, _, status string, _ error) error {
	f.status = status
	return errors.New("stop test")
}

// MarkStopping имитирует смену состояния записи до установки признака остановки.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор записи.
//   - arg3: Причина остановки.
func (f *recordingLifecycleFixture) MarkStopping(context.Context, string, string) error {
	return records.ErrRecordStateChanged
}

// TestWorkerShutdownKeepsFinalizationRecoverable проверяет возможность продолжить завершение записи
// после остановки обработчика.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestWorkerShutdownKeepsFinalizationRecoverable(t *testing.T) {
	record := sfuTestRecord(records.ModeComposite)
	record.Status = records.StatusFinalizing
	f := &recordingLifecycleFixture{entered: make(chan struct{}), status: record.Status}
	s := NewCompositeService(CompositeOptions{Repository: f, StoragePath: t.TempDir(), Logger: log.New(io.Discard, "", 0), Config: config.CompositeConfig{PollInterval: time.Hour, LeaseTTL: time.Minute, MaxActive: 1}})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	s.Start(ctx)
	if err := s.HandleCommand(ctx, records.Command{Type: "record.start"}, record); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not begin finalization")
	}
	stop()
	s.Wait()
	if f.status != records.StatusFinalizing || f.releases != 1 {
		t.Fatalf("shutdown left status %s, released %d leases", f.status, f.releases)
	}
}

// TestRepeatedStopDoesNotPublishAnOldTransition проверяет отсутствие повторного уведомления о
// переходе состояния при повторной команде остановки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRepeatedStopDoesNotPublishAnOldTransition(t *testing.T) {
	record := sfuTestRecord(records.ModeComposite)
	record.Status = records.StatusRecording
	f := &recordingLifecycleFixture{}
	s := NewCompositeService(CompositeOptions{Repository: f, Publish: func(_ context.Context, _ records.Record, event string) error {
		f.events = append(f.events, event)
		return nil
	}, StoragePath: filepath.Join(t.TempDir(), "spool")})
	if err := s.HandleCommand(t.Context(), records.Command{Type: "record.stop"}, record); err != nil {
		t.Fatal(err)
	}
	if len(f.events) != 0 {
		t.Fatalf("announced unapplied transition %v", f.events)
	}
}

type unavailableConferenceLock struct{}

// Acquire имитирует занятость блокировки конференции другой записью.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
//   - arg3: Идентификатор записи.
func (unavailableConferenceLock) Acquire(context.Context, string, string) (bool, error) {
	return false, nil
}

// Release прерывает тест при попытке освободить чужую блокировку конференции.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор конференции.
//   - arg3: Идентификатор записи.
func (unavailableConferenceLock) Release(context.Context, string, string) error {
	panic("cannot release another recording's conference lock")
}

// TestRecordingCommandWaitsForWorkerAndConference проверяет ожидание свободного обработчика и
// блокировки конференции до подтверждения команды.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingCommandWaitsForWorkerAndConference(t *testing.T) {
	record := sfuTestRecord(records.ModeComposite)
	f := &recordingLifecycleFixture{}
	s := NewCompositeService(CompositeOptions{
		Repository: f, ConferenceLock: unavailableConferenceLock{},
		Config: config.CompositeConfig{MaxActive: 1, LeaseTTL: time.Minute},
	})
	cmd := records.Command{Type: "record.start", RecordID: record.UUID}
	s.running["other-record"] = struct{}{}
	if err := s.HandleCommand(t.Context(), cmd, record); !errors.Is(err, records.ErrRecorderBusy) {
		t.Fatalf("full worker acknowledged a new command: %v", err)
	}
	delete(s.running, "other-record")
	if err := s.HandleCommand(t.Context(), cmd, record); !errors.Is(err, records.ErrConferenceAlreadyRecording) {
		t.Fatalf("conflicting conference lock: %v", err)
	}
	if f.releases != 1 || s.Active() != 0 {
		t.Fatalf("conflicting lock retained resources: releases=%d active=%d", f.releases, s.Active())
	}
	s.BeginDrain()
	if err := s.HandleCommand(t.Context(), cmd, record); !errors.Is(err, records.ErrRecorderBusy) {
		t.Fatalf("draining worker acknowledged a new command: %v", err)
	}
	s.Wait()
}

// TestFullWorkerAnnouncesAutomaticStopOnly проверяет публикацию только автоматической остановки при
// полностью занятом обработчике.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestFullWorkerAnnouncesAutomaticStopOnly(t *testing.T) {
	record := sfuTestRecord(records.ModeComposite)
	record.Status = records.StatusStopping
	var events []string
	s := NewCompositeService(CompositeOptions{
		Config: config.CompositeConfig{MaxActive: 1},
		Publish: func(_ context.Context, _ records.Record, kind string) error {
			events = append(events, kind)
			return nil
		},
	})
	if !s.CanStart() {
		t.Fatal("empty worker rejected a start")
	}
	s.running[record.UUID] = struct{}{}
	if s.CanStart() {
		t.Fatal("full worker still accepts starts")
	}
	for _, reason := range []string{"owner_requested", "conference_finished"} {
		command := records.Command{Type: "record.stop", RecordID: record.UUID, Reason: reason}
		if err := s.HandleCommand(t.Context(), command, record); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 1 || events[0] != "recording.stopping" {
		t.Fatalf("stop events: %v", events)
	}
}
