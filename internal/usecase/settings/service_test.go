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
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/janickiy/meet-space/internal/domain/admin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	domain "github.com/janickiy/meet-space/internal/domain/settings"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
)

type testRepository struct {
	state  domain.State
	err    error
	saves  int
	fields []string
}

// Load возвращает тестовое состояние настроек и заданную ошибку.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (r *testRepository) Load(context.Context) (domain.State, error) { return r.state, r.err }

// Save проверяет версию, учитывает сохранение и обновляет тестовый снимок настроек.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - in: Данные изменения настроек.
//   - arg3: Событие аудита.
func (r *testRepository) Save(_ context.Context, in domain.SaveInput, _ admin.AuditInput) (domain.State, error) {
	if r.state.Revision != in.ExpectedRevision {
		return domain.State{}, apperrors.ErrConflict
	}
	r.saves++
	r.fields = in.Fields
	r.state = domain.State{Revision: r.state.Revision + 1, Overrides: in.Overrides, SMTPPasswordCiphertext: in.SMTPPasswordCiphertext, LDAPBindPasswordCiphertext: in.LDAPBindPasswordCiphertext}
	return r.state, nil
}

// testDefaults формирует исходные настройки платформы для тестов.
func testDefaults() domain.Values {
	return domain.Values{AttachmentMaxBytes: 10 << 20, MediaMaxPeers: 10, MediaMaxRooms: 100, RecordingRetentionDays: 7, SMTPPort: 465, SMTPTLSMode: "tls"}
}

// testCipher создаёт шифратор секретов интеграций с тестовым ключом.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func testCipher(t *testing.T) *security.ProviderTokens {
	t.Helper()
	cipher, err := security.NewProviderTokens(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32))))
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

// testPatch разбирает JSON изменения настроек и завершает тест при ошибке.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - raw: Исходный JSON изменений.
func testPatch(t *testing.T, raw string) domain.Patch {
	t.Helper()
	p, err := DecodePatch(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestSMTPEncryptedWriteOnlyAndBlankPreserves проверяет шифрование и сокрытие пароля SMTP, а также
// сохранение пароля при пустом вводе.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSMTPEncryptedWriteOnlyAndBlankPreserves(t *testing.T) {
	repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
	svc := NewService(repo, testDefaults(), "", testCipher(t), "https://meet.example.invalid")
	ctx := context.Background()
	view, err := svc.Update(ctx, testPatch(t, `{"revision":0,"changes":{"smtpEnabled":true,"smtpHost":"smtp.example.invalid","smtpUsername":"sender","smtpPassword":"PrivateSyntheticSMTPValue","smtpFrom":"MeetSpace <sender@example.invalid>"}}`), admin.AuditInput{})
	if err != nil {
		t.Fatal(err)
	}
	view, err = svc.Update(ctx, testPatch(t, `{"revision":1,"changes":{"emailVerificationRequired":true}}`), admin.AuditInput{})
	if err != nil {
		t.Fatal(err)
	}
	if view.Revision != 2 || repo.state.SMTPPasswordCiphertext == "" || strings.Contains(repo.state.SMTPPasswordCiphertext, "PrivateSyntheticSMTPValue") || strings.Contains(string(repo.state.Overrides), "smtpPassword") {
		t.Fatal("password not isolated in encrypted storage")
	}
	encoded, _ := json.Marshal(view)
	if strings.Contains(string(encoded), "PrivateSyntheticSMTPValue") || strings.Contains(string(encoded), repo.state.SMTPPasswordCiphertext) {
		t.Fatal("settings response leaked a secret")
	}
	passwordItemFound := false
	for _, item := range view.Items {
		if item.Key == "smtpPassword" {
			passwordItemFound = true
			if item.Value != nil || !item.Configured || !item.Secret {
				t.Fatal("unsafe password metadata")
			}
		}
	}
	if !passwordItemFound {
		t.Fatal("missing password metadata")
	}
	ciphertext := repo.state.SMTPPasswordCiphertext
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":2,"changes":{"smtpPassword":"","smtpUsername":"next-sender"}}`), admin.AuditInput{}); err != nil {
		t.Fatal(err)
	}
	if repo.state.SMTPPasswordCiphertext != ciphertext {
		t.Fatal("blank password erased or rewrote secret")
	}
	smtp, err := svc.SMTP(ctx)
	if err != nil || !smtp.Enabled || smtp.Password != "PrivateSyntheticSMTPValue" || smtp.Username != "next-sender" {
		t.Fatal("SMTP reader did not resolve current credentials", err)
	}
	encoded, _ = json.Marshal(smtp)
	if strings.Contains(string(encoded), "PrivateSyntheticSMTPValue") {
		t.Fatal("SMTP credentials JSON exposes password")
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":3,"changes":{"smtpEnabled":false}}`), admin.AuditInput{}); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("SMTP disabled while verification required", err)
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":3,"changes":{"smtpEnabled":false,"emailVerificationRequired":false}}`), admin.AuditInput{}); err != nil {
		t.Fatal(err)
	}
}

