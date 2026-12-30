// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package ldap

import (
	"errors"
	"strings"
	"testing"

	ldap "github.com/go-ldap/ldap/v3"
	"github.com/janickiy/meet-space/internal/domain/directory"
)

// TestQRServiceBindChecksLiveMembershipAndAccount проверяет актуальность членства и состояния
// аккаунта при входе по QR-коду через служебную привязку LDAP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestQRServiceBindChecksLiveMembershipAndAccount(t *testing.T) {
	cfg := directory.Config{Mode: directory.ModeAD, UserFilter: "(objectClass=user)", LoginAttribute: "uid", EmailAttribute: "mail", IDAttribute: "employeeNumber", NameAttribute: "cn", UsersDN: "ou=people,dc=example,dc=test", GroupMembershipAttribute: "memberOf", GroupDN: "cn=allowed,dc=example,dc=test", BindDN: "cn=service,dc=example,dc=test", NestedGroups: true}

	// makeEntry создаёт запись LDAP с заданными флагами и сроком действия учётной записи.
	//
	// @Parameters:
	//   - control: Значение атрибута userAccountControl.
	//   - expires: Значение атрибута accountExpires.
	makeEntry := func(control, expires string) *ldap.Entry {
		return ldap.NewEntry("uid=employee,ou=people,dc=example,dc=test", map[string][]string{
			"employeeNumber": {"stable-id"}, "uid": {"employee"}, "mail": {"employee@example.test"}, "cn": {"Employee"},
			"userAccountControl": {control}, "accountExpires": {expires},
		})
	}
	good := makeEntry("512", "0")
	for _, test := range []struct {
		name    string
		entries []*ldap.Entry
		want    error
	}{
		{"allowed", []*ldap.Entry{good}, nil},
		{"no matching member", nil, directory.ErrInvalidCredentials},
		{"ambiguous", []*ldap.Entry{good, good}, directory.ErrIncompleteScan},
		{"disabled", []*ldap.Entry{makeEntry("514", "0")}, directory.ErrNotAllowed},
		{"expired", []*ldap.Entry{makeEntry("512", "1")}, directory.ErrNotAllowed},
	} {
		t.Run(test.name, func(t *testing.T) {
			conn := &emailConnectionProbe{results: []*ldap.SearchResult{{Entries: test.entries}}}
			entry, _, err := lookupIdentity(conn, cfg, cfg.EmailAttribute, "employee@example.test", true)
			if !errors.Is(err, test.want) || len(conn.binds) != 1 || conn.binds[0] != cfg.BindDN || len(conn.requests) != 1 {
				t.Fatalf("invalid service lookup: %v", err)
			}
			if !strings.Contains(conn.requests[0].Filter, "(memberOf:1.2.840.113556.1.4.1941:=cn=allowed,dc=example,dc=test)") || !strings.Contains(conn.requests[0].Filter, "(mail=employee@example.test)") {
				t.Fatal("missing LDAP membership or email condition")
			}
			if err == nil && entry.ExternalID != "stable-id" {
				t.Fatal("missing immutable ID")
			}
		})
	}
}
