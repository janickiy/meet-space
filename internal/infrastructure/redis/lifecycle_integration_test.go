// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package redis

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/media"
	"github.com/janickiy/meet-space/internal/domain/realtime"
	goredis "github.com/redis/go-redis/v9"
)

// isolatedRedis открывает изолированное подключение к тестовому Redis.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func isolatedRedis(t *testing.T) (*goredis.Client, context.Context, string) {
	t.Helper()
	addr := os.Getenv("MEETSPACE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("MEETSPACE_TEST_REDIS_ADDR must point to an isolated disposable Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	client, err := NewClient(ctx, addr, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, ctx, "audit:" + uuid.NewString()
}

// TestRealtimePresenceRepeatedJoinLeaveCleansIndexes проверяет удаление записей присутствия из
// индексов при повторных входах и выходах.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRealtimePresenceRepeatedJoinLeaveCleansIndexes(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	store := NewRealtimeStore(client, prefix)
	for range 50 {
		now := time.Now().UTC()
		session := realtime.Session{ID: uuid.NewString(), ConnectionID: uuid.NewString(), ConferenceID: uuid.NewString(), UserID: uuid.NewString(), LastSeenAt: now}
		if err := store.Register(ctx, session, time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := store.Register(ctx, session, time.Minute); !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("duplicate join = %v", err)
		}
		if err := store.Touch(ctx, session.ConnectionID, time.Now().UTC(), time.Minute); err != nil {
			t.Fatal(err)
		}
		active, err := store.Active(ctx, session.ConferenceID)
		if err != nil || len(active) != 1 {
			t.Fatalf("active=%v err=%v", active, err)
		}
		if err := store.Unregister(ctx, session.ConnectionID); err != nil {
			t.Fatal(err)
		}
		if err := store.Unregister(ctx, session.ConnectionID); err != nil {
			t.Fatal(err)
		}
		if err := store.Touch(ctx, session.ConnectionID, time.Now().UTC(), time.Minute); !errors.Is(err, apperrors.ErrNotFound) {
			t.Fatalf("touch after leave=%v", err)
		}
	}
	keys, _, err := client.Scan(ctx, 0, prefix+":*", 1000).Result()
	if err != nil || len(keys) != 0 {
		t.Fatalf("presence retained keys=%v err=%v", keys, err)
	}
}

// TestRealtimeSubscriptionCloseUnblocksReceiver проверяет разблокировку чтения
// событий при закрытии подписки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRealtimeSubscriptionCloseUnblocksReceiver(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	store := NewRealtimeStore(client, prefix)
	for range 25 {
		sub, err := store.Subscribe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, err := sub.Receive(ctx); done <- err }()
		if err := sub.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("receiver completed without close error")
			}
		case <-ctx.Done():
			t.Fatal("subscription receiver did not stop")
		}
	}
}

// TestRealtimeTicketConsumedOnceConcurrently проверяет однократное использование билета
// при одновременных запросах.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRealtimeTicketConsumedOnceConcurrently(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	store := NewRealtimeStore(client, prefix)
	ticket, conferenceID := strings.Repeat("x", 43), uuid.NewString()
	identity := realtime.Identity{UserID: uuid.NewString(), ExpiresAt: time.Now().Add(time.Minute), LegacyTokenHash: strings.Repeat("c", 64)}
	if err := store.SaveTicket(ctx, ticket, conferenceID, identity, time.Minute); err != nil {
		t.Fatal(err)
	}
	var successes atomic.Int32
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			got, err := store.ConsumeTicket(ctx, ticket, conferenceID)
			if err == nil {
				if got.UserID != identity.UserID || got.LegacyTokenHash != identity.LegacyTokenHash {
					t.Error("ticket lost its authorization binding")
				}
				successes.Add(1)
			} else if !errors.Is(err, apperrors.ErrUnauthorized) {
				t.Errorf("consume=%v", err)
			}
		})
	}
	workers.Wait()
	if successes.Load() != 1 {
		t.Fatalf("successful consumers=%d", successes.Load())
	}
}