// TestSettingsRejectUnknownUnsafeAndConflictingInput проверяет отклонение неизвестных,
// небезопасных и противоречивых настроек.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSettingsRejectUnknownUnsafeAndConflictingInput(t *testing.T) {
	for _, raw := range []string{`{}`, `{"changes":{"mediaMaxPeers":20}}`, `{"revision":null,"changes":{"mediaMaxPeers":20}}`, `{"revision":0.5,"changes":{"mediaMaxPeers":20}}`, `{"revision":0,"changes":{}}`, `{"revision":0,"changes":{"mediaMaxPeers":20},"unexpected":true}`, `null`} {
		if _, err := DecodePatch(json.RawMessage(raw)); !errors.Is(err, apperrors.ErrInvalidInput) {
			t.Fatal("malformed patch accepted")
		}
	}
	for _, changes := range []string{`{"unknownKey":1}`, `{"revision":1}`, `{"smtpPasswordConfigured":true}`, `{"mediaMaxPeers":101}`, `{"mediaMaxRooms":10001}`, `{"attachmentMaxBytes":1023}`, `{"attachmentMaxBytes":104857601}`, `{"recordingRetentionDays":0}`, `{"smtpPort":0}`, `{"smtpPort":"465"}`, `{"smtpHost":"https://smtp.invalid"}`, `{"smtpTLSMode":"none"}`, `{"smtpFrom":"a@invalid,b@invalid"}`, `{"smtpEnabled":true}`, `{"emailVerificationRequired":true}`, `{"mediaMaxPeers":null}`, `{"mediaMaxPeers":1.2}`} {
		repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
		svc := NewService(repo, testDefaults(), "", testCipher(t), "https://meet.example.invalid")
		_, err := svc.Update(context.Background(), testPatch(t, `{"revision":0,"changes":`+changes+`}`), admin.AuditInput{})
		if !errors.Is(err, apperrors.ErrInvalidInput) || repo.saves != 0 {
			t.Fatal("unsafe settings saved", err)
		}
	}
	repo := &testRepository{state: domain.State{Revision: 2, Overrides: json.RawMessage(`{}`)}}
	svc := NewService(repo, testDefaults(), "", nil, "https://meet.example.invalid")
	if _, err := svc.Update(context.Background(), testPatch(t, `{"revision":1,"changes":{"mediaMaxPeers":20}}`), admin.AuditInput{}); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatal("stale revision accepted", err)
	}
	if _, err := svc.Update(context.Background(), testPatch(t, `{"revision":2,"changes":{"smtpPort":587}}`), admin.AuditInput{}); !errors.Is(err, apperrors.ErrInvalidInput) || !strings.Contains(err.Error(), "PROVIDER_TOKEN_ENCRYPTION_KEY") {
		t.Fatal("missing key has no actionable error")
	}
}

