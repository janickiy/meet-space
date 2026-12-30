// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/directory"
	"github.com/janickiy/meet-space/internal/domain/users"
	ldapinfra "github.com/janickiy/meet-space/internal/infrastructure/ldap"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	authusecase "github.com/janickiy/meet-space/internal/usecase/auth"
	directoryusecase "github.com/janickiy/meet-space/internal/usecase/directory"
)

type qrLDAPSettings struct{ cfg directory.Config }

// LDAP возвращает конфигурацию временного LDAP-каталога.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
func (s qrLDAPSettings) LDAP(context.Context) (directory.Config, error) { return s.cfg, nil }

// startQRDirectory запускает отдельный локальный slapd с временным корневым сертификатом, не
// затрагивая существующие аккаунты, настройки и базы LDAP.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func startQRDirectory(t *testing.T) (*ldap.Conn, directory.Config) {
	t.Helper()
	bin, schema := os.Getenv("MEETSPACE_QR_SLAPD"), os.Getenv("MEETSPACE_QR_LDAP_SCHEMA")
	if bin == "" || schema == "" {
		t.Skip("set MEETSPACE_QR_SLAPD and MEETSPACE_QR_LDAP_SCHEMA for a disposable OpenLDAP fixture")
	}
	if !filepath.IsAbs(bin) || filepath.Base(bin) != "slapd" || !filepath.IsAbs(schema) || strings.ContainsAny(schema, "\"\r\n") {
		t.Fatal("expected absolute slapd and schema paths")
	}
	dir := t.TempDir()

	// must останавливает тест при ошибке операции с каталогом LDAP.
	//
	// @Parameters:
	//   - err: Ошибка выполненной операции.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	must(err)
	pemCert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	must(err)
	must(os.WriteFile(filepath.Join(dir, "cert.pem"), pemCert, 0600))
	must(os.WriteFile(filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret}), 0600))
	must(os.Mkdir(filepath.Join(dir, "db"), 0700))
	const base = "dc=example,dc=test"
	const admin = "cn=fixture," + base
	password := uuid.NewString()
	conf := fmt.Sprintf(`include "%[1]s/core.schema"
include "%[1]s/cosine.schema"
include "%[1]s/inetorgperson.schema"
pidfile "%[2]s/slapd.pid"
argsfile "%[2]s/slapd.args"
TLSCertificateFile "%[2]s/cert.pem"
TLSCertificateKeyFile "%[2]s/key.pem"
database mdb
maxsize 10485760
suffix "%[3]s"
rootdn "%[4]s"
rootpw %[5]s
directory "%[2]s/db"
access to attrs=userPassword by anonymous auth by * none
access to * by users read by * none
overlay memberof
`, schema, dir, base, admin, password)
	must(os.WriteFile(filepath.Join(dir, "slapd.conf"), []byte(conf), 0600))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	url := "ldaps://" + listener.Addr().String()
	must(listener.Close())
	cmd := exec.Command(bin, "-f", filepath.Join(dir, "slapd.conf"), "-h", url, "-d", "0")
	cmd.Env = []string{"LDAPNOINIT=1", "HOME=" + dir}
	cmd.Dir = dir
	must(cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pemCert)
	var conn *ldap.Conn
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err = ldap.DialURL(url, ldap.DialWithDialer(&net.Dialer{Timeout: time.Second}), ldap.DialWithTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: "127.0.0.1"}))
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	must(err)
	t.Cleanup(func() { _ = conn.Close() })
	conn.SetTimeout(3 * time.Second)
	must(conn.Bind(admin, password))

	// add добавляет запись с заданными атрибутами в тестовый каталог LDAP.
	//
	// @Parameters:
	//   - dn: Полное имя записи в каталоге.
	//   - attrs: Имена атрибутов и их значения.
	add := func(dn string, attrs map[string][]string) {
		t.Helper()
		req := ldap.NewAddRequest(dn, nil)
		for k, vs := range attrs {
			req.Attribute(k, vs)
		}
		must(conn.Add(req))
	}
	const people = "ou=people," + base
	const group = "cn=members," + base
	add(base, map[string][]string{"objectClass": {"organization", "dcObject"}, "dc": {"example"}, "o": {"Example"}})
	add(people, map[string][]string{"objectClass": {"organizationalUnit"}, "ou": {"people"}})
	for _, uid := range []string{"reader", "alice", "bob"} {
		add("uid="+uid+","+people, map[string][]string{"objectClass": {"inetOrgPerson"}, "uid": {uid}, "cn": {uid}, "sn": {uid}, "mail": {uid + "@example.invalid"}, "userPassword": {"synthetic-" + uid}})
	}
	add(group, map[string][]string{"objectClass": {"groupOfNames"}, "cn": {"members"}, "member": {"uid=alice," + people, "uid=bob," + people}})
	return conn, directory.Config{
		Enabled: true, Mode: directory.ModeGeneric, ServerURL: url, CA: string(pemCert),
		BaseDN: base, UsersDN: people, BindDN: "uid=reader," + people, BindPassword: "synthetic-reader",
		GroupDN: group, GroupMembershipAttribute: "memberOf", UserFilter: "(objectClass=inetOrgPerson)",
		EmailAttribute: "mail", IDAttribute: "entryUUID", NameAttribute: "cn", LoginAttribute: "uid",
		TimeoutSeconds: 3, SyncIntervalMinutes: 60,
	}
}

