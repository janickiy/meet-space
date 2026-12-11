// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package rabbitmq

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/records"
	amqp "github.com/rabbitmq/amqp091-go"
)

func testBroker(t *testing.T) (context.Context, Options, *amqp.Channel) {
	t.Helper()
	url := os.Getenv("MEETSPACE_TEST_RABBITMQ_URL")
	if url == "" {
		t.Skip("requires disposable RabbitMQ via MEETSPACE_TEST_RABBITMQ_URL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	t.Cleanup(cancel)
	name := "audit-" + uuid.NewString()
	options := Options{URL: url, Exchange: name, Queue: name, RoutingKey: name, ConsumerTag: name}
	conn, ch, err := openDeclaredChannel(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		stop := cancelConnectionIO(cleanup, conn)
		defer stop()
		for _, queue := range []string{name, name + ".failed"} {
			_, _ = ch.QueueDelete(queue, false, false, false)
		}
		_ = ch.ExchangeDelete(name, false, false)
		closeAMQP(conn)
	})
	return ctx, options, ch
}

func TestPublisherRepairsMissingCommandBinding(t *testing.T) {
	ctx, options, ch := testBroker(t)
	pub, err := NewPublisher(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := ch.QueueUnbind(options.Queue, options.RoutingKey, options.Exchange, nil); err != nil {
		t.Fatal(err)
	}
	if err := pub.StartRecord(ctx, uuid.NewString(), 5); err != nil {
		t.Fatal(err)
	}
	queue, err := ch.QueueDeclarePassive(options.Queue, true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if queue.Messages != 1 {
		t.Fatalf("publication succeeded with %d commands in the queue, want 1", queue.Messages)
	}
}

func TestPublisherCheckRecoversClosedChannel(t *testing.T) {
	ctx, options, ch := testBroker(t)
	pub, err := NewPublisher(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	old := pub.current.Load()
	if err := pub.channel.Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err := pub.Check(ctx); err == nil && pub.current.Load() != old {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("publisher health check kept the connection with a closed channel")
		}
	}
	if err := pub.StartRecord(ctx, uuid.NewString(), 5); err != nil {
		t.Fatal(err)
	}
	queue, err := ch.QueueDeclarePassive(options.Queue, true, false, false, false, nil)
	if err != nil || queue.Messages != 1 {
		t.Fatalf("recovered publisher queued %d messages, error = %v", queue.Messages, err)
	}
}

func TestConsumerRepairsMissingQuarantineBeforeAck(t *testing.T) {
	ctx, options, ch := testBroker(t)
	pub, err := NewPublisher(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	consumer, err := NewConsumer(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()

	var attempts atomic.Int32
	deliveryCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- consumer.Consume(deliveryCtx, func(context.Context, records.Command) error {
			attempts.Add(1)
			return errors.New("ошибка тестового обработчика")
		})
	}()
	defer func() { stop(); <-done }()
	if _, err := ch.QueueDelete(options.Queue+".failed", false, false, false); err != nil {
		t.Fatal(err)
	}
	if err := pub.StartRecord(ctx, uuid.NewString(), 5); err != nil {
		t.Fatal(err)
	}
	// Отдельный канал проверяет наличие очереди без вмешательства в доставку.
	observer, err := dial(ctx, options.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer closeAMQP(observer)
	for ctx.Err() == nil {
		probe, err := observer.Channel()
		if err != nil {
			t.Fatal(err)
		}
		queue, err := probe.QueueDeclarePassive(options.Queue+".failed", true, false, false, false, nil)
		if err == nil {
			if err := probe.Close(); err != nil {
				t.Fatal(err)
			}
			if queue.Messages == 1 {
				if got := attempts.Load(); got != 3 {
					t.Fatalf("handler calls = %d, want 3 including recovery", got)
				}
				pending, err := ch.QueueDeclarePassive(options.Queue, true, false, false, false, nil)
				if err != nil || pending.Messages != 0 {
					t.Fatalf("pending commands = %d, error = %v", pending.Messages, err)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the quarantine queue did not retain the command after %d handler calls", attempts.Load())
}

func TestConsumerDrainYieldsQueuedCommandsToOtherWorker(t *testing.T) {
	ctx, options, ch := testBroker(t)
	pub, err := NewPublisher(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	first, err := NewConsumer(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	deliveryCtx, stop := context.WithCancel(ctx)
	defer stop()
	release := make(chan struct{})
	processed := make(chan records.Command, 2)
	done := make(chan error, 1)
	go func() {
		done <- first.Consume(deliveryCtx, func(ctx context.Context, command records.Command) error {
			processed <- command
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	defer func() { stop(); <-done }()
	accepted, waiting := uuid.NewString(), uuid.NewString()
	if err := pub.StartRecord(ctx, accepted, 5); err != nil {
		t.Fatal(err)
	}
	select {
	case command := <-processed:
		if command.RecordID != accepted {
			t.Fatalf("received %q, want %q", command.RecordID, accepted)
		}
	case <-ctx.Done():
		t.Fatal("first consumer received no command")
	}
	first.BeginDrain()
	if err := pub.StartRecord(ctx, waiting, 5); err != nil {
		t.Fatal(err)
	}
	if err := pub.StopRecord(ctx, waiting, "user_request"); err != nil {
		t.Fatal(err)
	}
	close(release)
	for deadline := time.Now().Add(time.Second); ; time.Sleep(10 * time.Millisecond) {
		queue, err := ch.QueueDeclarePassive(options.Queue, true, false, false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		if queue.Consumers == 0 && queue.Messages == 2 && first.Active() == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("drained queue has consumers=%d, messages=%d, active=%d", queue.Consumers, queue.Messages, first.Active())
		}
	}
	select {
	case command := <-processed:
		t.Fatalf("draining consumer received %s", command.Type)
	default:
	}
	for _, kind := range []string{"record.start", "record.stop"} {
		delivery, ok, err := ch.Get(options.Queue, false)
		if err != nil || !ok {
			t.Fatalf("the next consumer could not receive %s: %v", kind, err)
		}
		if delivery.Type != kind {
			t.Fatalf("received %s, want %s", delivery.Type, kind)
		}
		if err := delivery.Ack(false); err != nil {
			t.Fatal(err)
		}
	}
}
