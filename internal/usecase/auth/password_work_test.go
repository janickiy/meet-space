// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package auth

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
)

type auditUsers struct{}

// Create имитирует создание пользователя без обращения к базе.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - user: Данные регистрируемого пользователя.
func (auditUsers) Create(_ context.Context, user users.User) (users.User, error) { return user, nil }

// GetByID возвращает тестовый аккаунт с синтетическим хешем пароля.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор запрошенного пользователя.
func (auditUsers) GetByID(context.Context, string) (users.User, error) {
	return users.User{ID: "00000000-0000-4000-8000-000000000001", PasswordHash: "synthetic-hash"}, nil
}

// GetByEmail возвращает тестовую запись только для заранее заданного адреса.
//
// @Parameters:
//   - ctx: Контекст с сигналом отмены и сроком выполнения.
//   - email: Адрес почты для поиска.
func (auditUsers) GetByEmail(ctx context.Context, email string) (users.User, error) {
	if email == "existing@example.invalid" {
		return (auditUsers{}).GetByID(ctx, "")
	}
	return users.User{}, apperrors.ErrNotFound
}

// UpdateProfile имитирует обновление профиля без сохранения данных.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Изменяемые поля профиля.
//   - arg4: Ожидаемая версия авторизации.
func (auditUsers) UpdateProfile(context.Context, string, users.UpdateProfileRequest, int64) (users.User, error) {
	return users.User{}, nil
}

// DeleteAccount имитирует успешное удаление аккаунта.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Проверенный хеш пароля.
//   - arg4: Ожидаемая версия авторизации.
func (auditUsers) DeleteAccount(context.Context, string, string, int64) error { return nil }

type auditTokens struct{}

// Issue возвращает синтетический токен пользовательского доступа.
//
// @Parameters:
//   - arg1: Идентификатор пользователя.
func (auditTokens) Issue(string) (string, error) { return "synthetic-token", nil }

type blockingPasswords struct {
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int64
	active  atomic.Int64
	peak    atomic.Int64
	workErr error
	valid   bool
}

// work имитирует задержку вычисления пароля и измеряет пиковое число одновременных операций.
func (p *blockingPasswords) work() error {
	p.calls.Add(1)
	active := p.active.Add(1)
	defer p.active.Add(-1)
	for previous := p.peak.Load(); active > previous; previous = p.peak.Load() {
		if p.peak.CompareAndSwap(previous, active) {
			break
		}
	}
	if p.entered != nil {
		p.entered <- struct{}{}
	}
	if p.release != nil {
		<-p.release
	}
	return p.workErr
}

// Hash имитирует хеширование с отдельной обработкой служебного пароля выравнивания времени входа.
//
// @Parameters:
//   - password: Проверяемый пароль.
func (p *blockingPasswords) Hash(password string) (string, error) {
	if password == "dummy-password-for-login-timing" {
		return "synthetic-dummy-hash", nil
	}
	return "synthetic-hash", p.work()
}

// Verify моделирует затраты на проверку пароля и возвращает заданный результат.
//
// @Parameters:
//   - arg1: Проверяемый пароль.
//   - arg2: Сохранённый хеш.
func (p *blockingPasswords) Verify(string, string) (bool, error) { return p.valid, p.work() }

