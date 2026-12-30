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
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/media"
	"gorm.io/gorm"
)

// mediaTestExec выполняет SQL подготовки медиаданных и завершает тест при ошибке.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - db: Подключение к тестовой базе PostgreSQL.
//   - query: Текст SQL-запроса.
//   - args: Аргументы подстановки.
func mediaTestExec(t *testing.T, db *gorm.DB, query string, args ...any) {
	t.Helper()
	if err := db.Exec(query, args...).Error; err != nil {
		t.Fatal(err)
	}
}

// protectedMeeting создаёт защищённую встречу с тестовыми устройствами организатора и участника.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - db: Подключение к тестовой базе PostgreSQL.
func protectedMeeting(t *testing.T, db *gorm.DB) (string, testEncryptionDevice, testEncryptionDevice) {
	t.Helper()
	owner := newEncryptionDevice(t, db, reactionAccount(t, db), nil)
	peer := newEncryptionDevice(t, db, reactionAccount(t, db), nil)
	id := uuid.NewString()
	mediaTestExec(t, db, `INSERT INTO conferences(id,owner_id,title,invite_code,status,started_at,media_e2ee)
        VALUES(?,?,'Protected',?,'active',now(),true)`, id, owner.account, uuid.NewString()[:32])
	mediaTestExec(t, db, `INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,joined_at)
        VALUES(gen_random_uuid(),?,?,'Host','owner','joined',now()),
              (gen_random_uuid(),?,?,'Peer','participant','joined',now())`, id, owner.account, id, peer.account)
	return id, owner, peer
}

// signedMediaPeer подписывает запрос регистрации медиаподключения для заданной комнаты.
//
// @Parameters:
//   - room: Идентификатор комнаты.
func (d testEncryptionDevice) signedMediaPeer(room string) media.PeerRegistration {
	req := media.PeerRegistration{PeerID: uuid.NewString(), DeviceID: d.deviceID, Ephemeral: []byte(uuid.NewString())}
	req.Signature = ed25519.Sign(d.signer, []byte(strings.Join([]string{"meetspace/media-peer/v1", room, d.account, d.deviceID, req.PeerID, base64.StdEncoding.EncodeToString(req.Ephemeral)}, "\n")))
	return req
}

// signedMediaEnvelope формирует подписанный конверт для получателя ключа медиа.
//
// @Parameters:
//   - room: Идентификатор комнаты.
//   - peer: Идентификатор медиаподключения получателя.
//   - version: Версия состава медиаподключений.
func (d testEncryptionDevice) signedMediaEnvelope(room, peer, version string) media.Envelope {
	data := []byte(uuid.NewString())
	msg := strings.Join([]string{"meetspace/media-envelope/v1", room, d.account, d.deviceID, peer, version, base64.StdEncoding.EncodeToString(data)}, "\n")
	return media.Envelope{PeerID: peer, Version: version, Data: data, Signature: ed25519.Sign(d.signer, []byte(msg))}
}

