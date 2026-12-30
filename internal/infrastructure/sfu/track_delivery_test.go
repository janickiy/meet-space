// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package sfu

import (
	"context"
	"fmt"
	"runtime"
	"testing"

	"github.com/janickiy/meet-space/internal/domain/media"
	"github.com/pion/rtp"
	pion "github.com/pion/webrtc/v4"
)

// TestRecordingRequestsKeyframeWhenVideoAppears проверяет запрос ключевого кадра при
// появлении видео во время записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingRequestsKeyframeWhenVideoAppears(t *testing.T) {
	_, track, e, _ := packetRecordingFixture()
	delete(e.tracks, track.metadata.ID)
	track.metadata.Kind = media.KindVideo
	track.remote = &pion.TrackRemote{}
	track.pli = make(chan struct{}, 1)
	e.addTrack(track)
	if frame := <-e.frames; frame.Type != "track" {
		t.Fatal(frame.Type)
	}
	select {
	case <-track.pli:
	default:
		t.Fatal("new video in active recording did not request a keyframe")
	}
	e.addTrack(track)
	select {
	case <-track.pli:
		t.Fatal("duplicate track queued another keyframe request")
	default:
	}
}

// TestTerminatedRecordingStopsAllocatingRTP проверяет прекращение выделения памяти под
// RTP-пакеты после остановки записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestTerminatedRecordingStopsAllocatingRTP(t *testing.T) {
	m, track, e, packet := packetRecordingFixture()
	m.recordPacket(track, packet)
	m.recordPacket(track, packet)
	if e.Err() != errEgressOverflow {
		t.Fatal("expected terminated recording")
	}
	if allocs := testing.AllocsPerRun(100, func() { m.recordPacket(track, packet) }); allocs != 0 {
		t.Fatalf("closed recording still allocates %.0f times per RTP packet", allocs)
	}
}

// deliveryFixture подготавливает дорожку и очереди получателей для проверки доставки пакетов.
//
// @Parameters:
//   - n: Число подписчиков на дорожку.
func deliveryFixture(n int) (*Manager, *publishedTrack, []*subscription, *rtp.Packet) {
	m, track, recording, packet := packetRecordingFixture()
	delete(recording.room.egresses, recording.id)
	track.metadata.Kind = media.KindVideo
	track.pli = make(chan struct{}, 1)
	track.subscribers = make(map[string]*subscription, n)
	subs := make([]*subscription, 0, n)
	for i := range n {
		p := &peer{id: fmt.Sprint(i)}
		p.ready.Store(true)
		s := &subscription{peer: p, ctx: context.Background(), queue: make(chan *rtp.Packet, 1)}
		s.ready.Store(true)
		track.subscribers[p.id] = s
		subs = append(subs, s)
	}
	return m, track, subs, packet
}

// TestPacketDeliveryIsolatesSlowSubscriber проверяет доставку пакетов остальным подписчикам при
// отставании одного получателя.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPacketDeliveryIsolatesSlowSubscriber(t *testing.T) {
	m, track, subs, packet := deliveryFixture(3)
	subs[0].queue <- packet
	subs[1].ready.Store(false)
	m.distribute(track, packet)
	if len(subs[1].queue) != 0 || len(subs[2].queue) != 1 || <-subs[2].queue != packet || m.dropped.Load() != 1 || len(track.pli) != 1 {
		t.Fatal("queue overflow must affect only slow receiver and request a keyframe")
	}
}

// BenchmarkRTPFanout измеряет рассылку уже декодированного RTP-пакета и его
// чтение из очередей получателей.
//
// @Parameters:
//   - b: Средства управления итерациями и измерения производительности.
func BenchmarkRTPFanout(b *testing.B) {
	for _, n := range []int{1, 8, 32} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			m, track, subs, packet := deliveryFixture(n)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				m.distribute(track, packet)
				for _, s := range subs {
					<-s.queue
				}
			}
		})
	}
}

// BenchmarkOverflowedRecording измеряет затраты на обработку пакетов после
// переполнения очереди записи.
//
// @Parameters:
//   - b: Средства управления итерациями и измерения производительности.
func BenchmarkOverflowedRecording(b *testing.B) {
	m, track, e, packet := packetRecordingFixture()
	m.recordPacket(track, packet)
	m.recordPacket(track, packet)
	if e.Err() != errEgressOverflow {
		b.Fatal("expected overflow")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		m.recordPacket(track, packet)
	}
}

// BenchmarkRecordingConcurrentSources измеряет одновременную отправку пакетов нескольких
// источников в одну очередь записи.
//
// @Parameters:
//   - b: Средства управления итерациями и измерения производительности.
func BenchmarkRecordingConcurrentSources(b *testing.B) {
	m, track, recording, packet := packetRecordingFixture()
	recording.frames = make(chan media.EgressFrame, runtime.GOMAXPROCS(0))
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			m.recordPacket(track, packet)
			<-recording.frames
		}
	})
}
