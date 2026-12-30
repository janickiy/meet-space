// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package settings

import (
	"context"
	"encoding/json"

	"github.com/janickiy/meet-space/internal/domain/admin"
)

const DefaultRecordingRetentionDays = 7

// Values is safe to expose to runtime consumers. It never contains credentials.
type Values struct {
	Revision                     int64  `json:"revision"`
	AttachmentMaxBytes           int64  `json:"attachmentMaxBytes"`
	MediaMaxPeers                int    `json:"mediaMaxPeers"`
	MediaMaxRooms                int    `json:"mediaMaxRooms"`
	RecordingRetentionDays       int    `json:"recordingRetentionDays"`
	SMTPEnabled                  bool   `json:"smtpEnabled"`
	SMTPHost                     string `json:"smtpHost"`
	SMTPPort                     int    `json:"smtpPort"`
	SMTPUsername                 string `json:"smtpUsername"`
	SMTPFrom                     string `json:"smtpFrom"`
	SMTPTLSMode                  string `json:"smtpTLSMode"`
	SMTPPasswordConfigured       bool   `json:"smtpPasswordConfigured"`
	EmailVerificationRequired    bool   `json:"emailVerificationRequired"`
	LDAPEnabled                  bool   `json:"ldapEnabled"`
	LDAPMode                     string `json:"ldapMode"`
	LDAPServerURL                string `json:"ldapServerURL"`
	LDAPBaseDN                   string `json:"ldapBaseDN"`
	LDAPUsersDN                  string `json:"ldapUsersDN"`
	LDAPUserFilter               string `json:"ldapUserFilter"`
	LDAPLoginAttribute           string `json:"ldapLoginAttribute"`
	LDAPIDAttribute              string `json:"ldapIDAttribute"`
	LDAPEmailAttribute           string `json:"ldapEmailAttribute"`
	LDAPNameAttribute            string `json:"ldapNameAttribute"`
	LDAPGroupDN                  string `json:"ldapGroupDN"`
	LDAPGroupMembershipAttribute string `json:"ldapGroupMembershipAttribute"`
	LDAPNestedGroups             bool   `json:"ldapNestedGroups"`
	LDAPBindDN                   string `json:"ldapBindDN"`
	LDAPBindPasswordConfigured   bool   `json:"ldapBindPasswordConfigured"`
	LDAPCA                       string `json:"ldapCA"`
	LDAPSyncIntervalMinutes      int    `json:"ldapSyncIntervalMinutes"`
	LDAPTimeoutSeconds           int    `json:"ldapTimeoutSeconds"`
}

type Reader interface {
	// Snapshot возвращает действующие значения настроек приложения.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	Snapshot(context.Context) (Values, error)
}

// SMTPConfig is restricted to server-side delivery; the password cannot be JSON encoded.
type SMTPConfig struct {
	Enabled                       bool
	Host, Username, From, TLSMode string
	Port                          int
	Password                      string `json:"-"`
}

type State struct {
	Revision                   int64           `json:"-"`
	Overrides                  json.RawMessage `json:"-"`
	SMTPPasswordCiphertext     string          `json:"-"`
	LDAPBindPasswordCiphertext string          `json:"-"`
}

type SaveInput struct {
	ExpectedRevision           int64
	Overrides                  json.RawMessage
	SMTPPasswordCiphertext     string `json:"-"`
	LDAPBindPasswordCiphertext string `json:"-"`
	Fields                     []string
}

type Repository interface {
	// Load читает сохранённое состояние настроек из БД.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	Load(context.Context) (State, error)
	// Save сохраняет новую версию настроек вместе с событием аудита.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: новая конфигурация и ожидаемая версия настроек.
	//   - arg3: сведения об инициаторе и запросе для журнала аудита.
	Save(context.Context, SaveInput, admin.AuditInput) (State, error)
}

type Patch struct {
	Revision int64                      `json:"revision"`
	Changes  map[string]json.RawMessage `json:"changes"`
}