// TestAuditQRLiveOpenLDAP проверяет отказ во входе после исключения пользователя из
// группы в тестовом OpenLDAP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditQRLiveOpenLDAP(t *testing.T) {
	db := auditDatabase(t)
	conn, cfg := startQRDirectory(t)
	ctx := t.Context()
	if err := db.Raw(`UPDATE platform_settings SET values=values||'{"ldapEnabled":true}' WHERE singleton RETURNING revision`).Row().Scan(&cfg.Revision); err != nil {
		t.Fatal(err)
	}
	provider := directoryusecase.New(qrLDAPSettings{cfg}, ldapinfra.NewClient(), NewDirectoryRepository(db), nil)
	tokens, err := security.NewTokenService("synthetic-audit-secret-32-bytes-long")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := authusecase.NewService(NewUserRepository(db), auditPasswords{}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithSessions(NewAuthSessionRepository(db)).WithLDAP(provider)
	credentials := users.LoginRequest{Email: "alice@example.invalid", Password: "synthetic-alice"}
	login, err := svc.Login(ctx, credentials)
	if err != nil {
		t.Fatal("LDAP login", err)
	}
	id, _, sid, _, err := svc.VerifyAuthorization(ctx, login.AccessToken)
	if err != nil || sid == "" || login.User.AuthSource != "ldap" {
		t.Fatal("LDAP authorization", err)
	}
	f := qrFixture{db: db, svc: svc, login: login, sid: sid, actor: newEncryptionDevice(t, db, id, nil)}
	c := f.approved(t)
	if preview, _, err := svc.ProveQR(ctx, qrOrigin, c.sign("preview"), false); err != nil || preview == nil || preview.UserID != id {
		t.Fatal("allowed preview", err)
	}
	update := ldap.NewModifyRequest(cfg.GroupDN, nil)
	update.Delete("member", []string{"uid=alice," + cfg.UsersDN})
	if err := conn.Modify(update); err != nil {
		t.Fatal(err)
	}
	// No synchronization job or local revocation intervenes. The live directory
	// check itself must reject the previously approved QR request.
	if _, result, err := svc.ProveQR(ctx, qrOrigin, c.sign("finish"), true); !errors.Is(err, apperrors.ErrForbidden) || result != nil {
		t.Fatal("removed group member could sign in", err)
	}
	if _, err := svc.Login(ctx, credentials); !errors.Is(err, apperrors.ErrUnauthorized) {
		t.Fatal("normal password login accepted removed member", err)
	}
	var count int64
	if err := db.Table("auth_sessions").Count(&count).Error; err != nil || count != 1 {
		t.Fatal("unexpected session created", err)
	}
	update = ldap.NewModifyRequest(cfg.GroupDN, nil)
	update.Add("member", []string{"uid=alice," + cfg.UsersDN})
	if err := conn.Modify(update); err != nil {
		t.Fatal(err)
	}
	c = f.approved(t)
	_, result, err := svc.ProveQR(ctx, qrOrigin, c.sign("finish"), true)
	if err != nil || result == nil || result.User.ID != id || result.User.AuthSource != "ldap" {
		t.Fatal("allowed finish", err)
	}
	target, _, newSID, _, err := svc.VerifyAuthorization(ctx, result.AccessToken)
	if err != nil || target != id || newSID == "" || newSID == sid {
		t.Fatal("unexpected QR session", err)
	}
}
