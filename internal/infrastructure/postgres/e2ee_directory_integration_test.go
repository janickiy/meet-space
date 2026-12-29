package postgres

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"gorm.io/gorm"
)

type testEncryptionDevice struct {
	account, deviceID string
	root, signer      ed25519.PrivateKey
}

func testEncryptionPackages(count int) []personal.KeyPackage {
	out := make([]personal.KeyPackage, count)
	for i := range out {
		out[i] = personal.KeyPackage{ID: uuid.NewString(), Data: []byte(uuid.NewString())}
	}
	return out
}

func newEncryptionDevice(t *testing.T, db *gorm.DB, userID string, root ed25519.PrivateKey) testEncryptionDevice {
	t.Helper()
	device, req := deviceRegistration(t, userID, root)
	if err := NewPersonalRepository(db).RegisterEncryptionDevice(context.Background(), userID, req); err != nil {
		t.Fatal(err)
	}
	return device
}

func deviceRegistration(t *testing.T, userID string, root ed25519.PrivateKey) (testEncryptionDevice, personal.DeviceRegistration) {
	t.Helper()
	var err error
	if root == nil {
		_, root, err = ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	publicKey, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	certificate := ed25519.Sign(root, []byte("meetspace/device/v1\n"+userID+"\n"+id+"\n"+base64.StdEncoding.EncodeToString(publicKey)))
	req := personal.DeviceRegistration{
		DeviceID: id, Label: "Браузер", RootKey: root.Public().(ed25519.PublicKey),
		PublicKey: publicKey, Certificate: certificate, Packages: testEncryptionPackages(4),
	}
	return testEncryptionDevice{account: userID, deviceID: id, root: root, signer: signer}, req
}

func testSessionRequest(t *testing.T, db *gorm.DB, conversationID string, actor testEncryptionDevice) personal.SessionRequest {
	t.Helper()
	directory, err := NewPersonalRepository(db).EncryptionDirectory(context.Background(), actor.account, conversationID)
	if err != nil {
		t.Fatal(err)
	}
	req := personal.SessionRequest{SessionID: uuid.NewString(), DeviceID: actor.deviceID, Welcome: []byte("synthetic encrypted MLS welcome"), Recipients: []personal.SessionRecipient{}}
	for _, user := range directory.Members {
		for _, device := range user.Devices {
			if device.DeviceID == actor.deviceID {
				continue
			}
			if device.Package == nil {
				t.Fatal("expected unused KeyPackage")
			}
			req.Recipients = append(req.Recipients, personal.SessionRecipient{DeviceID: device.DeviceID, PackageID: device.Package.ID})
		}
	}
	req.Signature = ed25519.Sign(actor.signer, []byte("meetspace/session/v1\n"+conversationID+"\n"+req.SessionID+"\n"+req.DeviceID+"\n"+base64.StdEncoding.EncodeToString(req.Welcome)))
	return req
}

func setupE2EEConversation(t *testing.T, db *gorm.DB, conversationID, ownerID, peerID string) (deviceID, sessionID string) {
	t.Helper()
	owner := newEncryptionDevice(t, db, ownerID, nil)
	newEncryptionDevice(t, db, peerID, nil)
	request := testSessionRequest(t, db, conversationID, owner)
	if err := NewPersonalRepository(db).CreateEncryptionSession(context.Background(), ownerID, conversationID, request); err != nil {
		t.Fatal(err)
	}
	return owner.deviceID, request.SessionID
}

func TestAuditE2EEDirectory(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewPersonalRepository(db)
	owner, peer, outsider := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
	group, _, err := repo.CreateGroup(ctx, owner, personal.CreateGroupRequest{ClientRequestID: uuid.NewString(), Name: "Encrypted", MemberIDs: []string{peer}})
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, group.ID)
	devices, err := repo.EncryptionDevices(ctx, owner, "")
	if err != nil || len(devices.Devices) != 0 || devices.RootKey == nil {
		t.Fatalf("new directory %v %+v", err, devices)
	}
	a := newEncryptionDevice(t, db, owner, nil)
	if _, err := repo.EncryptionDirectory(ctx, outsider, group.ID); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("outsider got directory: %v", err)
	}
	if err := repo.CreateEncryptionSession(ctx, owner, group.ID, testSessionRequest(t, db, group.ID, a)); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("missing member keys: %v", err)
	}
	b := newEncryptionDevice(t, db, peer, nil)
	if err := repo.CreateEncryptionSession(ctx, peer, group.ID, testSessionRequest(t, db, group.ID, b)); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("member activated group: %v", err)
	}
	req := testSessionRequest(t, db, group.ID, a)
	omitted := req
	omitted.Recipients = nil
	if err := repo.CreateEncryptionSession(ctx, owner, group.ID, omitted); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("omitted device: %v", err)
	}
	tampered := req
	tampered.Welcome = []byte("tampered")
	if err := repo.CreateEncryptionSession(ctx, owner, group.ID, tampered); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("tampered session: %v", err)
	}
	if err := repo.CreateEncryptionSession(ctx, owner, group.ID, req); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateEncryptionSession(ctx, owner, group.ID, req); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("duplicate session: %v", err)
	}
	verifyCurrent := func(expected string) {
		t.Helper()
		directory, err := repo.EncryptionDirectory(ctx, owner, group.ID)
		if err != nil || !directory.Enabled || (expected == "" && directory.SessionID != nil) || (expected != "" && (directory.SessionID == nil || *directory.SessionID != expected)) {
			t.Fatalf("current session: %v %+v", err, directory)
		}
		for _, member := range directory.Members {
			for _, device := range member.Devices {
				if device.Label != "" || (expected != "" && device.Package != nil) {
					t.Fatal("unexpected device details in active session")
				}
			}
		}
	}
	verifyCurrent(req.SessionID)
	for _, actor := range []testEncryptionDevice{a, b} {
		session, err := repo.EncryptionSession(ctx, actor.account, group.ID, actor.deviceID, req.SessionID)
		if err != nil || session.DeviceID != a.deviceID || len(session.Members) != 2 || len(session.Recipients) != 1 {
			t.Fatalf("cannot fetch session: %v %+v", err, session)
		}
		for _, member := range session.Members {
			for _, device := range member.Devices {
				if device.Package != nil || device.Label != "" {
					t.Fatal("snapshot exposed private device label or unused package")
				}
			}
		}
	}
	if _, err := repo.EncryptionSession(ctx, peer, group.ID, a.deviceID, req.SessionID); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("device impersonation: %v", err)
	}
	devices, err = repo.EncryptionDevices(ctx, peer, "")
	if err != nil || len(devices.Devices) != 1 || devices.Devices[0].Remaining != 3 || devices.Devices[0].Label != "Браузер" {
		t.Fatalf("package count: %+v %v", devices, err)
	}

	guard := func(deviceID, sessionID string) error {
		return db.Transaction(func(tx *gorm.DB) error {
			if err := authorizeDirect(tx, owner, group.ID, true); err != nil {
				return err
			}
			return validateE2EESend(tx, group.ID, owner, deviceID, sessionID)
		})
	}
	if err := guard("", ""); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("downgrade: %v", err)
	}
	if err := guard(b.deviceID, req.SessionID); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("forged sender: %v", err)
	}
	if err := guard(a.deviceID, req.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE users SET is_blocked=true WHERE id=?", peer).Error; err != nil {
		t.Fatal(err)
	}
	verifyCurrent("")
	if err := guard(a.deviceID, req.SessionID); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("sent to a disabled account: %v", err)
	}
	if err := db.Exec("UPDATE users SET is_blocked=false WHERE id=?", peer).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE e2ee_session_senders SET sent=511 WHERE session_id=?", req.SessionID).Error; err != nil {
		t.Fatal(err)
	}
	if err := guard(a.deviceID, req.SessionID); err != nil {
		t.Fatal(err)
	}
	verifyCurrent("")
	if err := guard(a.deviceID, req.SessionID); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("exhausted session: %v", err)
	}
	rekey := func(actor testEncryptionDevice) personal.SessionRequest {
		t.Helper()
		req := testSessionRequest(t, db, group.ID, actor)
		if err := repo.CreateEncryptionSession(ctx, actor.account, group.ID, req); err != nil {
			t.Fatal(err)
		}
		verifyCurrent(req.SessionID)
		return req
	}
	second := rekey(b)
	c := newEncryptionDevice(t, db, owner, a.root)
	verifyCurrent("")
	if err := guard(a.deviceID, second.SessionID); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("stale roster: %v", err)
	}
	if _, err := repo.EncryptionSession(ctx, owner, group.ID, c.deviceID, second.SessionID); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("new device read old session: %v", err)
	}
	rekey(b)
	if err := repo.RevokeEncryptionDevice(ctx, owner, c.deviceID, []byte("invalid")); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatal(err)
	}
	sig := ed25519.Sign(a.root, []byte("meetspace/revoke/v1\n"+owner+"\n"+c.deviceID))
	if err := repo.RevokeEncryptionDevice(ctx, owner, c.deviceID, sig); err != nil {
		t.Fatal(err)
	}
	verifyCurrent("")
	rekey(a)
	if err := repo.LeaveGroup(ctx, peer, group.ID); err != nil {
		t.Fatal(err)
	}
	verifyCurrent("")
	if _, err := repo.EncryptionSession(ctx, peer, group.ID, b.deviceID, req.SessionID); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("left member could read old welcome: %v", err)
	}
	if _, _, err := repo.AddGroupMembers(ctx, owner, group.ID, []string{peer}); err != nil {
		t.Fatal(err)
	}
	verifyCurrent("")
	third := rekey(a)
	newEncryptionDevice(t, db, outsider, nil)
	if _, _, err := repo.AddGroupMembers(ctx, owner, group.ID, []string{outsider}); err != nil {
		t.Fatal(err)
	}
	verifyCurrent("")
	if err := guard(a.deviceID, third.SessionID); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("new group member missing from old session: %v", err)
	}
	if req := rekey(a); len(req.Recipients) != 2 {
		t.Fatal("roster did not include both other group members")
	}
}

