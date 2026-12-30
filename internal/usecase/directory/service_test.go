// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package directory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/admin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	domain "github.com/janickiy/meet-space/internal/domain/directory"
	"github.com/janickiy/meet-space/internal/domain/jobs"
	"github.com/janickiy/meet-space/internal/domain/users"
)

type settingsStub struct{ config domain.Config }

// LDAP возвращает заданные параметры подключения к каталогу.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (s settingsStub) LDAP(context.Context) (domain.Config, error) { return s.config, nil }

type clientStub struct {
	err    error
	called bool
}

// Authenticate отмечает вызов авторизации в LDAP и возвращает тестовую запись.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Настройки подключения к каталогу.
//   - arg3: Логин пользователя.
//   - arg4: Пароль пользователя.
func (c *clientStub) Authenticate(context.Context, domain.Config, string, string) (domain.Entry, error) {
	c.called = true
	return domain.Entry{ExternalID: "stable-id", Email: "test@example.invalid"}, c.err
}

// Scan отмечает обход LDAP и возвращает подготовленный список пользователей.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Настройки сканирования каталога.
func (c *clientStub) Scan(context.Context, domain.Config) ([]domain.Entry, error) {
	c.called = true
	return []domain.Entry{{ExternalID: "stable-id", Email: "test@example.invalid"}}, c.err
}

// Test возвращает заданный результат проверки подключения к LDAP.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Проверяемые настройки каталога.
func (c *clientStub) Test(context.Context, domain.Config) (domain.TestResult, error) {
	return domain.TestResult{}, c.err
}

type accountsStub struct {
	called bool
	lease  jobs.Job
}

// BeginLDAPLogin имитирует начало наблюдения за входом LDAP с текущим временем.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (a *accountsStub) BeginLDAPLogin(context.Context) (domain.LoginObservation, error) {
	return domain.LoginObservation{StartedAt: time.Now()}, nil
}

// UpsertLDAP фиксирует попытку создания или обновления аккаунта из LDAP.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Запись пользователя каталога.
//   - arg3: Версия настроек.
//   - arg4: Состояние каталога на момент начала входа.
func (a *accountsStub) UpsertLDAP(context.Context, domain.Entry, int64, domain.LoginObservation) (users.User, error) {
	a.called = true
	return users.User{}, nil
}

// ApplyLDAPSnapshot извлекает аренду из контекста и имитирует создание
// пользователей из снимка LDAP.
//
// @Parameters:
//   - ctx: Контекст задания с арендой обработчика.
//   - entries: Записи снимка каталога.
//   - revision: Версия настроек.
//   - started: Время начала сканирования.
func (a *accountsStub) ApplyLDAPSnapshot(ctx context.Context, entries []domain.Entry, revision int64, started time.Time) (domain.LDAPApplyResult, error) {
	a.called = true
	a.lease, _ = domain.SyncLeaseFromContext(ctx)
	return domain.LDAPApplyResult{Created: len(entries)}, nil
}

type queueStub struct {
	code          string
	called        bool
	completeError error
}

// Enqueue отмечает постановку задания синхронизации LDAP в очередь.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Версия конфигурации.
//   - arg3: Минимальный интервал запуска.
//   - arg4: Признак ручного запуска.
//   - arg5: Сведения о действии администратора.
func (q *queueStub) Enqueue(context.Context, int64, time.Duration, bool, admin.AuditInput) (bool, error) {
	q.called = true
	return true, nil
}

// Succeeded имитирует отсутствие успешного завершения задания синхронизации.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Проверяемое задание.
func (q *queueStub) Succeeded(context.Context, jobs.Job) (bool, error) { return false, nil }

// Begin возвращает время начала обработки задания LDAP.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Запускаемое задание.
func (q *queueStub) Begin(context.Context, jobs.Job) (time.Time, error) { return time.Now(), nil }

