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
	"time"

	"github.com/janickiy/meet-space/internal/domain/admin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	domain "github.com/janickiy/meet-space/internal/domain/directory"
	"github.com/janickiy/meet-space/internal/domain/jobs"
	"github.com/janickiy/meet-space/internal/domain/users"
)

type Settings interface {
	// LDAP возвращает конфигурацию подключения к LDAP.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	LDAP(context.Context) (domain.Config, error)
}

type Accounts interface {
	// BeginLDAPLogin фиксирует начало проверки учётной записи в каталоге.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	BeginLDAPLogin(context.Context) (domain.LoginObservation, error)
	// UpsertLDAP создаёт или обновляет аккаунт по подтверждённой записи LDAP.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: сведения о пользователе из каталога LDAP.
	//   - arg3: ожидаемая версия настроек каталога.
	//   - arg4: версия и время начала проверки пользователя в каталоге.
	UpsertLDAP(context.Context, domain.Entry, int64, domain.LoginObservation) (users.User, error)
	// ApplyLDAPSnapshot применяет полный снимок каталога. При наличии аренды успешный результат
	// сохраняется в одной транзакции со снимком.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: полный проверенный набор пользователей каталога.
	//   - arg3: ожидаемая версия настроек каталога.
	//   - arg4: время начала получения снимка каталога.
	ApplyLDAPSnapshot(context.Context, []domain.Entry, int64, time.Time) (domain.LDAPApplyResult, error)
}

type Queue interface {
	// Enqueue планирует синхронизацию каталога с учётом интервала, ручного запуска и текущего
	// задания.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: ожидаемая версия настроек каталога.
	//   - arg3: интервал между запланированными синхронизациями.
	//   - arg4: инициирована ли синхронизация вручную.
	//   - arg5: сведения об инициаторе и запросе для журнала аудита.
	Enqueue(context.Context, int64, time.Duration, bool, admin.AuditInput) (bool, error)
	// Succeeded проверяет, завершилась ли предыдущая попытка выполнения задания успешно.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: задание очереди с данными действующей аренды.
	Succeeded(context.Context, jobs.Job) (bool, error)
	// Begin отмечает начало синхронизации и возвращает время запуска по часам БД.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: задание очереди с данными действующей аренды.
	Begin(context.Context, jobs.Job) (time.Time, error)
	// Complete завершает синхронизацию каталога с сохранением счётчиков и кода результата.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: задание очереди с данными действующей аренды.
	//   - arg3: счётчики результатов применения снимка каталога.
	//   - arg4: общее число записей в снимке каталога.
	//   - arg5: код ошибки синхронизации или пустая строка при успехе.
	Complete(context.Context, jobs.Job, domain.LDAPApplyResult, int, string) error
	// Status возвращает состояние последней синхронизации каталога.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	Status(context.Context) (domain.SyncStatus, error)
}

// Service использует LDAP только при входе и синхронизации; обычные запросы проверяют локальную сессию.
type Service struct {
	settings Settings
	client   domain.Client
	accounts Accounts
	queue    Queue
}

// New создаёт службу проверки учётных данных и синхронизации каталога.
//
// @Parameters:
//   - settings: источник конфигурации LDAP.
//   - client: клиент каталога LDAP.
//   - accounts: хранилище аккаунтов и их привязок к каталогу.
//   - queue: очередь синхронизации каталога.
func New(settings Settings, client domain.Client, accounts Accounts, queue Queue) *Service {
	return &Service{settings: settings, client: client, accounts: accounts, queue: queue}
}

// Enabled сообщает, включён ли вход через LDAP.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (s *Service) Enabled(ctx context.Context) (bool, error) {
	if reader, ok := s.settings.(interface {
		LDAPEnabled(context.Context) (bool, error)
	}); ok {
		return reader.LDAPEnabled(ctx)
	}
	cfg, err := s.settings.LDAP(ctx)
	return cfg.Enabled, err
}

// Authenticate проверяет логин и пароль через LDAP и возвращает связанный аккаунт.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - login: значение для поиска пользователя в каталоге.
//   - password: пароль пользователя.
func (s *Service) Authenticate(ctx context.Context, login, password string) (users.User, error) {
	return s.authenticate(ctx, login, password, false)
}

// AuthenticateEmail использует почтовый атрибут для входа, сохраняя отдельный LDAP логин профиля.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - email: адрес электронной почты пользователя.
//   - password: пароль пользователя.
func (s *Service) AuthenticateEmail(ctx context.Context, email, password string) (users.User, error) {
	return s.authenticate(ctx, email, password, true)
}

