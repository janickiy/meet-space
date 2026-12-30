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
	"encoding/pem"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/janickiy/meet-space/internal/domain/admin"
	domain "github.com/janickiy/meet-space/internal/domain/settings"
)

// TestLDAPBindPasswordEncryptedAndWriteOnly проверяет шифрование пароля служебной учётной записи
// LDAP и его отсутствие в ответе.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestLDAPBindPasswordEncryptedAndWriteOnly(t *testing.T) {
	repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
	svc := NewService(repo, testDefaults(), "", testCipher(t))
	ctx := context.Background()
	patch := `{"revision":0,"changes":{"ldapEnabled":true,"ldapMode":"generic","ldapServerURL":"ldaps://ldap.example.test:636","ldapBaseDN":"dc=example,dc=test","ldapUsersDN":"ou=people,dc=example,dc=test","ldapUserFilter":"(objectClass=person)","ldapLoginAttribute":"uid","ldapIDAttribute":"entryUUID","ldapEmailAttribute":"mail","ldapNameAttribute":"cn","ldapGroupDN":"cn=members,ou=groups,dc=example,dc=test","ldapGroupMembershipAttribute":"memberOf","ldapBindDN":"uid=reader,ou=people,dc=example,dc=test","ldapBindPassword":"SyntheticLDAPSecret"}}`
	view, err := svc.Update(ctx, testPatch(t, patch), admin.AuditInput{})
	if err != nil {
		t.Fatal(err)
	}
	if repo.state.LDAPBindPasswordCiphertext == "" || strings.Contains(repo.state.LDAPBindPasswordCiphertext, "SyntheticLDAPSecret") || strings.Contains(string(repo.state.Overrides), "SyntheticLDAPSecret") {
		t.Fatal("LDAP bind password is not isolated in ciphertext")
	}
	encoded, _ := json.Marshal(view)
	if strings.Contains(string(encoded), "SyntheticLDAPSecret") || strings.Contains(string(encoded), repo.state.LDAPBindPasswordCiphertext) {
		t.Fatal("LDAP secret leaked in admin JSON")
	}
	for _, item := range view.Items {
		if item.Key == "ldapBindPassword" && (item.Value != nil || !item.Secret || !item.Configured) {
			t.Fatal("unsafe secret metadata")
		}
	}
	config, err := svc.LDAP(ctx)
	if err != nil || !config.Enabled || config.BindPassword != "SyntheticLDAPSecret" {
		t.Fatal("LDAP config decryption failed", err)
	}
	encoded, _ = json.Marshal(config)
	if strings.Contains(string(encoded), "SyntheticLDAPSecret") {
		t.Fatal("LDAP config JSON leaked bind password")
	}
	secret := repo.state.LDAPBindPasswordCiphertext
	if _, err := svc.Update(ctx, testPatch(t, `{"revision":1,"changes":{"ldapBindPassword":"","ldapTimeoutSeconds":20}}`), admin.AuditInput{}); err != nil {
		t.Fatal(err)
	}
	if repo.state.LDAPBindPasswordCiphertext != secret {
		t.Fatal("blank bind password erased or rotated secret")
	}
}

// TestLDAPCAStoresAndReturnsOnlyCertificates проверяет сохранение и выдачу только
// сертификатов в цепочке доверия LDAP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestLDAPCAStoresAndReturnsOnlyCertificates(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	certificate := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	extra := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("synthetic-non-key-marker")}))
	bundle, err := json.Marshal(certificate + extra + certificate)
	if err != nil {
		t.Fatal(err)
	}
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "existing"}[existing], func(t *testing.T) {
			ctx := context.Background()
			repo := &testRepository{state: domain.State{Overrides: json.RawMessage(`{}`)}}
			svc := NewService(repo, testDefaults(), "", nil)
			changes := map[string]json.RawMessage{"ldapCA": bundle}
			if existing {
				repo.state.Overrides, err = json.Marshal(changes)
				if err != nil {
					t.Fatal(err)
				}
				view, err := svc.Admin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				assertPublicCA(t, view, certificate+certificate)
				changes = map[string]json.RawMessage{"mediaMaxRooms": json.RawMessage("50")}
			}
			view, err := svc.Update(ctx, domain.Patch{Changes: changes}, admin.AuditInput{})
			if err != nil {
				t.Fatal(err)
			}
			assertPublicCA(t, view, certificate+certificate)

			var stored map[string]json.RawMessage
			if err := json.Unmarshal(repo.state.Overrides, &stored); err != nil {
				t.Fatal(err)
			}
			var saved string
			if err := json.Unmarshal(stored["ldapCA"], &saved); err != nil || saved != certificate+certificate {
				t.Fatal("stored CA must contain only the original certificate chain")
			}
		})
	}
}

// assertPublicCA сверяет общедоступное поле LDAP с исходной цепочкой сертификатов.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - view: Административное представление настроек.
//   - want: Ожидаемая цепочка сертификатов.
func assertPublicCA(t *testing.T, view admin.Settings, want string) {
	t.Helper()
	for _, item := range view.Items {
		if item.Key == "ldapCA" {
			if item.Value != want {
				t.Fatal("admin response must contain only the original certificate chain")
			}
			return
		}
	}
	t.Fatal("CA setting missing")
}
