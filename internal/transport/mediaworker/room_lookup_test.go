// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package mediaworker

import (
	"context"
	"fmt"
	"testing"

	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/media"
)

// Подсчитываем перечисления всех подключений при обычном обходе аренд.
type roomLookup struct {
	Engine
	rooms map[string]bool
	peers []media.Binding
	scans int
}

func (r *roomLookup) Bindings() []media.Binding {
	r.scans++
	return append([]media.Binding(nil), r.peers...)
}
func (r *roomLookup) HasConference(id string) bool { return r.rooms[id] }

type roomReleases struct {
	Registry
	released map[string]int
}

func (r *roomReleases) Release(_ context.Context, id string, _ media.Route) error {
	r.released[id]++
	return nil
}

func roomLookupHandler(rooms, peersPerRoom int) (*Handler, *roomLookup, *roomReleases) {
	engine := &roomLookup{rooms: make(map[string]bool)}
	registry := &roomReleases{released: make(map[string]int)}
	h := NewHandler(config.MediaConfig{}, registry, nil, nil, engine, nil, nil)
	for i := range rooms {
		id := fmt.Sprint(i)
		engine.rooms[id] = true
		h.leases[id] = roomLease{}
		for range peersPerRoom {
			engine.peers = append(engine.peers, media.Binding{ConferenceID: id})
		}
	}
	return h, engine, registry
}

func TestReleaseEmptyUsesRoomMembershipIndex(t *testing.T) {
	h, engine, registry := roomLookupHandler(20, 4)
	h.leases["recording"] = roomLease{}
	engine.rooms["recording"] = true
	h.leases["finished"] = roomLease{}
	h.releaseEmpty(t.Context())
	if len(registry.released) != 1 || registry.released["finished"] != 1 {
		t.Fatalf("unexpected released rooms: %v", registry.released)
	}
	if engine.scans != 0 {
		t.Fatalf("cleanup enumerated all peers %d times despite the room index", engine.scans)
	}
}

func BenchmarkLeaseRoomLookup(b *testing.B) {
	h, _, _ := roomLookupHandler(100, 10)
	b.ReportAllocs()
	for b.Loop() {
		h.releaseEmpty(b.Context())
	}
}
