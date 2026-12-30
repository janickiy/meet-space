// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/personal"
)

// signedSync подписывает запись синхронизации ключом, выбранным по виду данных.
//
// @Parameters:
//   - d: Тестовое устройство отправителя.
//   - kind: Вид синхронизируемых данных.
//   - id: Идентификатор записи.
//   - revision: Версия записи.
//   - payload: Содержимое записи.
func signedSync(d testEncryptionDevice, kind personal.SyncKind, id string, revision int64, payload string) personal.SyncWrite {
	key := d.root
	if kind == personal.SyncPair || kind == personal.SyncTransfer {
		key = d.signer
	}
	data := base64.StdEncoding.EncodeToString([]byte(payload))
	transcript := fmt.Sprintf("meetspace/sync/v1\n%s\n%s\n%s\n%s\n%d\n%s", d.account, kind, id, d.deviceID, revision, data)
	return personal.SyncWrite{
		SyncProof: personal.SyncProof{DeviceID: d.deviceID, Revision: revision, Signature: ed25519.Sign(key, []byte(transcript))},
		Data:      data,
	}
}

// TestAuditE2EESyncPair проверяет подпись и однократное получение данных
// привязки устройства владельцем.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EESyncPair(t *testing.T) {
	db := auditDatabase(t)
	repo, ctx := NewPersonalRepository(db), context.Background()
	owner, other := reactionAccount(t, db), reactionAccount(t, db)
	d := newEncryptionDevice(t, db, owner, nil)
	const pair = personal.SyncPair
	id := uuid.NewString()
	req := signedSync(d, pair, id, 1, "encrypted reply")
	wrong := d
	wrong.signer = d.root
	if err := repo.PutEncryptionSync(ctx, owner, pair, id, signedSync(wrong, pair, id, 1, "root only")); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("pair accepted without active device signature: %v", err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, pair, id, req); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ListEncryptionSync(ctx, owner, pair); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatalf("pair IDs enumerable: %v", err)
	}
	if _, err := repo.EncryptionSync(ctx, other, pair, id); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("foreign pair visible: %v", err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, pair, id, signedSync(d, pair, id, 2, "replacement")); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("pair updated: %v", err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			item, err := repo.EncryptionSync(ctx, owner, pair, id)
			if err == nil && (string(item.Data) != "encrypted reply" || !bytes.Equal(item.Signature, req.Signature)) {
				err = errors.New("wrong pairing data")
			}
			results <- err
		}()
	}
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, apperrors.ErrNotFound) || b == nil && errors.Is(a, apperrors.ErrNotFound)) {
		t.Fatalf("expected one successful pairing read, got %v and %v", a, b)
	}
	if err := repo.PutEncryptionSync(ctx, owner, pair, id, req); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("pair replayed: %v", err)
	}
	for i := 0; i < 9; i++ {
		id = uuid.NewString()
		err := repo.PutEncryptionSync(ctx, owner, pair, id, signedSync(d, pair, id, 1, "reply"))
		if (i < 8 && err != nil) || (i == 8 && !errors.Is(err, apperrors.ErrConflict)) {
			t.Fatalf("invalid pair quota at insert %d: %v", i, err)
		}
	}
	if err := db.Exec(`UPDATE e2ee_sync SET updated_at=now()-interval '6 minutes' WHERE user_id=? AND kind='pair'`, owner).Error; err != nil {
		t.Fatal(err)
	}
	var expiredID string
	if err := db.Raw("SELECT id FROM e2ee_sync WHERE data IS NOT NULL LIMIT 1").Row().Scan(&expiredID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.EncryptionSync(ctx, owner, pair, expiredID); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("expired pairing visible: %v", err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, pair, id, signedSync(d, pair, id, 1, "new")); err != nil {
		t.Fatal(err)
	}
	revoke := ed25519.Sign(d.root, []byte("meetspace/revoke/v1\n"+owner+"\n"+d.deviceID))
	if err := repo.RevokeEncryptionDevice(ctx, owner, d.deviceID, revoke); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.EncryptionSync(ctx, owner, pair, id); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("revoked pairing visible: %v", err)
	}
	var count int64
	if err := db.Table("e2ee_sync").Where("data IS NOT NULL OR signature IS NOT NULL").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("retained expired, consumed or revoked replies: %v %d", err, count)
	}
}