// authenticate ищет пользователя по выбранному идентификатору и связывает успешный вход с локальным
// аккаунтом.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - identifier: значение атрибута логина или электронной почты.
//   - password: пароль пользователя.
//   - byEmail: искать ли пользователя по адресу почты вместо логина.
func (s *Service) authenticate(ctx context.Context, identifier, password string, byEmail bool) (users.User, error) {
	cfg, err := s.settings.LDAP(ctx)
	if err != nil {
		return users.User{}, publicError(err)
	}
	if !cfg.Enabled {
		return users.User{}, apperrors.New(apperrors.ErrUnauthorized, "Корпоративный вход отключён")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutSeconds)*time.Second)
	defer cancel()
	// Вход и синхронизации сравнивают начало чтения по одним часам БД.
	observation, err := s.accounts.BeginLDAPLogin(ctx)
	if err != nil {
		return users.User{}, publicError(err)
	}
	var entry domain.Entry
	if byEmail {
		client, ok := s.client.(interface {
			AuthenticateEmail(context.Context, domain.Config, string, string) (domain.Entry, error)
		})
		if !ok {
			return users.User{}, apperrors.ErrUnavailable
		}
		entry, err = client.AuthenticateEmail(ctx, cfg, identifier, password)
	} else {
		entry, err = s.client.Authenticate(ctx, cfg, identifier, password)
	}
	if err != nil {
		return users.User{}, publicError(err)
	}
	if entry.Disabled {
		return users.User{}, publicError(domain.ErrNotAllowed)
	}
	user, err := s.accounts.UpsertLDAP(ctx, entry, cfg.Revision, observation)
	if err != nil {
		return users.User{}, publicError(err)
	}
	return user, nil
}

// RecheckQRAccount повторно проверяет уже привязанный аккаунт без пароля, создания привязки и
// перехода к локальному входу.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - email: адрес электронной почты пользователя.
//   - externalID: неизменяемый идентификатор пользователя в корпоративном каталоге.
func (s *Service) RecheckQRAccount(ctx context.Context, email, externalID string) (int64, error) {
	cfg, err := s.settings.LDAP(ctx)
	if err != nil {
		return 0, publicError(err)
	}
	if !cfg.Enabled || externalID == "" || email == "" {
		return 0, apperrors.ErrForbidden
	}
	client, ok := s.client.(interface {
		LookupAllowed(context.Context, domain.Config, string) (domain.Entry, error)
	})
	if !ok {
		return 0, apperrors.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutSeconds)*time.Second)
	defer cancel()
	entry, err := client.LookupAllowed(ctx, cfg, email)
	if errors.Is(err, domain.ErrInvalidCredentials) || errors.Is(err, domain.ErrNotAllowed) {
		return 0, apperrors.ErrForbidden
	}
	if err != nil {
		return 0, publicError(err)
	}
	if entry.Disabled || entry.ExternalID != externalID || users.NormalizeEmail(entry.Email) != users.NormalizeEmail(email) {
		return 0, apperrors.ErrForbidden
	}
	return cfg.Revision, nil
}