// Complete запоминает код окончания синхронизации и имитирует результат его сохранения.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Завершаемое задание.
//   - arg3: Статистика применения снимка.
//   - arg4: Число записей каталога.
//   - code: Код результата.
func (q *queueStub) Complete(_ context.Context, _ jobs.Job, _ domain.LDAPApplyResult, _ int, code string) error {
	q.code = code
	return q.completeError
}

// Status возвращает пустую сводку состояния синхронизации.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (q *queueStub) Status(context.Context) (domain.SyncStatus, error) {
	return domain.SyncStatus{}, nil
}

// TestSupersededConfigPreservesStatusPersistenceFailure проверяет передачу ошибки сохранения
// результата при устаревшей версии настроек.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSupersededConfigPreservesStatusPersistenceFailure(t *testing.T) {
	want := errors.New("database unavailable")
	queue := &queueStub{completeError: want}
	service := New(settingsStub{domain.Config{Revision: 5}}, &clientStub{}, &accountsStub{}, queue)
	if err := service.Handle(context.Background(), jobs.Job{Kind: domain.SyncJobKind, Version: 4}); !errors.Is(err, want) {
		t.Fatalf("lost completion failure: %v", err)
	}
}

type changingSettings struct{ revision int64 }

// LDAP возвращает текущие настройки LDAP и меняет их версию для следующего запроса.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (s *changingSettings) LDAP(context.Context) (domain.Config, error) {
	previous := s.revision
	s.revision++
	return domain.Config{Revision: previous}, nil
}

// TestConnectionCheckRejectsConcurrentSettingsChange проверяет отклонение результата проверки LDAP
// при одновременном изменении настроек.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestConnectionCheckRejectsConcurrentSettingsChange(t *testing.T) {
	service := New(&changingSettings{revision: 5}, &clientStub{}, &accountsStub{}, &queueStub{})
	if _, err := service.Test(context.Background(), 5); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("test confirmed a superseded configuration: %v", err)
	}
}

// TestFailedDirectoryReadCannotModifyAccounts проверяет сохранность аккаунтов при неудачном
// или неполном чтении каталога.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestFailedDirectoryReadCannotModifyAccounts(t *testing.T) {
	for _, err := range []error{domain.ErrIncompleteScan, domain.ErrUnavailable, context.DeadlineExceeded} {
		t.Run(err.Error(), func(t *testing.T) {
			client, accounts, queue := &clientStub{err: err}, &accountsStub{}, &queueStub{}
			service := New(settingsStub{domain.Config{Enabled: true, Revision: 4}}, client, accounts, queue)
			if err := service.Handle(context.Background(), jobs.Job{Kind: domain.SyncJobKind, Version: 4}); err == nil {
				t.Fatal("failed scan accepted")
			}
			if accounts.called {
				t.Fatal("partial scan reached account persistence")
			}
			if queue.code == "" {
				t.Fatal("failure not visible in admin status")
			}
		})
	}
}

// TestSupersededConfigDoesNotReadOrModifyDirectory проверяет отказ от обращения к каталогу при
// устаревшей конфигурации задания.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSupersededConfigDoesNotReadOrModifyDirectory(t *testing.T) {
	client, accounts, queue := &clientStub{}, &accountsStub{}, &queueStub{}
	service := New(settingsStub{domain.Config{Enabled: true, Revision: 5}}, client, accounts, queue)
	if err := service.Handle(context.Background(), jobs.Job{Kind: domain.SyncJobKind, Version: 4}); !errors.Is(err, jobs.ErrSkip) {
		t.Fatal(err)
	}
	if client.called || accounts.called {
		t.Fatal("stale job used current configuration")
	}
}

// TestSnapshotPersistenceReceivesWorkerLease проверяет передачу аренды обработчика
// при сохранении снимка LDAP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSnapshotPersistenceReceivesWorkerLease(t *testing.T) {
	client, accounts, queue := &clientStub{}, &accountsStub{}, &queueStub{}
	service := New(settingsStub{domain.Config{Enabled: true, Revision: 4}}, client, accounts, queue)
	job := jobs.Job{ID: "job", LeaseToken: "lease", Kind: domain.SyncJobKind, Version: 4}
	if err := service.Handle(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if accounts.lease.ID != job.ID || accounts.lease.LeaseToken != job.LeaseToken {
		t.Fatal("lost lease")
	}
}