// TestAuditE2EESyncBackup проверяет подпись резервной копии и изоляцию
// архивов разных пользователей.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EESyncBackup(t *testing.T) {
	db := auditDatabase(t)
	repo, ctx := NewPersonalRepository(db), context.Background()
	owner, other := reactionAccount(t, db), reactionAccount(t, db)
	author := newEncryptionDevice(t, db, owner, nil)
	peer := newEncryptionDevice(t, db, owner, author.root)
	newEncryptionDevice(t, db, other, nil)
	const backup = personal.SyncBackup
	id := uuid.NewString()
	req := signedSync(author, backup, id, 1, "ciphertext")
	wrong := author
	wrong.root = author.signer
	if err := repo.PutEncryptionSync(ctx, owner, backup, id, signedSync(wrong, backup, id, 1, "device only")); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("backup accepted without root signature: %v", err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, personal.SyncChunk, id, req); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("backup replayed as chunk: %v", err)
	}
	if err := repo.PutEncryptionSync(ctx, other, backup, id, req); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("cross-user write: %v", err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, backup, id, req); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.EncryptionSync(ctx, other, backup, id); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("foreign backup visible: %v", err)
	}
	if items, err := repo.ListEncryptionSync(ctx, other, backup); err != nil || len(items) != 0 {
		t.Fatalf("foreign metadata visible: %v", err)
	}
	items, err := repo.ListEncryptionSync(ctx, owner, backup)
	if err != nil || len(items) != 1 || items[0].ID != id || items[0].DeviceID != author.deviceID ||
		items[0].Data != nil || items[0].Signature != nil || items[0].Revision != 1 || items[0].UpdatedAt.IsZero() {
		t.Fatalf("incorrect metadata: %v %+v", err, items)
	}
	for _, rejected := range []personal.SyncWrite{req, signedSync(peer, backup, id, 2, "other device"), signedSync(author, backup, id, 3, "skipped revision")} {
		if err := repo.PutEncryptionSync(ctx, owner, backup, id, rejected); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("accepted conflicting update: %v", err)
		}
	}
	next := signedSync(author, backup, id, 2, "updated")
	if err := repo.PutEncryptionSync(ctx, owner, backup, id, next); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteEncryptionSync(ctx, owner, backup, id, next.SyncProof); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("PUT signature authorized deletion: %v", err)
	}
	if err := repo.DeleteEncryptionSync(ctx, owner, backup, id, signedSync(author, backup, id, 1, "").SyncProof); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("stale revision authorized deletion: %v", err)
	}
	revoke := ed25519.Sign(author.root, []byte("meetspace/revoke/v1\n"+owner+"\n"+author.deviceID))
	if err := repo.RevokeEncryptionDevice(ctx, owner, author.deviceID, revoke); err != nil {
		t.Fatal(err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, backup, id, signedSync(author, backup, id, 3, "revoked")); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("revoked device wrote data: %v", err)
	}
	item, err := repo.EncryptionSync(ctx, owner, backup, id)
	if err != nil || item.Revision != 2 || string(item.Data) != "updated" || !bytes.Equal(item.Signature, next.Signature) {
		t.Fatalf("root-signed backup lost after revocation: %v", err)
	}
	if err := repo.DeleteEncryptionSync(ctx, owner, backup, id, signedSync(peer, backup, id, 2, "").SyncProof); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.EncryptionSync(ctx, owner, backup, id); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("deleted backup visible: %v", err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, backup, id, signedSync(peer, backup, id, 1, "replay")); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("deleted ID reused: %v", err)
	}
}