// TestAuditMediaDirectory проверяет права на чтение каталога медиаподключений
// и выдачу ключей участникам.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMediaDirectory(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	room, a, b := protectedMeeting(t, db)
	repo := NewConferenceRepository(db)
	if _, err := repo.MediaEncryption(ctx, reactionAccount(t, db), room); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("outsider: %v", err)
	}
	pa, pb := a.signedMediaPeer(room), b.signedMediaPeer(room)
	if err := repo.RegisterMediaPeer(ctx, b.account, room, pa); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("impersonation: %v", err)
	}
	if err := repo.RegisterMediaPeer(ctx, a.account, room, pa); err != nil {
		t.Fatal(err)
	}
	one, err := repo.MediaEncryption(ctx, a.account, room)
	if err != nil || !one.Enabled || len(one.Roster) != 1 || one.Envelopes == nil || one.Roster[0].DeviceID != a.deviceID {
		t.Fatalf("roster: %+v %v", one, err)
	}
	if err := repo.RegisterMediaPeer(ctx, b.account, room, pb); err != nil {
		t.Fatal(err)
	}
	both, err := repo.MediaEncryption(ctx, b.account, room)
	if err != nil || len(both.Roster) != 2 || both.Version == one.Version {
		t.Fatalf("join: %+v %v", both, err)
	}
	leader, other := a, b
	if both.Roster[0].UserID == b.account {
		leader, other = b, a
	}
	if err := repo.PublishMediaEnvelope(ctx, other.account, room, other.signedMediaEnvelope(room, both.Roster[1].PeerID, both.Version)); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("non-leader: %v", err)
	}
	env := leader.signedMediaEnvelope(room, both.Roster[0].PeerID, both.Version)
	for range 2 {
		if err := repo.PublishMediaEnvelope(ctx, leader.account, room, env); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.PublishMediaEnvelope(ctx, leader.account, room, leader.signedMediaEnvelope(room, env.PeerID, both.Version)); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("overwrite: %v", err)
	}
	if err := repo.RegisterMediaPeer(ctx, a.account, room, pa); err != nil {
		t.Fatal(err)
	}
	next, err := repo.MediaEncryption(ctx, b.account, room)
	if err != nil || len(next.Envelopes) != 1 || next.Version != both.Version || !bytes.Equal(next.Envelopes[0].Data, env.Data) {
		t.Fatalf("heartbeat: %+v %v", next, err)
	}
	leave := ed25519.Sign(b.signer, []byte(strings.Join([]string{"meetspace/media-leave/v1", room, b.account, b.deviceID, pb.PeerID}, "\n")))
	if err := repo.LeaveMediaPeer(ctx, b.account, room, pb.PeerID, leave); err != nil {
		t.Fatal(err)
	}
	if err := repo.RegisterMediaPeer(ctx, b.account, room, pb); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("replayed leave: %v", err)
	}
	again, err := repo.MediaEncryption(ctx, a.account, room)
	if err != nil || len(again.Roster) != 1 || len(again.Envelopes) != 0 || again.Version == one.Version {
		t.Fatalf("roster replay: %+v %v", again, err)
	}
	if err := repo.PublishMediaEnvelope(ctx, leader.account, room, env); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("old version: %v", err)
	}
	mediaTestExec(t, db, "UPDATE media_e2ee_peers SET touched_at=now()-interval '31 seconds' WHERE peer_id=?", pa.PeerID)
	if err := repo.RegisterMediaPeer(ctx, a.account, room, pa); err != nil {
		t.Fatal(err)
	}
	after, err := repo.MediaEncryption(ctx, a.account, room)
	if err != nil || after.Version == again.Version {
		t.Fatalf("renewed version: %+v %v", after, err)
	}
	mediaTestExec(t, db, "UPDATE e2ee_devices SET revoked_at=now() WHERE id=?", a.deviceID)
	revoked, err := repo.MediaEncryption(ctx, b.account, room)
	if err != nil || len(revoked.Roster) != 0 {
		t.Fatalf("revoked: %+v %v", revoked, err)
	}
	if err := repo.RegisterMediaPeer(ctx, a.account, room, pa); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("revoked device: %v", err)
	}
}

type memoryCiphertext map[string][]byte

// PutEncryptedPart сохраняет копию зашифрованной части записи в памяти.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - key: Ключ объекта.
//   - data: Зашифрованные байты части.
func (s memoryCiphertext) PutEncryptedPart(_ context.Context, key string, data []byte) error {
	s[key] = bytes.Clone(data)
	return nil
}

// ReadEncryptedPart возвращает независимую копию зашифрованной части записи.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - key: Ключ объекта.
func (s memoryCiphertext) ReadEncryptedPart(_ context.Context, key string) ([]byte, error) {
	return bytes.Clone(s[key]), nil
}

// RemovePrefix удаляет тестовые объекты записи по префиксу.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - prefix: Начало ключа удаляемых объектов.
func (s memoryCiphertext) RemovePrefix(_ context.Context, prefix string) error {
	for key := range s {
		if strings.HasPrefix(key, prefix) {
			delete(s, key)
		}
	}
	return nil
}

// signedRecording подписывает команду запуска или завершения записи по числу частей.
//
// @Parameters:
//   - room: Идентификатор комнаты.
//   - id: Идентификатор записи.
//   - parts: Число частей, ноль при запуске.
func (d testEncryptionDevice) signedRecording(room, id string, parts int) media.RecordingHeader {
	action := "start"
	if parts != 0 {
		action = "finish"
	}
	data := []byte(uuid.NewString())
	msg := strings.Join([]string{"meetspace/media-recording/v1", room, id, d.account, d.deviceID, action, strconv.Itoa(parts), base64.StdEncoding.EncodeToString(data)}, "\n")
	return media.RecordingHeader{ID: id, DeviceID: d.deviceID, Parts: parts, Data: data, Signature: ed25519.Sign(d.signer, []byte(msg))}
}