// newAuditAuth создаёт сервис авторизации с заданной реализацией обработки паролей.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - passwords: Тестовый обработчик паролей.
func newAuditAuth(t *testing.T, passwords *blockingPasswords) *Service {
	t.Helper()
	s, err := NewService(auditUsers{}, passwords, auditTokens{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// auditPasswordOperations формирует именованный набор операций
// регистрации, входа и удаления аккаунта.
//
// @Parameters:
//   - s: Сервис авторизации для вызова операций.
func auditPasswordOperations(s *Service) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"register": func(ctx context.Context) error {
			_, err := s.Register(ctx, users.RegisterRequest{Email: "audit@example.invalid", Password: "synthetic-password"})
			return err
		},
		"login": func(ctx context.Context) error {
			_, err := s.Login(ctx, users.LoginRequest{Email: "missing@example.invalid", Password: "synthetic-password"})
			return err
		},
		"delete": func(ctx context.Context) error {
			return s.DeleteAccount(ctx, "00000000-0000-4000-8000-000000000001", "synthetic-password")
		},
	}
}

// TestPasswordWorkRejectsOverload проверяет общий предел нагрузки для всех операций с паролями без
// фактического выделения памяти Argon2.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPasswordWorkRejectsOverload(t *testing.T) {
	for _, candidate := range []string{"register", "login", "delete"} {
		t.Run(candidate, func(t *testing.T) {
			passwords := &blockingPasswords{entered: make(chan struct{}, 3), release: make(chan struct{})}
			s := newAuditAuth(t, passwords)
			operations := auditPasswordOperations(s)
			finished := make(chan error, 3)
			defer func() {
				close(passwords.release)
				for range 3 {
					select {
					case <-finished:
					case <-time.After(5 * time.Second):
						t.Error("password operation did not finish")
					}
				}
			}()
			for _, name := range []string{"register", "login"} {
				go func() { finished <- operations[name](context.Background()) }()
				select {
				case <-passwords.entered:
				case <-time.After(5 * time.Second):
					t.Fatal("password operation did not start")
				}
			}
			go func() { finished <- operations[candidate](context.Background()) }()
			select {
			case err := <-finished:
				finished <- err
				if !errors.Is(err, apperrors.ErrRateLimited) {
					t.Fatalf("overload error = %v, want rate limited", err)
				}
			case <-passwords.entered:
				t.Fatalf("overloaded request entered password work: peak=%d, want <=2", passwords.peak.Load())
			case <-time.After(5 * time.Second):
				t.Fatal("overloaded request queued instead of returning promptly")
			}
			if peak := passwords.peak.Load(); peak != 2 {
				t.Fatalf("peak password work = %d, want 2", peak)
			}
		})
	}
}

// TestCancelledPasswordWorkDoesNotHash проверяет, что отменённый запрос не запускает
// дорогостоящее вычисление хеша.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCancelledPasswordWorkDoesNotHash(t *testing.T) {
	for _, name := range []string{"register", "login", "delete"} {
		t.Run(name, func(t *testing.T) {
			passwords := &blockingPasswords{}
			s := newAuditAuth(t, passwords)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			err := auditPasswordOperations(s)[name](ctx)
			if !errors.Is(err, context.Canceled) || passwords.calls.Load() != 0 {
				t.Fatalf("error=%v, password calls=%d; want cancellation before hashing", err, passwords.calls.Load())
			}
		})
	}
}

// TestPasswordWorkReleasesCapacity проверяет восстановление доступной ёмкости
// после ошибки вычисления пароля.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPasswordWorkReleasesCapacity(t *testing.T) {
	want := errors.New("synthetic hash failure")
	passwords := &blockingPasswords{workErr: want}
	s := newAuditAuth(t, passwords)
	for range 8 {
		for name, operation := range auditPasswordOperations(s) {
			if err := operation(context.Background()); !errors.Is(err, want) {
				t.Fatalf("%s error = %v, want original hash failure", name, err)
			}
		}
	}
}

// TestPasswordWorkSequentialSuccess проверяет освобождение ресурсов при последовательных
// регистрации, входе и удалении аккаунта с подтверждением пароля.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPasswordWorkSequentialSuccess(t *testing.T) {
	passwords := &blockingPasswords{valid: true}
	s := newAuditAuth(t, passwords)
	for range 8 {
		if _, err := s.Register(context.Background(), users.RegisterRequest{Email: "audit@example.invalid", Password: "synthetic-password"}); err != nil {
			t.Fatal(err)
		}
		login, err := s.Login(context.Background(), users.LoginRequest{Email: "existing@example.invalid", Password: "synthetic-password"})
		if err != nil || login.AccessToken != "synthetic-token" {
			t.Fatalf("login returned error=%v token=%q", err, login.AccessToken)
		}
		if err := s.DeleteAccount(context.Background(), login.User.ID, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	if got := passwords.calls.Load(); got != 24 {
		t.Fatalf("password calls=%d, want 24", got)
	}
}
