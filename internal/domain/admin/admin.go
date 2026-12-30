// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

// Package admin defines a separate administrative identity boundary.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

const CookieName = "__Secure-meetspace_admin_session"
const CookiePath = "/api/v1/admin"
const SessionTTL = 12 * time.Hour

// Administrator must never expose its password hash through JSON.
type Administrator struct {
	ID           string     `json:"id" gorm:"type:uuid;primaryKey"`
	Username     string     `json:"username"`
	PasswordHash string     `json:"-"`
	Name         string     `json:"name"`
	Email        *string    `json:"email"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	LastLoginAt  *time.Time `json:"lastLoginAt"`
}

// TableName возвращает имя таблицы administrators для сопоставления модели в GORM.
func (Administrator) TableName() string { return "administrators" }

type Session struct {
	ID              string    `json:"-" gorm:"type:uuid;primaryKey"`
	AdministratorID string    `json:"-"`
	TokenHash       string    `json:"-"`
	CreatedAt       time.Time `json:"-"`
	ExpiresAt       time.Time `json:"-"`
}

// TableName возвращает имя таблицы administrator_sessions для сопоставления модели в GORM.
func (Session) TableName() string { return "administrator_sessions" }

type AuditInput struct {
	AdministratorID string
	Username        string
	Action          string
	ObjectType      string
	ObjectID        string
	IP              string
	UserAgent       string
	Metadata        map[string]any
}

type AuditEvent struct {
	ID              string          `json:"id"`
	AdministratorID *string         `json:"administratorId"`
	Username        string          `json:"administratorUsername"`
	Action          string          `json:"action"`
	ObjectType      string          `json:"objectType"`
	ObjectID        string          `json:"objectId"`
	IP              string          `json:"ip"`
	UserAgent       string          `json:"userAgent"`
	Metadata        json.RawMessage `json:"metadata"`
	CreatedAt       time.Time       `json:"createdAt"`
}

// TableName возвращает имя таблицы administrator_audit_log для сопоставления модели в GORM.
func (AuditEvent) TableName() string { return "administrator_audit_log" }

type UserView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     *string   `json:"email"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

type Query struct {
	Page, PageSize                             int
	Q, Status, Sort, Order, Action, ObjectType string
}

// Normalized приводит параметры страницы и сортировки к допустимым значениям.
func (q Query) Normalized() Query {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Page > 100000 {
		q.Page = 100000
	}
	if q.PageSize < 1 {
		q.PageSize = 20
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}
	q.Q = strings.ToValidUTF8(strings.TrimSpace(q.Q), "")
	if runes := []rune(q.Q); len(runes) > 200 {
		q.Q = string(runes[:200])
	}
	if q.Order != "asc" {
		q.Order = "desc"
	}
	return q
}

// Offset вычисляет смещение первой строки запрошенной страницы.
func (q Query) Offset() int { q = q.Normalized(); return (q.Page - 1) * q.PageSize }

type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
}

// NewPage создаёт пустую страницу результатов с проверенными параметрами.
//
// @Parameters:
//   - q: параметры отбора, сортировки и пагинации.
func NewPage[T any](q Query) Page[T] {
	q = q.Normalized()
	return Page[T]{Items: []T{}, Page: q.Page, PageSize: q.PageSize}
}

type CreateRequest struct {
	Username string  `json:"username"`
	Password string  `json:"password"`
	Name     string  `json:"name"`
	Email    *string `json:"email"`
}
type UpdateRequest struct {
	Username *string `json:"username"`
	Name     *string `json:"name"`
	Email    *string `json:"email"`
	Status   *string `json:"status"`
}