// TestAuditMediaRecording проверяет права на зашифрованную запись и порядок загрузки её частей.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMediaRecording(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	room, a, b := protectedMeeting(t, db)
	if _, _, err := NewConferenceRecordingRepository(db).StartMode(ctx, a.account, room, 10, "composite"); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("server-side recording: %v", err)
	}
	if err := NewConferenceRepository(db).RegisterMediaPeer(ctx, a.account, room, a.signedMediaPeer(room)); err != nil {
		t.Fatal(err)
	}
	storage := memoryCiphertext{}
	repo := NewMediaRecordingRepository(db, storage)
	id := uuid.NewString()
	if _, err := repo.Start(ctx, b.account, room, b.signedRecording(room, id, 0)); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("not organizer: %v", err)
	}
	h := a.signedRecording(room, id, 0)
	item, err := repo.Start(ctx, a.account, room, h)
	if err != nil || item.Status != "recording" || item.DeviceID != a.deviceID || item.Title != "Protected" || !bytes.Equal(item.PublicKey, a.signer.Public().(ed25519.PublicKey)) {
		t.Fatalf("start: %+v %v", item, err)
	}
	if _, err = repo.Start(ctx, a.account, room, a.signedRecording(room, uuid.NewString(), 0)); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("duplicate recording: %v", err)
	}
	part := []byte(uuid.NewString())
	if err = repo.PutPart(ctx, b.account, room, id, 0, part); err == nil {
		t.Fatal("other account wrote a part")
	}
	if err = repo.PutPart(ctx, a.account, room, id, 1, part); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("gap: %v", err)
	}
	for range 2 {
		if err = repo.PutPart(ctx, a.account, room, id, 0, part); err != nil {
			t.Fatal(err)
		}
	}
	if err = repo.PutPart(ctx, a.account, room, id, 0, []byte(uuid.NewString())); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("replaced part: %v", err)
	}
	if _, err = repo.GetPart(ctx, b.account, room, id, 0); err == nil {
		t.Fatal("read an unfinished recording")
	}
	if _, err = repo.Finish(ctx, a.account, room, a.signedRecording(room, id, 2)); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("wrong length: %v", err)
	}
	finished := a.signedRecording(room, id, 1)
	item, err = repo.Finish(ctx, a.account, room, finished)
	if err != nil || item.Status != "ready" || item.Parts != 1 || item.Size != int64(len(part)) {
		t.Fatalf("finish: %+v %v", item, err)
	}
	library, err := repo.List(ctx, b.account, "")
	if err != nil || len(library) != 1 || !bytes.Equal(library[0].Data, finished.Data) {
		t.Fatalf("library: %+v %v", library, err)
	}
	data, err := repo.GetPart(ctx, b.account, room, id, 0)
	if err != nil || !bytes.Equal(data, part) {
		t.Fatalf("download: %v", err)
	}
	mediaTestExec(t, db, `UPDATE conference_participants SET status='kicked',admission_state='kicked',left_at=now() WHERE user_id=?`, b.account)
	if _, err = repo.GetPart(ctx, b.account, room, id, 0); err == nil {
		t.Fatal("kicked member could still read")
	}
	if err = repo.Delete(ctx, b.account, room, id); err == nil {
		t.Fatal("non-owner deleted recording")
	}
	if err = repo.Delete(ctx, a.account, room, id); err != nil || len(storage) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if _, err = repo.Start(ctx, a.account, room, a.signedRecording(room, uuid.NewString(), 0)); err != nil {
		t.Fatal(err)
	}
	mediaTestExec(t, db, "UPDATE media_e2ee_recordings SET updated_at=now()-interval '121 seconds'")
	if _, err = repo.Start(ctx, a.account, room, a.signedRecording(room, uuid.NewString(), 0)); err != nil {
		t.Fatal(err)
	}
	library, err = repo.List(ctx, a.account, room)
	if err != nil || len(library) != 2 || library[1].Status != "interrupted" {
		t.Fatalf("stale upload: %+v %v", library, err)
	}
}