// Test проверяет подключение к каталогу для указанной версии настроек.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - revision: ожидаемая версия настроек каталога.
func (s *Service) Test(ctx context.Context, revision int64) (domain.TestResult, error) {
	cfg, err := s.settings.LDAP(ctx)
	if err != nil {
		return domain.TestResult{}, publicError(err)
	}
	if cfg.Revision != revision {
		return domain.TestResult{}, apperrors.New(apperrors.ErrConflict, "Настройки LDAP изменились. Обновите страницу и повторите проверку.")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := s.client.Test(ctx, cfg)
	if err != nil {
		return domain.TestResult{}, publicError(err)
	}
	current, err := s.settings.LDAP(ctx)
	if err != nil {
		return domain.TestResult{}, publicError(err)
	}
	if current.Revision != revision {
		return domain.TestResult{}, apperrors.New(apperrors.ErrConflict, "Настройки LDAP изменились во время проверки. Повторите проверку.")
	}
	return result, nil
}

// Status возвращает состояние синхронизации с каталогом LDAP.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
func (s *Service) Status(ctx context.Context) (domain.SyncStatus, error) {
	return s.queue.Status(ctx)
}

// Enqueue синхронизирует запросы админки и таймеров всех экземпляров через одну строку БД.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - manual: инициирована ли синхронизация вручную.
//   - audit: сведения об инициаторе и запросе для журнала аудита.
//   - expectedRevision: необязательная ожидаемая версия настроек при ручном запуске.
func (s *Service) Enqueue(ctx context.Context, manual bool, audit admin.AuditInput, expectedRevision ...int64) error {
	cfg, err := s.settings.LDAP(ctx)
	if err != nil {
		return publicError(err)
	}
	if len(expectedRevision) > 0 && cfg.Revision != expectedRevision[0] {
		return apperrors.New(apperrors.ErrConflict, "Настройки LDAP изменились. Обновите страницу и повторите синхронизацию.")
	}
	if !cfg.Enabled {
		if manual {
			return apperrors.New(apperrors.ErrInvalidInput, "Сначала сохраните и включите LDAP")
		}
		return nil
	}
	_, err = s.queue.Enqueue(ctx, cfg.Revision, time.Duration(cfg.SyncIntervalMinutes)*time.Minute, manual, audit)
	return err
}

// Handle выполняет задание на полную синхронизацию пользователей из LDAP.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - job: задание очереди с данными действующей аренды.
func (s *Service) Handle(ctx context.Context, job jobs.Job) error {
	if job.Kind != domain.SyncJobKind {
		return jobs.ErrSkip
	}
	startedAt, err := s.queue.Begin(ctx, job)
	if errors.Is(err, domain.ErrSyncAlreadySucceeded) {
		return nil
	}
	if err != nil {
		return err
	}
	cfg, err := s.settings.LDAP(ctx)
	if err != nil {
		return s.failed(ctx, job, err)
	}
	if !cfg.Enabled || cfg.Revision != job.Version {
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := s.queue.Complete(finish, job, domain.LDAPApplyResult{}, 0, "directory_config_changed"); err != nil {
			return err
		}
		return jobs.ErrSkip
	}
	entries, err := s.client.Scan(ctx, cfg)
	if err != nil {
		return s.failed(ctx, job, err)
	}
	// Только полностью полученный и проверенный снимок попадает в атомарную транзакцию.
	_, err = s.accounts.ApplyLDAPSnapshot(domain.WithSyncLease(ctx, job), entries, cfg.Revision, startedAt)
	if err != nil {
		return s.failed(ctx, job, err)
	}
	return nil
}

// failed фиксирует неудачную попытку синхронизации и определяет возможность повтора.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - job: задание очереди с данными действующей аренды.
//   - cause: причина сбоя синхронизации.
func (s *Service) failed(ctx context.Context, job jobs.Job, cause error) error {
	code, retry := failureCode(cause)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.queue.Complete(finish, job, domain.LDAPApplyResult{}, 0, code); err != nil {
		if errors.Is(err, domain.ErrSyncAlreadySucceeded) {
			return nil
		}
		return err
	}
	return jobs.Error{Code: code, Retryable: retry}
}

// Fail завершает отображаемое состояние после исчерпания повторов или аварии обработчика.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - job: задание очереди с данными действующей аренды.
//   - code: код ошибки синхронизации или пустая строка при успехе.
func (s *Service) Fail(ctx context.Context, job jobs.Job, code string) error {
	return s.queue.Complete(ctx, job, domain.LDAPApplyResult{}, 0, code)
}

// RecoverSync проверяет сохранённый результат без нового обращения к LDAP.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - job: задание очереди с данными действующей аренды.
func (s *Service) RecoverSync(ctx context.Context, job jobs.Job) error {
	succeeded, err := s.queue.Succeeded(ctx, job)
	if err != nil || succeeded {
		return err
	}
	return jobs.Error{Code: "attempts_exhausted"}
}

// failureCode сопоставляет ошибке каталога безопасный код и признак возможности повтора.
//
// @Parameters:
//   - err: причина сбоя при работе с каталогом.
func failureCode(err error) (string, bool) {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "directory_timeout", true
	case errors.Is(err, domain.ErrInvalidConfig):
		return "directory_invalid_config", false
	case errors.Is(err, domain.ErrIncompleteScan):
		return "directory_incomplete_scan", true
	case errors.Is(err, domain.ErrUnavailable), errors.Is(err, apperrors.ErrUnavailable):
		return "directory_unavailable", true
	case errors.Is(err, apperrors.ErrConflict):
		return "directory_conflict", false
	default:
		return "directory_persistence", true
	}
}

// publicError заменяет внутреннюю ошибку каталога безопасным сообщением для клиента.
//
// @Parameters:
//   - err: причина сбоя при работе с каталогом.
func publicError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, domain.ErrInvalidCredentials), errors.Is(err, domain.ErrNotAllowed):
		return apperrors.New(apperrors.ErrUnauthorized, "Не удалось войти. Проверьте корпоративный логин и пароль.")
	case errors.Is(err, apperrors.ErrConflict):
		return apperrors.New(apperrors.ErrConflict, "Не удалось связать учётную запись с каталогом. Обратитесь к администратору.")
	case errors.Is(err, domain.ErrInvalidConfig):
		return apperrors.New(apperrors.ErrInvalidInput, "Проверьте настройки подключения LDAP")
	default:
		return apperrors.New(apperrors.ErrUnavailable, "Каталог пользователей временно недоступен. Повторите попытку позже.")
	}
}