// TestInvalidLDAPLoginNeverCreatesAccount проверяет запрет создания аккаунта при
// неверных учётных данных LDAP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestInvalidLDAPLoginNeverCreatesAccount(t *testing.T) {
	client, accounts, queue := &clientStub{err: domain.ErrInvalidCredentials}, &accountsStub{}, &queueStub{}
	service := New(settingsStub{domain.Config{Enabled: true, Revision: 4, TimeoutSeconds: 5}}, client, accounts, queue)
	if _, err := service.Authenticate(context.Background(), "employee", "wrong"); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatal(err)
	}
	if accounts.called {
		t.Fatal("invalid login created an account")
	}
}

// TestDisabledDirectoryRetainsLocalOnlyOperation проверяет отсутствие обращений к отключённому
// каталогу в локальном режиме.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDisabledDirectoryRetainsLocalOnlyOperation(t *testing.T) {
	client, accounts, queue := &clientStub{}, &accountsStub{}, &queueStub{}
	service := New(settingsStub{}, client, accounts, queue)
	if _, err := service.Authenticate(context.Background(), "employee", "password"); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatal(err)
	}
	if err := service.Enqueue(context.Background(), false, admin.AuditInput{}); err != nil {
		t.Fatal(err)
	}
	if err := service.Enqueue(context.Background(), true, admin.AuditInput{}); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal(err)
	}
	if client.called || accounts.called || queue.called {
		t.Fatal("disabled LDAP performed work")
	}
}

type emailClientProbe struct {
	clientStub
	cfg   domain.Config
	email string
}

// AuthenticateEmail запоминает настройки каталога и адрес почты для проверки способа входа.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - cfg: Параметры подключения к каталогу.
//   - email: Адрес пользователя для входа.
//   - password: Пароль пользователя.
func (c *emailClientProbe) AuthenticateEmail(_ context.Context, cfg domain.Config, email, password string) (domain.Entry, error) {
	c.cfg, c.email = cfg, email
	return domain.Entry{ExternalID: "stable-id", Login: "employee", Email: email}, c.err
}

// TestEmailLoginPreservesDirectoryIdentityConfiguration проверяет сохранение настроек идентификации
// LDAP при авторизации по почте.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEmailLoginPreservesDirectoryIdentityConfiguration(t *testing.T) {
	cfg := domain.Config{Enabled: true, Revision: 7, TimeoutSeconds: 5, LoginAttribute: "sAMAccountName", EmailAttribute: "mail"}
	client, accounts := &emailClientProbe{}, &accountsStub{}
	service := New(settingsStub{cfg}, client, accounts, &queueStub{})
	if _, err := service.AuthenticateEmail(context.Background(), "employee@example.invalid", "password"); err != nil {
		t.Fatal(err)
	}
	if client.cfg.LoginAttribute != "sAMAccountName" || client.cfg.EmailAttribute != "mail" || client.email != "employee@example.invalid" || client.called || !accounts.called {
		t.Fatal("email login rewrote LDAP identity or used legacy lookup")
	}
}

// TestEmailLoginFailureDoesNotCreateDirectoryAccount проверяет отсутствие нового аккаунта при
// неудачной авторизации через почту LDAP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEmailLoginFailureDoesNotCreateDirectoryAccount(t *testing.T) {
	for _, cause := range []error{domain.ErrInvalidCredentials, domain.ErrNotAllowed, domain.ErrUnavailable, domain.ErrIncompleteScan} {
		client, accounts := &emailClientProbe{clientStub: clientStub{err: cause}}, &accountsStub{}
		service := New(settingsStub{domain.Config{Enabled: true, TimeoutSeconds: 5}}, client, accounts, &queueStub{})
		if _, err := service.AuthenticateEmail(context.Background(), "employee@example.invalid", "password"); err == nil || accounts.called {
			t.Fatalf("failed email login reached account persistence: %v", err)
		}
	}
}