// TestAuditMediaDirectCall проверяет обязательное шифрование и привязку устройства при
// подключении к личному звонку.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMediaDirectCall(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	a := newEncryptionDevice(t, db, reactionAccount(t, db), nil)
	b := newEncryptionDevice(t, db, reactionAccount(t, db), nil)
	calls := NewCallRepository(db)
	callerClient, calleeClient := uuid.NewString(), uuid.NewString()
	call, _, err := calls.Create(ctx, a.account, b.account, uuid.NewString(), callerClient)
	if err != nil {
		t.Fatal(err)
	}
	call, _, err = calls.Change(ctx, b.account, call.ID, "accept", calleeClient)
	if err != nil || call.ConferenceID == nil {
		t.Fatalf("answer: %v", err)
	}
	room := *call.ConferenceID
	repo := NewConferenceRepository(db)
	state, err := repo.MediaEncryption(ctx, a.account, room)
	if err != nil || !state.Enabled {
		t.Fatalf("call policy: %+v %v", state, err)
	}
	if err = repo.SetMediaEncryption(ctx, a.account, room, false); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("direct downgrade: %v", err)
	}
	p, err := findMembership(db, room, a.account)
	if err != nil {
		t.Fatal(err)
	}
	binding := media.Binding{UserID: a.account, ConferenceID: room, ParticipantID: p.ID}
	if err = repo.LockMediaEncryption(ctx, binding); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("plaintext join: %v", err)
	}
	peer := a.signedMediaPeer(room)
	binding.E2EE, binding.E2EEPeerID = true, peer.PeerID
	if err = repo.LockMediaEncryption(ctx, binding); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("unsigned join: %v", err)
	}
	peer.ClientID = calleeClient
	if err = repo.RegisterMediaPeer(ctx, a.account, room, peer); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("wrong client: %v", err)
	}
	peer.ClientID = callerClient
	if err = repo.RegisterMediaPeer(ctx, a.account, room, peer); err != nil {
		t.Fatal(err)
	}
	other := newEncryptionDevice(t, db, a.account, a.root).signedMediaPeer(room)
	other.ClientID = callerClient
	if err = repo.RegisterMediaPeer(ctx, a.account, room, other); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("additional device used copied caller client id: %v", err)
	}
	if err = repo.LockMediaEncryption(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if _, err = NewMediaRecordingRepository(db, memoryCiphertext{}).Start(ctx, a.account, room, a.signedRecording(room, uuid.NewString(), 0)); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("record direct call: %v", err)
	}
	if _, _, err = calls.Change(ctx, b.account, call.ID, "end", calleeClient); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err = db.Table("media_e2ee_peers").Where("conference_id=?", room).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("ended call kept peers: %d %v", count, err)
	}
}

// TestAuditMediaPolicyAndLDAP проверяет права на изменение шифрования медиа и ограничения
// при авторизации через LDAP.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMediaPolicyAndLDAP(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	a := newEncryptionDevice(t, db, reactionAccount(t, db), nil)
	room, invite := uuid.NewString(), uuid.NewString()[:32]
	mediaTestExec(t, db, "INSERT INTO conferences(id,owner_id,title,invite_code) VALUES(?,?,'Meeting',?)", room, a.account, invite)
	mediaTestExec(t, db, `INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,joined_at)
        VALUES(gen_random_uuid(),?,?,'Host','owner','joined',now())`, room, a.account)
	repo := NewConferenceRepository(db)
	if err := repo.SetMediaEncryption(ctx, reactionAccount(t, db), room, true); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("non-owner: %v", err)
	}
	if err := repo.SetMediaEncryption(ctx, a.account, room, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewGuestRepository(db).JoinGuest(ctx, invite, "Guest", ""); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("guest: %v", err)
	}
	mediaTestExec(t, db, `UPDATE platform_settings SET values=values || '{"ldapEnabled":true}'::jsonb`)
	peer := a.signedMediaPeer(room)
	if err := repo.RegisterMediaPeer(ctx, a.account, room, peer); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("old local account: %v", err)
	}
	mediaTestExec(t, db, "UPDATE users SET auth_source='ldap' WHERE id=?", a.account)
	if err := repo.RegisterMediaPeer(ctx, a.account, room, peer); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetMediaEncryption(ctx, a.account, room, false); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("downgrade: %v", err)
	}
	mediaTestExec(t, db, "UPDATE users SET ldap_disabled=true WHERE id=?", a.account)
	if err := repo.RegisterMediaPeer(ctx, a.account, room, peer); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("disabled: %v", err)
	}
}