// UnmarshalJSON разбирает изменение профиля администратора, различая отсутствие поля почты и явное
// значение null.
//
// @Parameters:
//   - data: JSON с полями для обновления профиля.
func (r *UpdateRequest) UnmarshalJSON(data []byte) error {
	type plain UpdateRequest
	var next plain
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&next); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if raw, exists := fields["email"]; exists && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		empty := ""
		next.Email = &empty
	}
	*r = UpdateRequest(next)
	return nil
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.@+_-]{2,39}$`)

// NormalizeUsername проверяет формат логина администратора после удаления пробелов и приведения к
// нижнему регистру.
//
// @Parameters:
//   - v: логин администратора до нормализации.
func NormalizeUsername(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if !usernamePattern.MatchString(v) {
		return "", apperrors.New(apperrors.ErrInvalidInput, "Логин должен начинаться с латинской буквы или цифры и содержать 3–40 символов: латинские буквы, цифры, . - _ @ +")
	}
	return v, nil
}

// ValidatePassword проверяет длину пароля администратора и корректность UTF-8.
//
// @Parameters:
//   - v: проверяемый пароль администратора.
func ValidatePassword(v string) error {
	n := utf8.RuneCountInString(v)
	if !utf8.ValidString(v) || n < 8 || n > 128 || len(v) > 512 {
		return apperrors.New(apperrors.ErrInvalidInput, "Пароль должен содержать от 8 до 128 символов")
	}
	return nil
}

// ValidateName проверяет, что имя администратора заполнено и не превышает лимит длины.
//
// @Parameters:
//   - v: отображаемое имя администратора.
func ValidateName(v string) error {
	if utf8.RuneCountInString(strings.TrimSpace(v)) < 1 || utf8.RuneCountInString(v) > 100 {
		return apperrors.New(apperrors.ErrInvalidInput, "Укажите имя длиной до 100 символов")
	}
	return nil
}

// NormalizeEmail нормализует и проверяет необязательный адрес администратора.
//
// @Parameters:
//   - v: указатель на адрес почты или nil при его отсутствии.
func NormalizeEmail(v *string) (*string, error) {
	if v == nil || strings.TrimSpace(*v) == "" {
		return nil, nil
	}
	s := strings.ToLower(strings.TrimSpace(*v))
	a, e := mail.ParseAddress(s)
	if e != nil || a.Address != s || len(s) > 254 {
		return nil, apperrors.New(apperrors.ErrInvalidInput, "Некорректный email")
	}
	return &s, nil
}

type Repository interface {
	// ByUsername ищет администратора по логину.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: нормализованный логин администратора.
	ByUsername(context.Context, string) (Administrator, error)
	// ByID ищет администратора по идентификатору.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор администратора.
	ByID(context.Context, string) (Administrator, error)
	// Status возвращает состояние инициализации административных аккаунтов.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	Status(context.Context) (*Administrator, error)
	// Bootstrap создаёт первого администратора в неинициализированной системе.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: данные создаваемого администратора.
	Bootstrap(context.Context, Administrator) (Administrator, error)
	// Create создаёт администратора и регистрирует действие в журнале аудита.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: данные создаваемого администратора.
	//   - arg3: сведения об инициаторе и запросе для журнала аудита.
	Create(context.Context, Administrator, AuditInput) (Administrator, error)
	// Update обновляет указанные поля администратора и записывает событие аудита.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор администратора.
	//   - arg3: изменяемые поля административного аккаунта.
	//   - arg4: сведения об инициаторе и запросе для журнала аудита.
	Update(context.Context, string, UpdateRequest, AuditInput) (Administrator, error)
	// Delete удаляет администратора с проверкой сохранения действующего доступа к панели.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор администратора.
	//   - arg3: сведения об инициаторе и запросе для журнала аудита.
	Delete(context.Context, string, AuditInput) error
	// ChangePassword меняет хеш пароля администратора с проверкой ранее подтверждённого хеша при
	// самостоятельной смене.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор администратора.
	//   - arg3: новый хеш пароля администратора.
	//   - arg4: хеш пароля, с которым сверялись учётные данные до начала транзакции.
	//   - arg5: сведения об инициаторе и запросе для журнала аудита.
	ChangePassword(context.Context, string, string, string, AuditInput) error
	// CreateSession открывает сеанс администратора после проверки актуальности хеша пароля.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: сведения о новом административном сеансе.
	//   - arg3: хеш пароля, с которым сверялись учётные данные до начала транзакции.
	//   - arg4: сведения об инициаторе и запросе для журнала аудита.
	CreateSession(context.Context, Session, string, AuditInput) error
	// Authenticate находит администратора по хешу действующего сеанса.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: хеш токена административного сеанса.
	Authenticate(context.Context, string) (Administrator, error)
	// RevokeSession отзывает административный сеанс и фиксирует выход.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: хеш токена административного сеанса.
	//   - arg3: сведения об инициаторе и запросе для журнала аудита.
	RevokeSession(context.Context, string, AuditInput) error
	// Audit добавляет событие в журнал административных действий.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: сведения о событии для записи в журнал аудита.
	Audit(context.Context, AuditInput) error
	// LoginAllowed проверяет возможность входа по истории попыток с данного IP и логина.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес клиента при попытке входа.
	//   - arg3: логин администратора.
	LoginAllowed(context.Context, string, string) (bool, error)
	// List возвращает страницу списка администраторов.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: параметры отбора, сортировки и пагинации.
	List(context.Context, Query) (Page[Administrator], error)
	// Users возвращает страницу пользователей с учётом фильтров панели.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: параметры отбора, сортировки и пагинации.
	Users(context.Context, Query) (Page[UserView], error)
	// SetUserStatus меняет статус пользовательского аккаунта с записью в журнал аудита.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользовательского аккаунта.
	//   - arg3: новый статус аккаунта пользователя.
	//   - arg4: сведения об инициаторе и запросе для журнала аудита.
	SetUserStatus(context.Context, string, string, AuditInput) (UserView, error)
	// AuditLog возвращает страницу журнала действий администраторов.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: параметры отбора, сортировки и пагинации.
	AuditLog(context.Context, Query) (Page[AuditEvent], error)
}