// TestUserPresenceKeepsOtherDeviceOnline проверяет сохранение сетевого статуса при отключении
// одного из нескольких устройств.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestUserPresenceKeepsOtherDeviceOnline(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	presence := NewUserPresence(client, prefix, time.Minute)
	user := uuid.NewString()
	for _, connection := range []string{"device-one", "device-two"} {
		if _, err := presence.Touch(ctx, user, connection); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := presence.Remove(ctx, user, "device-one"); err != nil || n != 1 {
		t.Fatalf("remaining=%d err=%v", n, err)
	}
	online, err := presence.Online(ctx, []string{user})
	if err != nil || !online[user] {
		t.Fatalf("second device offline: %v %v", online, err)
	}
	if _, err := presence.Remove(ctx, user, "device-two"); err != nil {
		t.Fatal(err)
	}
	online, err = presence.Online(ctx, []string{user})
	if err != nil || online[user] {
		t.Fatalf("last device still online: %v %v", online, err)
	}
}

// TestUserPresenceKeepsLongestDeviceLease проверяет сохранение наибольшего срока
// присутствия устройств пользователя.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestUserPresenceKeepsLongestDeviceLease(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	user := uuid.NewString()
	long := NewUserPresence(client, prefix, 5*time.Second)
	short := NewUserPresence(client, prefix, 200*time.Millisecond)
	key := prefix + ":user-presence:" + user
	for _, step := range []struct {
		name string
		run  func() (int64, error)
		want int64
	}{
		{"long touch", func() (int64, error) { return long.Touch(ctx, user, "long") }, 1},
		{"short touch", func() (int64, error) { return short.Touch(ctx, user, "short") }, 2},
		{"short remove", func() (int64, error) { return short.Remove(ctx, user, "short") }, 1},
	} {
		count, err := step.run()
		if err != nil || count != step.want {
			t.Fatalf("%s: count=%d, error=%v", step.name, count, err)
		}
		ttl, err := client.PTTL(ctx, key).Result()
		if err != nil || ttl <= 200*time.Millisecond || ttl > 5*time.Second {
			t.Fatalf("%s: long device lease shortened to %s, error=%v", step.name, ttl, err)
		}
	}
	if count, err := short.Remove(ctx, user, "long"); err != nil || count != 0 {
		t.Fatalf("last device removal: count=%d, error=%v", count, err)
	}
	if ttl, err := client.PTTL(ctx, key).Result(); err != nil || ttl != -2 {
		t.Fatalf("empty index retained: ttl=%s error=%v", ttl, err)
	}
}

