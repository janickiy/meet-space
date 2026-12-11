// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package media

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/config"
	domain "github.com/janickiy/meet-space/internal/domain/media"
	"github.com/janickiy/meet-space/internal/domain/realtime"
)

type joinICEFixture struct {
	Registry
	result domain.Result
	event  *realtime.Envelope
}

func (f *joinICEFixture) Workers(context.Context) ([]domain.Worker, error) {
	return []domain.Worker{{ID: f.result.WorkerID}}, nil
}
func (f *joinICEFixture) Claim(context.Context, string, string, time.Duration) (domain.Route, error) {
	return domain.Route{WorkerID: f.result.WorkerID}, nil
}
func (*joinICEFixture) Issue(domain.Binding, domain.Route) (string, error) { return "fixture", nil }
func (f *joinICEFixture) Call(context.Context, string, domain.Command) (domain.Result, error) {
	return f.result, nil
}
func (*joinICEFixture) ValidateSession(context.Context, realtime.Session) error { return nil }
func (f *joinICEFixture) Publish(_ context.Context, bus realtime.Bus) error {
	f.event = bus.Event
	return nil
}

func TestJoinDeliversWorkerICEConfiguration(t *testing.T) {
	for _, policy := range []string{"relay", "all", ""} {
		f := &joinICEFixture{result: domain.Result{WorkerID: "worker", MediaPeerID: uuid.NewString(), MaxPeers: 2, ICETransportPolicy: policy, VideoCapture: domain.VideoCaptureTarget{MaxWidth: 640, MaxHeight: 480, MaxFrameRate: 15}}}
		if policy == "relay" {
			f.result.ICEExpiresAt = 1720000300
		}
		c := NewController(f, f, f, f, f, config.MediaConfig{OperationTimeout: time.Second}, config.RealtimeConfig{})
		session := realtime.Session{ID: uuid.NewString(), ConferenceID: uuid.NewString(), ConnectionID: uuid.NewString()}
		join := realtime.Event("media.join", session.ConferenceID, struct{}{})
		if err := c.Handle(t.Context(), session, time.Now().Add(time.Hour), join); err != nil {
			t.Fatal(err)
		}
		if f.event == nil || f.event.Type != "media.joined" || f.event.ReplyTo != join.ID {
			t.Fatal("missing correlated join response")
		}
		var ice struct {
			ICETransportPolicy string `json:"iceTransportPolicy"`
			ICEExpiresAt       int64  `json:"iceExpiresAt"`
		}
		if err := json.Unmarshal(f.event.Data, &ice); err != nil {
			t.Fatal(err)
		}
		if ice.ICETransportPolicy != policy || ice.ICEExpiresAt != f.result.ICEExpiresAt {
			t.Fatalf("worker policy %q expires %d, received %+v", policy, f.result.ICEExpiresAt, ice)
		}
	}
}