// TestSettingsRuntimeReadsDoNotDecryptOrMaskDBFailure проверяет чтение рабочих настроек без
// расшифровки секретов и без сокрытия сбоя базы.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSettingsRuntimeReadsDoNotDecryptOrMaskDBFailure(t *testing.T) {
	ctx := context.Background()
	repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{"emailVerificationRequired":true,"attachmentMaxBytes":2048}`), SMTPPasswordCiphertext: "opaque-ciphertext"}}
	svc := NewService(repo, testDefaults(), "", nil, "https://meet.example.invalid")
	values, err := svc.Snapshot(ctx)
	if err != nil || values.AttachmentMaxBytes != 2048 || !values.EmailVerificationRequired {
		t.Fatal("worker public snapshot incorrectly depended on SMTP credentials", err)
	}
	if _, err := svc.SMTP(ctx); !errors.Is(err, apperrors.ErrUnavailable) {
		t.Fatal("mail reader accepted incomplete configuration", err)
	}
	repo.err = context.DeadlineExceeded
	if _, err := svc.Snapshot(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("DB failure silently replaced by defaults", err)
	}
}

// TestSettingsPreserveExistingEnvironmentSMTPForLimits проверяет сохранение параметров SMTP из
// окружения при изменении лимитов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSettingsPreserveExistingEnvironmentSMTPForLimits(t *testing.T) {
	d := testDefaults()
	d.SMTPEnabled = true
	d.SMTPHost = "smtp.invalid"
	d.SMTPUsername = "sender"
	d.SMTPFrom = "sender@example.invalid"
	repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
	svc := NewService(repo, d, "PrivateEnvironmentSMTP", nil, "https://meet.example.invalid")
	if _, err := svc.Update(context.Background(), testPatch(t, `{"revision":0,"changes":{"mediaMaxPeers":20}}`), admin.AuditInput{}); err != nil {
		t.Fatal("unrelated limit edit required decryption key", err)
	}
	smtp, err := svc.SMTP(context.Background())
	if err != nil || smtp.Password != "PrivateEnvironmentSMTP" {
		t.Fatal("existing configured SMTP was lost", err)
	}
}

// TestSMTPWrongEncryptionKeyFailsClosedAndReplacementRecovers проверяет отказ при неверном ключе
// шифрования пароля SMTP и восстановление после замены.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSMTPWrongEncryptionKeyFailsClosedAndReplacementRecovers(t *testing.T) {
	repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
	svc := NewService(repo, testDefaults(), "", testCipher(t), "https://meet.example.invalid")
	if _, err := svc.Update(context.Background(), testPatch(t, `{"revision":0,"changes":{"smtpEnabled":true,"smtpHost":"smtp.invalid","smtpUsername":"sender","smtpPassword":"PreviousSyntheticSecret","smtpFrom":"sender@example.invalid"}}`), admin.AuditInput{}); err != nil {
		t.Fatal(err)
	}
	rotated, err := security.NewProviderTokens(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32))))
	if err != nil {
		t.Fatal(err)
	}
	svc = NewService(repo, testDefaults(), "", rotated, "https://meet.example.invalid")
	if _, err := svc.Snapshot(context.Background()); err != nil {
		t.Fatal("public snapshot decrypted credential", err)
	}
	if _, err := svc.SMTP(context.Background()); !errors.Is(err, apperrors.ErrUnavailable) {
		t.Fatal("wrong key did not stop delivery", err)
	}
	if _, err := svc.Update(context.Background(), testPatch(t, `{"revision":1,"changes":{"smtpHost":"new-smtp.invalid"}}`), admin.AuditInput{}); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("unusable encrypted credential enabled", err)
	}
	if _, err := svc.Update(context.Background(), testPatch(t, `{"revision":1,"changes":{"smtpPassword":"ReplacementSyntheticSecret"}}`), admin.AuditInput{}); err != nil {
		t.Fatal("password replacement could not recover key change", err)
	}
	smtp, err := svc.SMTP(context.Background())
	if err != nil || smtp.Password != "ReplacementSyntheticSecret" {
		t.Fatal("replacement secret not usable", err)
	}
}

// TestEmailVerificationNeedsEncryptionKeyWithEnvironmentSMTP проверяет обязательность ключа
// шифрования для подтверждения почты при настройке SMTP через окружение.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEmailVerificationNeedsEncryptionKeyWithEnvironmentSMTP(t *testing.T) {
	d := testDefaults()
	d.SMTPEnabled = true
	d.SMTPHost = "smtp.invalid"
	d.SMTPUsername = "sender"
	d.SMTPFrom = "sender@example.invalid"
	repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
	svc := NewService(repo, d, "SyntheticEnvironmentCredential", nil, "https://meet.example.invalid")
	_, err := svc.Update(context.Background(), testPatch(t, `{"revision":0,"changes":{"emailVerificationRequired":true}}`), admin.AuditInput{})
	if !errors.Is(err, apperrors.ErrInvalidInput) || !strings.Contains(err.Error(), "PROVIDER_TOKEN_ENCRYPTION_KEY") || repo.saves != 0 {
		t.Fatal("email verification enabled without token encryption key")
	}
}

// TestEmailVerificationPolicyRequiresPreviouslySavedSMTP проверяет требование заранее сохранённых
// настроек SMTP для включения подтверждения почты.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEmailVerificationPolicyRequiresPreviouslySavedSMTP(t *testing.T) {
	ctx := context.Background()
	repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
	svc := NewService(repo, testDefaults(), "", testCipher(t), "https://meet.example.invalid")
	for _, patch := range []string{
		`{"revision":0,"changes":{"emailVerificationRequired":true}}`,
		`{"revision":0,"changes":{"emailVerificationRequired":false}}`,
		`{"revision":0,"changes":{"smtpEnabled":true,"smtpHost":"smtp.invalid","smtpUsername":"sender","smtpPassword":"SyntheticCredential","smtpFrom":"sender@example.invalid","emailVerificationRequired":true}}`,
	} {
		if _, err := svc.Update(ctx, testPatch(t, patch), admin.AuditInput{}); !errors.Is(err, apperrors.ErrInvalidInput) || repo.saves != 0 {
			t.Fatal("verification edited without saved SMTP", err)
		}
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":0,"changes":{"smtpEnabled":true,"smtpHost":"smtp.invalid","smtpUsername":"sender","smtpPassword":"SyntheticCredential","smtpFrom":"sender@example.invalid"}}`), admin.AuditInput{}); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Admin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range view.Items {
		if item.Key == "emailVerificationRequired" {
			found = true
			if item.Group != "general" || !item.Editable {
				t.Fatal("verification not editable in General")
			}
		}
	}
	if !found {
		t.Fatal("verification policy missing")
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":1,"changes":{"emailVerificationRequired":true}}`), admin.AuditInput{}); err != nil {
		t.Fatal("saved SMTP did not unlock verification", err)
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":2,"changes":{"smtpEnabled":false}}`), admin.AuditInput{}); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("SMTP disabled with required verification", err)
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":2,"changes":{"emailVerificationRequired":false}}`), admin.AuditInput{}); err != nil {
		t.Fatal("verification could not be disabled with saved SMTP", err)
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":3,"changes":{"smtpEnabled":false}}`), admin.AuditInput{}); err != nil {
		t.Fatal("SMTP could not be disabled after verification", err)
	}
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":4,"changes":{"mediaMaxPeers":20}}`), admin.AuditInput{}); err != nil {
		t.Fatal("unrelated edit was blocked by absent SMTP", err)
	}
}