// TestAuditMediaStorageIntegrityAndRetention проверяет отказ в выдаче повреждённых частей записи и
// очистку данных по сроку хранения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMediaStorageIntegrityAndRetention(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	room, a, b := protectedMeeting(t, db)
	if err := NewConferenceRepository(db).RegisterMediaPeer(ctx, a.account, room, a.signedMediaPeer(room)); err != nil {
		t.Fatal(err)
	}
	storage := memoryCiphertext{}
	repo := NewMediaRecordingRepository(db, storage)
	id := uuid.NewString()
	if _, err := repo.Start(ctx, a.account, room, a.signedRecording(room, id, 0)); err != nil {
		t.Fatal(err)
	}
	if err := repo.PutPart(ctx, a.account, room, id, 0, []byte(uuid.NewString())); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Finish(ctx, a.account, room, a.signedRecording(room, id, 1)); err != nil {
		t.Fatal(err)
	}
	for _, data := range storage {
		data[0] ^= 1
	}
	if _, err := repo.GetPart(ctx, b.account, room, id, 0); !errors.Is(err, apperrors.ErrUnavailable) {
		t.Fatalf("tampered part returned: %v", err)
	}
	mediaTestExec(t, db, "UPDATE media_e2ee_recordings SET updated_at=now()-interval '3651 days'")
	if _, err := repo.GetPart(ctx, b.account, room, id, 0); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("expired part: %v", err)
	}
	if items, err := repo.List(ctx, a.account, ""); err != nil || len(items) != 0 {
		t.Fatalf("expired metadata: %+v %v", items, err)
	}
	if err := repo.Expire(ctx); err != nil || len(storage) != 0 {
		t.Fatalf("retention: %v", err)
	}
	var count int64
	if err := db.Table("media_e2ee_parts").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("dangling parts: %d %v", count, err)
	}
}

// TestAuditMediaLocalRecordingIndicator проверяет отображение локальной записи без
// загрузки её содержимого на сервер.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditMediaLocalRecordingIndicator(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	room, a, b := protectedMeeting(t, db)
	if err := NewConferenceRepository(db).RegisterMediaPeer(ctx, a.account, room, a.signedMediaPeer(room)); err != nil {
		t.Fatal(err)
	}
	// No object-store operations are permitted for a local recording.
	repo := NewMediaRecordingRepository(db, nil)

	// marker создаёт и подписывает заголовок начала локальной записи конференции.
	marker := func() media.RecordingHeader {
		h := media.RecordingHeader{ID: uuid.NewString(), DeviceID: a.deviceID, Data: []byte("meetspace/local-recording/v1")}
		msg := strings.Join([]string{"meetspace/media-recording/v1", room, h.ID, a.account, a.deviceID, "start", "0", base64.StdEncoding.EncodeToString(h.Data)}, "\n")
		h.Signature = ed25519.Sign(a.signer, []byte(msg))
		return h
	}
	h := marker()
	if _, err := repo.Start(ctx, a.account, room, h); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Start(ctx, a.account, room, a.signedRecording(room, uuid.NewString(), 0)); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("concurrent upload: %v", err)
	}
	if _, err := repo.Start(ctx, a.account, room, a.signedRecording(room, h.ID, 0)); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("changed marker: %v", err)
	}
	mediaTestExec(t, db, "UPDATE media_e2ee_recordings SET updated_at=now()-interval '90 seconds'")
	if _, err := repo.Start(ctx, a.account, room, h); err != nil {
		t.Fatal(err)
	}
	mediaTestExec(t, db, "UPDATE media_e2ee_recordings SET updated_at=updated_at-interval '60 seconds'")
	items, err := repo.List(ctx, b.account, room)
	if err != nil || len(items) != 1 || items[0].ID != h.ID || items[0].Status != "recording" || !bytes.Equal(items[0].Data, h.Data) {
		t.Fatalf("heartbeat: %+v %v", items, err)
	}
	if items, err = repo.List(ctx, b.account, ""); err != nil || len(items) != 0 {
		t.Fatalf("indicator in library: %+v %v", items, err)
	}
	if err = repo.PutPart(ctx, a.account, room, h.ID, 0, []byte(uuid.NewString())); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("unexpected upload: %v", err)
	}
	if _, err = repo.GetPart(ctx, b.account, room, h.ID, 0); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("unexpected download: %v", err)
	}
	if _, err = repo.Finish(ctx, a.account, room, a.signedRecording(room, h.ID, 1)); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("unexpected finish: %v", err)
	}
	if err = repo.Delete(ctx, a.account, room, h.ID); err != nil {
		t.Fatal(err)
	}
	h = marker()
	if _, err = repo.Start(ctx, a.account, room, h); err != nil {
		t.Fatal(err)
	}
	mediaTestExec(t, db, "UPDATE e2ee_devices SET revoked_at=now() WHERE id=?", a.deviceID)
	if _, err = repo.Start(ctx, a.account, room, h); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("revoked heartbeat: %v", err)
	}
	mediaTestExec(t, db, "UPDATE media_e2ee_recordings SET updated_at=now()-interval '121 seconds'")
	if items, err = repo.List(ctx, b.account, room); err != nil || len(items) != 0 {
		t.Fatalf("stale indicator: %+v %v", items, err)
	}
	if err = repo.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err = db.Table("media_e2ee_recordings").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("uncleaned indicators: %d %v", count, err)
	}
}