// TestRoomLeaseDoesNotOutliveWorkerRegistration проверяет ограничение аренды комнаты
// сроком регистрации обработчика.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRoomLeaseDoesNotOutliveWorkerRegistration(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	registry := NewMediaRegistry(client, prefix)
	worker := media.Worker{ID: "test-worker", Endpoint: "http://worker.invalid"}
	for _, operation := range []string{"claim", "renew"} {
		t.Run(operation, func(t *testing.T) {
			const registration = 250 * time.Millisecond
			room := uuid.NewString()
			initial := registration
			if operation == "renew" {
				initial = time.Minute
			}
			if err := registry.RegisterWorker(ctx, worker, initial); err != nil {
				t.Fatal(err)
			}
			route, err := registry.Claim(ctx, room, worker.ID, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if operation == "renew" {
				if err := registry.RegisterWorker(ctx, worker, registration); err != nil {
					t.Fatal(err)
				}
				if err := registry.Renew(ctx, room, route, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			ttl, err := client.PTTL(ctx, prefix+":owner:"+room).Result()
			if err != nil || ttl <= 0 || ttl > registration {
				t.Errorf("room lease %s exceeds worker registration %s: %v", ttl, registration, err)
			}
			workerKey := prefix + ":worker:" + worker.ID
			for ctx.Err() == nil {
				live, err := client.Exists(ctx, workerKey).Result()
				if err != nil {
					t.Fatal(err)
				}
				if live == 0 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if err := registry.RegisterWorker(ctx, worker, time.Minute); err != nil {
				t.Fatal(err)
			}
			if current, err := registry.GetOwner(ctx, room); !errors.Is(err, media.ErrOwnership) {
				t.Errorf("worker restart revived room: same lease=%t, error=%v", current.LeaseID == route.LeaseID, err)
			}
			fresh, err := registry.Claim(ctx, room, worker.ID, time.Minute)
			if err != nil || fresh.LeaseID == route.LeaseID {
				t.Fatalf("new claim reused old lease: same=%t, error=%v", fresh.LeaseID == route.LeaseID, err)
			}
			if err := registry.Renew(ctx, room, route, time.Minute); !errors.Is(err, media.ErrOwnership) {
				t.Fatalf("old renew after a new claim: %v", err)
			}
			if err := registry.Release(ctx, room, fresh); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := registry.RemoveWorker(ctx, worker.ID, worker.Endpoint); err != nil {
		t.Fatal(err)
	}
}

// Симулируем расхождение часов одной реплики, если она передаёт UNIX-время в Lua.
type rateLimitClockSkew struct{ offset time.Duration }

// DialHook передаёт подключение Redis исходному обработчику.
//
// @Parameters:
//   - next: Следующий обработчик подключения.
func (rateLimitClockSkew) DialHook(next goredis.DialHook) goredis.DialHook { return next }

// ProcessPipelineHook передаёт пакет команд Redis без изменения.
//
// @Parameters:
//   - next: Следующий обработчик пакета.
func (rateLimitClockSkew) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}

// ProcessHook имитирует расхождение часов клиентов при вызове скрипта ограничения частоты.
//
// @Parameters:
//   - next: Следующий обработчик команды Redis.
func (h rateLimitClockSkew) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		args := cmd.Args()
		if (cmd.Name() == "evalsha" || cmd.Name() == "eval") && len(args) == 8 {
			// Старый контракт передавал key, limit, window, now и уникальный ID.
			if now, ok := args[6].(int64); ok {
				args[6] = now + h.offset.Milliseconds()
			}
		}
		return next(ctx, cmd)
	}
}

// TestRateLimitSharesClockAcrossReplicas проверяет использование общих часов Redis для лимита
// запросов на нескольких репликах.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRateLimitSharesClockAcrossReplicas(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	fast := goredis.NewClient(client.Options())
	fast.AddHook(rateLimitClockSkew{offset: time.Hour})
	defer fast.Close()
	regularLimiter, fastLimiter := NewRateLimiter(client), NewRateLimiter(fast)

	window := 2 * time.Second
	for _, step := range []struct {
		bucket, first string
		consume, next *RateLimiter
	}{
		{prefix + ":fast", "fast", fastLimiter, regularLimiter},
		{prefix + ":regular", "regular", regularLimiter, fastLimiter},
	} {
		t.Run(step.first, func(t *testing.T) {
			first, err := step.consume.Allow(ctx, step.bucket, 1, window)
			if err != nil || !first.Allowed || first.Remaining != 0 {
				t.Fatalf("first request: %+v, error=%v", first, err)
			}
			second, err := step.next.Allow(ctx, step.bucket, 1, window)
			if err != nil || second.Allowed || second.Remaining != 0 || second.RetryAfter <= 0 ||
				second.RetryAfter > window || second.ResetAt != first.ResetAt {
				t.Fatalf("next request: %+v, error=%v, first reset=%s", second, err, first.ResetAt)
			}
			ttl, err := client.PTTL(ctx, step.bucket).Result()
			if err != nil || ttl <= 0 || ttl > window {
				t.Fatalf("rate limit expiry: %s, error=%v", ttl, err)
			}
		})
	}
}

// TestRealtimeSubscriptionCancellationStopsIdleReceive проверяет прерывание ожидания
// событий при отмене подписки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRealtimeSubscriptionCancellationStopsIdleReceive(t *testing.T) {
	client, setup, prefix := isolatedRedis(t)
	store := NewRealtimeStore(client, prefix)
	for range 4 {
		sub, err := store.Subscribe(setup)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { _, err := sub.Receive(ctx); done <- err }()
		select {
		case err := <-done:
			cancel()
			_ = sub.Close()
			t.Fatalf("idle receiver returned prematurely: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		cancel()
		select {
		case err := <-done:
			_ = sub.Close()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("receive after cancellation: %v", err)
			}
		case <-time.After(time.Second):
			_ = sub.Close()
			<-done
			t.Fatal("cancelled receive still owns the idle subscription")
		}
	}
}

// TestWorkerRegistryExpiresIdleIndex проверяет истечение индекса неактивных обработчиков.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestWorkerRegistryExpiresIdleIndex(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	registry := NewMediaRegistry(client, prefix)
	long := media.Worker{ID: "long", Endpoint: "http://worker.invalid"}
	if err := registry.RegisterWorker(ctx, long, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	var expired []string
	for i := range 5 {
		w := media.Worker{ID: fmt.Sprintf("short-%d", i), Endpoint: long.Endpoint}
		if err := registry.RegisterWorker(ctx, w, time.Millisecond); err != nil {
			t.Fatal(err)
		}
		expired = append(expired, prefix+":worker:"+w.ID)
	}
	for {
		n, err := client.Exists(ctx, expired...).Result()
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	short := media.Worker{ID: "last", Endpoint: long.Endpoint}
	if err := registry.RegisterWorker(ctx, short, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	count, err := client.ZCard(ctx, prefix+":workers").Result()
	if err != nil || count != 2 {
		t.Errorf("worker index after restarts: got %d entries, want 2 (%v)", count, err)
	}
	ttl, err := client.PTTL(ctx, prefix+":workers").Result()
	if err != nil || ttl < time.Second || ttl > 10*time.Second {
		t.Errorf("index TTL %s does not cover longest lease: %v", ttl, err)
	}
	if err := registry.RemoveWorker(ctx, long.ID, long.Endpoint); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterWorker(ctx, short, 15*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		n, err := client.Exists(ctx, prefix+":workers").Result()
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("registry index survived all leases without a list request")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Моделируем потерю ответа Redis после инициализации сокета.
type unacknowledgedSubscription struct {
	net.Conn
	pending chan net.Conn
}

// Write уведомляет тест о команде подписки перед записью данных в соединение.
//
// @Parameters:
//   - p: Данные вызова Redis.
func (c unacknowledgedSubscription) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("\r\nsubscribe\r\n")) {
		select {
		case c.pending <- c.Conn:
		default:
		}
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// TestSubscriptionSetupCancellation проверяет отмену подписки во время установления соединения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSubscriptionSetupCancellation(t *testing.T) {
	original, _, prefix := isolatedRedis(t)
	pending := make(chan net.Conn, 1)
	opts := *original.Options()
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return unacknowledgedSubscription{Conn: conn, pending: pending}, nil
	}
	client := goredis.NewClient(&opts)
	defer client.Close()
	for _, name := range []string{"notification", "realtime"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				var err error
				if name == "notification" {
					sub, e := NewNotificationBus(client, prefix).Subscribe(ctx, "synthetic")
					err = e
					if sub != nil {
						_ = sub.Close()
					}
				} else {
					sub, e := NewRealtimeStore(client, prefix).Subscribe(ctx)
					err = e
					if sub != nil {
						_ = sub.Close()
					}
				}
				done <- err
			}()
			var conn net.Conn
			select {
			case conn = <-pending:
			case err := <-done:
				t.Fatalf("subscription setup ended before SUBSCRIBE: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("subscription setup did not send SUBSCRIBE")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("subscribe after cancellation: %v", err)
				}
			case <-time.After(time.Second):
				_ = conn.Close()
				t.Fatal("cancellation did not interrupt the subscription handshake")
			}
		})
	}
}

// TestSubscriptionSurvivesSuccessfulSetup проверяет сохранение подписки после
// успешного завершения настройки.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestSubscriptionSurvivesSuccessfulSetup(t *testing.T) {
	client, ctx, prefix := isolatedRedis(t)
	store := NewRealtimeStore(client, prefix)
	setup, cancel := context.WithCancel(ctx)
	sub, err := store.Subscribe(setup)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	// Освобождение контекста инициализации оставляет подписку доступной для первого события.
	if err := store.Publish(ctx, realtime.Bus{Kind: "fixture"}); err != nil {
		t.Fatal(err)
	}
	msg, err := sub.Receive(ctx)
	if err != nil || msg.Kind != "fixture" {
		t.Fatalf("receive after successful setup: kind=%s err=%v", msg.Kind, err)
	}
	deadline, stop := context.WithTimeout(ctx, 25*time.Millisecond)
	defer stop()
	if _, err = sub.Receive(deadline); err == nil {
		t.Fatal("expected idle receive deadline")
	}
}