// TestEmailVerificationPolicyRejectsUnusableSavedSMTPPassword проверяет отказ от подтверждения
// почты при непригодном сохранённом пароле SMTP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestEmailVerificationPolicyRejectsUnusableSavedSMTPPassword(t *testing.T) {
	d := testDefaults()
	d.SMTPEnabled = true
	d.SMTPHost = "smtp.invalid"
	d.SMTPUsername = "sender"
	d.SMTPFrom = "sender@example.invalid"
	for _, cipher := range []Cipher{nil, testCipher(t)} {
		repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{"emailVerificationRequired":true}`), SMTPPasswordCiphertext: "unusable-ciphertext"}}
		svc := NewService(repo, d, "", cipher, "https://meet.example.invalid")
		if _, err := svc.Update(context.Background(), testPatch(t, `{"revision":0,"changes":{"emailVerificationRequired":false}}`), admin.AuditInput{}); !errors.Is(err, apperrors.ErrInvalidInput) || repo.saves != 0 {
			t.Fatal("verification policy edited with unusable saved credentials", err)
		}
	}
}

// TestSMTPActivationRequiresUsablePublicOrigin проверяет требование корректного
// публичного адреса при активации SMTP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSMTPActivationRequiresUsablePublicOrigin(t *testing.T) {
	for _, origin := range []string{"", "https://", "https://user:password@example.invalid", "https://example.invalid/app", "https://example.invalid?token=private"} {
		repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
		svc := NewService(repo, testDefaults(), "", testCipher(t), origin)
		_, err := svc.Update(context.Background(), testPatch(t, `{"revision":0,"changes":{"smtpEnabled":true,"smtpHost":"smtp.example.invalid","smtpUsername":"sender","smtpPassword":"SyntheticCredential","smtpFrom":"sender@example.invalid"}}`), admin.AuditInput{})
		if !errors.Is(err, apperrors.ErrInvalidInput) || repo.saves != 0 {
			t.Fatal("email enabled without public origin")
		}
	}
}

// TestIntegrationCredentialsStayWithConfiguredServer проверяет запрос новых учётных данных
// при смене сервера интеграции.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestIntegrationCredentialsStayWithConfiguredServer(t *testing.T) {
	for _, tc := range []struct {
		name, passwordKey, configure, move string
	}{
		{"smtp-host", "smtpPassword", `{"smtpHost":"mail-one.example.test","smtpPassword":"first-fixture"}`, `{"smtpHost":"mail-two.example.test"}`},
		{"smtp-port", "smtpPassword", `{"smtpHost":"mail-one.example.test","smtpPassword":"first-fixture"}`, `{"smtpPort":587}`},
		{"ldap-url", "ldapBindPassword", `{"ldapServerURL":"ldaps://directory-one.example.test","ldapBindPassword":"first-fixture"}`, `{"ldapServerURL":"ldaps://directory-two.example.test"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
			svc := NewService(repo, testDefaults(), "", testCipher(t))

			// errUpdate пытается обновить настройки и возвращает ошибку сервиса.
			//
			// @Parameters:
			//   - revision: Версия настроек, на которой основаны изменения.
			//   - changes: Изменяемые поля и их значения в формате JSON.
			errUpdate := func(revision int64, changes map[string]json.RawMessage) error {
				_, err := svc.Update(ctx, domain.Patch{Revision: revision, Changes: changes}, admin.AuditInput{})
				return err
			}
			var configure, move map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tc.configure), &configure); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.move), &move); err != nil {
				t.Fatal(err)
			}
			if err := errUpdate(0, configure); err != nil {
				t.Fatal(err)
			}
			for _, blank := range []bool{false, true} {
				if blank {
					move[tc.passwordKey] = json.RawMessage(`""`)
				}
				if err := errUpdate(1, move); !errors.Is(err, apperrors.ErrInvalidInput) || repo.saves != 1 {
					t.Fatal("address change must require an explicit credential before saving")
				}
			}
			move[tc.passwordKey] = json.RawMessage(`"second-fixture"`)
			if err := errUpdate(1, move); err != nil || repo.saves != 2 {
				t.Fatal("explicit credential for new server was rejected", err)
			}
		})
	}
}