func TestAuditE2EEDevicePackages(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewPersonalRepository(db)
	userID := reactionAccount(t, db)
	device := newEncryptionDevice(t, db, userID, nil)
	if err := db.Exec("UPDATE e2ee_key_packages SET created_at=now()-interval '61 days' WHERE device_id=?", device.deviceID).Error; err != nil {
		t.Fatal(err)
	}
	packages := testEncryptionPackages(2)
	batch := personal.PackageBatch{Packages: packages}
	if err := repo.AddEncryptionPackages(ctx, userID, device.deviceID, batch); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("accepted unsigned refresh: %v", err)
	}
	parts := []string{"meetspace/packages/v1", userID, device.deviceID}
	for _, p := range packages {
		parts = append(parts, p.ID+":"+base64.StdEncoding.EncodeToString(p.Data))
	}
	batch.Signature = ed25519.Sign(device.signer, []byte(strings.Join(parts, "\n")))
	if err := repo.AddEncryptionPackages(ctx, userID, device.deviceID, batch); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddEncryptionPackages(ctx, userID, device.deviceID, batch); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("replayed package: %v", err)
	}
	directory, err := repo.EncryptionDevices(ctx, userID, "")
	if err != nil || len(directory.Devices) != 1 || directory.Devices[0].Remaining != 2 {
		t.Fatalf("remaining: %v %+v", err, directory)
	}
	sig := ed25519.Sign(device.root, []byte("meetspace/revoke/v1\n"+userID+"\n"+device.deviceID))
	if err := repo.RevokeEncryptionDevice(ctx, userID, device.deviceID, sig); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddEncryptionPackages(ctx, userID, device.deviceID, batch); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("revoked device allowed to replenish: %v", err)
	}
	_, replacement := deviceRegistration(t, userID, nil)
	if err := repo.RegisterEncryptionDevice(ctx, userID, replacement); !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("different account root accepted after last device revoked: %v", err)
	}
	newEncryptionDevice(t, db, userID, device.root)
}