// TestAuditE2EESyncQuotasAndErasure проверяет квоты синхронизации, запрет перезаписи
// фрагментов и очистку данных.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EESyncQuotasAndErasure(t *testing.T) {
	db := auditDatabase(t)
	repo, ctx := NewPersonalRepository(db), context.Background()
	owner, other := reactionAccount(t, db), reactionAccount(t, db)
	d := newEncryptionDevice(t, db, owner, nil)
	if _, _, err := repo.GetOrCreate(ctx, owner, other); err != nil {
		t.Fatal(err)
	}
	const recovery = personal.SyncRecovery
	for i := 0; i < 5; i++ {
		id := uuid.NewString()
		if err := repo.PutEncryptionSync(ctx, owner, recovery, id, signedSync(d, recovery, id, 1, "credential")); err != nil {
			t.Fatal(err)
		}
		if err := repo.PutEncryptionSync(ctx, owner, recovery, id, signedSync(d, recovery, id, 2, "update")); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("recovery updated: %v", err)
		}
	}
	id := uuid.NewString()
	if err := repo.PutEncryptionSync(ctx, owner, recovery, id, signedSync(d, recovery, id, 1, "new")); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("recovery quota not enforced: %v", err)
	}
	// Seed a full account using compressible synthetic data. An existing
	// signed manifest must never point to a rewritten chunk.
	if err := db.Exec(`INSERT INTO e2ee_sync(user_id,kind,id,device_id,revision,data,signature)
		SELECT ?,'chunk',gen_random_uuid(),?,1,repeat('a',655360)::bytea,repeat('s',64)::bytea
		FROM generate_series(1,64)`, owner, d.deviceID).Error; err != nil {
		t.Fatal(err)
	}
	const chunk = personal.SyncChunk
	req := signedSync(d, chunk, id, 1, "new")
	if err := repo.PutEncryptionSync(ctx, owner, chunk, id, req); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("chunk quota not enforced: %v", err)
	}
	items, err := repo.ListEncryptionSync(ctx, owner, chunk)
	if err != nil || len(items) != 64 {
		t.Fatalf("unexpected chunk list: %v %d", err, len(items))
	}
	first := items[0].ID
	if err := repo.PutEncryptionSync(ctx, owner, chunk, first, signedSync(d, chunk, first, 2, "smaller")); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("existing chunk overwritten: %v", err)
	}
	if err := repo.DeleteEncryptionSync(ctx, owner, chunk, first, signedSync(d, chunk, first, 1, "").SyncProof); err != nil {
		t.Fatal(err)
	}
	if err := repo.PutEncryptionSync(ctx, owner, chunk, id, req); err != nil {
		t.Fatal(err)
	}
	if err := NewUserRepository(db).DeleteAccount(ctx, owner, "synthetic-not-a-login-hash", 0); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Table("e2ee_sync").Where("user_id=?", owner).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("deleted account left encrypted data: %v %d", err, count)
	}
}