func TestAuditE2EECompetingSessions(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	repo := NewPersonalRepository(db)
	owner, peer := reactionAccount(t, db), reactionAccount(t, db)
	a := newEncryptionDevice(t, db, owner, nil)
	newEncryptionDevice(t, db, peer, nil)
	direct, _, err := repo.GetOrCreate(ctx, owner, peer)
	if err != nil {
		t.Fatal(err)
	}
	group, _, err := repo.CreateGroup(ctx, owner, personal.CreateGroupRequest{
		ClientRequestID: uuid.NewString(), Name: "Other", MemberIDs: []string{peer},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Either chat can win, but the same one-time KeyPackage may only be
	// consumed once, even though these operations hold distinct chat locks.
	type attempt struct {
		id  string
		err error
	}
	results := make(chan attempt, 2)
	start := make(chan struct{})
	for _, id := range []string{direct.ID, group.ID} {
		req := testSessionRequest(t, db, id, a)
		go func() {
			<-start
			results <- attempt{id, repo.CreateEncryptionSession(ctx, owner, id, req)}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, apperrors.ErrConflict) {
		t.Fatalf("expected one winner and one conflict, got %v, %v", first.err, second.err)
	}
	loser, err := repo.EncryptionDirectory(ctx, owner, second.id)
	if err != nil || !loser.Enabled || loser.SessionID != nil {
		t.Fatalf("loser was partially committed: %v %+v", err, loser)
	}
	if err := repo.CreateEncryptionSession(ctx, owner, second.id, testSessionRequest(t, db, second.id, a)); err != nil {
		t.Fatal(err)
	}
	devices, err := repo.EncryptionDevices(ctx, peer, "")
	if err != nil || len(devices.Devices) != 1 || devices.Devices[0].Remaining != 2 {
		t.Fatalf("unexpected remaining packages: %v %+v", err, devices)
	}
}

func TestAuditE2EEConcurrentEnrollment(t *testing.T) {
	db := auditDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repo := NewPersonalRepository(db)
	owner, peer := reactionAccount(t, db), reactionAccount(t, db)
	a := newEncryptionDevice(t, db, owner, nil)
	b := newEncryptionDevice(t, db, peer, nil)
	direct, _, err := repo.GetOrCreate(ctx, owner, peer)
	if err != nil {
		t.Fatal(err)
	}
	stale := testSessionRequest(t, db, direct.ID, a)
	// The second device is still uncommitted when activation starts. If
	// activation races with enrollment it must wait for the identity lock
	// before checking the roster in a fresh READ COMMITTED statement.
	activation := make(chan error, 1)
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		newEncryptionDevice(t, tx, peer, b.root)
		go func() {
			activation <- repo.CreateEncryptionSession(ctx, owner, direct.ID, stale)
		}()
		// Commit only after observing the activation transaction waiting for
		// us, so the test cannot pass just because the goroutine ran later.
		for {
			var waiting bool
			err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM pg_locks WHERE NOT granted
				AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Row().Scan(&waiting)
			if err != nil || waiting {
				return err
			}
			select {
			case err := <-activation:
				t.Fatalf("activation completed before enrollment committed: %v", err)
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-activation; !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("stale activation during enrollment: %v", err)
	}
	fresh := testSessionRequest(t, db, direct.ID, a)
	if len(fresh.Recipients) != 2 {
		t.Fatal("fresh roster must include both devices")
	}
	if err := repo.CreateEncryptionSession(ctx, owner, direct.ID, fresh); err != nil {
		t.Fatal(err)
	}
}

func TestAuditE2EEAccountErasure(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	users := NewUserRepository(db)
	repo := NewPersonalRepository(db)
	owner, peer, unused := reactionAccount(t, db), reactionAccount(t, db), reactionAccount(t, db)
	newEncryptionDevice(t, db, unused, nil)
	if err := users.DeleteAccount(ctx, unused, "synthetic-not-a-login-hash", 0); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := db.Raw("SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", unused).Row().Scan(&exists); err != nil || exists {
		t.Fatalf("unused encryption identity prevented full erasure: %v", err)
	}
	direct, _, err := repo.GetOrCreate(ctx, owner, peer)
	if err != nil {
		t.Fatal(err)
	}
	a := newEncryptionDevice(t, db, owner, nil)
	b := newEncryptionDevice(t, db, peer, nil)
	req := testSessionRequest(t, db, direct.ID, a)
	if err := repo.CreateEncryptionSession(ctx, owner, direct.ID, req); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE e2ee_devices SET last_login_at=now(), last_login_ip='192.0.2.1',
		browser='Firefox 135', platform='Linux' WHERE id=?`, a.deviceID).Error; err != nil {
		t.Fatal(err)
	}
	if err := users.DeleteAccount(ctx, owner, "synthetic-not-a-login-hash", 0); err != nil {
		t.Fatal(err)
	}
	_, enrollment := deviceRegistration(t, owner, a.root)
	if err := repo.RegisterEncryptionDevice(ctx, owner, enrollment); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("stale login enrolled a new device on deleted account: %v", err)
	}
	devices, err := repo.EncryptionDevices(ctx, owner, "")
	if err != nil || len(devices.Devices) != 1 || devices.Devices[0].Label != "Удалённый аккаунт" ||
		devices.Devices[0].RevokedAt == nil || devices.Devices[0].Remaining != 0 ||
		devices.Devices[0].LastLoginAt != nil || devices.Devices[0].LastLoginIP != "" ||
		devices.Devices[0].Browser != "" || devices.Devices[0].Platform != "" {
		t.Fatalf("erased account retained private device information: %v %+v", err, devices)
	}
	roster, err := repo.EncryptionDirectory(ctx, peer, direct.ID)
	if err != nil || !roster.Enabled || roster.SessionID != nil {
		t.Fatalf("erased account retained active session: %v %+v", err, roster)
	}
	if _, err := repo.EncryptionSession(ctx, peer, direct.ID, b.deviceID, req.SessionID); err != nil {
		t.Fatalf("lost shared history after erasure: %v", err)
	}
}