// TestAuditE2EESyncTransfer проверяет приватность, получение и удаление передаваемой
// между устройствами истории.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EESyncTransfer(t *testing.T) {
	db := auditDatabase(t)
	repo, ctx := NewPersonalRepository(db), context.Background()
	owner, other := reactionAccount(t, db), reactionAccount(t, db)
	sender := newEncryptionDevice(t, db, owner, nil)
	target := newEncryptionDevice(t, db, owner, sender.root)
	const kind = personal.SyncTransfer
	if kind.RecordLimit() != 128 || personal.MaxSyncTransferTotal != 64<<20 {
		t.Fatal("incorrect transfer quota")
	}

	// put сохраняет подписанную копию зашифрованной истории и возвращает её идентификатор.
	put := func() string {
		t.Helper()
		id := uuid.NewString()
		if err := repo.PutEncryptionSync(ctx, owner, kind, id, signedSync(sender, kind, id, 1, "encrypted history")); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// checkErased проверяет, что после удаления истории в базе осталась запись без данных и
	// подписи.
	//
	// @Parameters:
	//   - id: Идентификатор удалённой копии.
	checkErased := func(id string) {
		t.Helper()
		var erased bool
		if err := db.Raw("SELECT data IS NULL AND signature IS NULL FROM e2ee_sync WHERE id=?", id).Row().Scan(&erased); err != nil || !erased {
			t.Fatal("encrypted history not erased or tombstone missing")
		}
	}
	id := put()
	if _, err := repo.ListEncryptionSync(ctx, owner, kind); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal("transfer IDs enumerable")
	}
	if _, err := repo.EncryptionSync(ctx, other, kind, id); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatal("another user obtained history")
	}
	for range 2 {
		item, err := repo.EncryptionSync(ctx, owner, kind, id)
		if err != nil || item.DeviceID != sender.deviceID || string(item.Data) != "encrypted history" {
			t.Fatalf("cannot retry interrupted transfer: %v", err)
		}
	}
	wrong := target
	wrong.signer = target.root
	if err := repo.DeleteEncryptionSync(ctx, owner, kind, id, signedSync(wrong, kind, id, 1, "").SyncProof); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatal("deletion without enrolled device key")
	}
	if err := repo.DeleteEncryptionSync(ctx, owner, kind, id, signedSync(target, kind, id, 1, "").SyncProof); err != nil {
		t.Fatal(err)
	}
	checkErased(id)
	if err := repo.PutEncryptionSync(ctx, owner, kind, id, signedSync(sender, kind, id, 1, "encrypted history")); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatal("transfer replayed")
	}
	expired := put()
	if err := db.Exec("UPDATE e2ee_sync SET updated_at=now()-interval '16 minutes' WHERE id=?", expired).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.EncryptionSync(ctx, owner, kind, expired); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatal("expired transfer visible")
	}
	stale := put()
	checkErased(expired)
	if err := db.Exec("UPDATE e2ee_sync SET updated_at=now()-interval '16 minutes' WHERE id=?", stale).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.PruneExpiredEncryptionSync(ctx); err != nil {
		t.Fatal(err)
	}
	checkErased(stale)
	revoked := put()
	revoke := ed25519.Sign(sender.root, []byte("meetspace/revoke/v1\n"+owner+"\n"+sender.deviceID))
	if err := repo.RevokeEncryptionDevice(ctx, owner, sender.deviceID, revoke); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.EncryptionSync(ctx, owner, kind, revoked); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatal("transfer from revoked device visible")
	}
	checkErased(revoked)
}

// TestAuditE2EESyncTransferQuota проверяет отдельные ограничения числа и объёма переносов истории.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditE2EESyncTransferQuota(t *testing.T) {
	db := auditDatabase(t)
	repo, ctx := NewPersonalRepository(db), context.Background()
	owner := reactionAccount(t, db)
	d := newEncryptionDevice(t, db, owner, nil)
	// Highly compressible synthetic rows keep the test cheap while exercising
	// the same aggregate octet_length check as real encrypted chunks.
	if err := db.Exec(`INSERT INTO e2ee_sync(user_id,kind,id,device_id,revision,data,signature)
		SELECT ?, 'transfer', gen_random_uuid(), ?, 1, decode(repeat('00',524288),'hex'),decode(repeat('00',64),'hex')
		FROM generate_series(1,128)`, owner, d.deviceID).Error; err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()

	// put сохраняет подписанные данные синхронизации и возвращает ошибку репозитория.
	//
	// @Parameters:
	//   - kind: Вид данных синхронизации.
	//   - content: Содержимое тестового пакета.
	put := func(kind personal.SyncKind, content string) error {
		return repo.PutEncryptionSync(ctx, owner, kind, id, signedSync(d, kind, id, 1, content))
	}
	if err := put(personal.SyncTransfer, "one"); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatal("ID limit bypassed")
	}
	if err := db.Exec(`UPDATE e2ee_sync SET data=NULL,signature=NULL WHERE id=(SELECT id FROM e2ee_sync WHERE kind='transfer' LIMIT 1)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := put(personal.SyncTransfer, string(make([]byte, 524289))); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatal("byte limit bypassed")
	}
	if err := put(personal.SyncTransfer, string(make([]byte, 524288))); err != nil {
		t.Fatal(err)
	}
	if err := put(personal.SyncChunk, "independent backup"); err != nil {
		t.Fatal("transfer quota affected backup", err)
	}
}
