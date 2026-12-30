// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package sfu

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/media"
	pion "github.com/pion/webrtc/v4"
)

type iceRestartFixture struct {
	m      *Manager
	peer   *peer
	client *pion.PeerConnection
}

// newICERestartFixture создаёт пару локальных подключений для проверки перезапуска ICE.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - timeout: Тайм-аут согласования.
func newICERestartFixture(t *testing.T, timeout time.Duration) *iceRestartFixture {
	t.Helper()
	m := newLifecycleManager(t)
	m.opts.NegotiationTimeout = timeout
	// Обе стороны собирают только IPv4-кандидаты loopback.
	settings := pion.SettingEngine{LoggerFactory: safePionLoggerFactory{logger: m.opts.Logger}}
	settings.SetNetworkTypes([]pion.NetworkType{pion.NetworkTypeUDP4})
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
	pion.WithSettingEngine(settings)(m.api)
	v, err := m.Join(t.Context(), lifecycleBinding(uuid.NewString()))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.get(v.MediaPeerID)
	if err != nil {
		t.Fatal(err)
	}
	client, err := pion.NewAPI(pion.WithSettingEngine(settings)).NewPeerConnection(pion.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	_, err = client.AddTransceiverFromKind(pion.RTPCodecTypeAudio, pion.RTPTransceiverInit{Direction: pion.RTPTransceiverDirectionRecvonly})
	if err != nil {
		t.Fatal(err)
	}
	return &iceRestartFixture{m, p, client}
}

// negotiate согласует параметры соединения с возможностью повторного запуска ICE и
// отложенной передачи кандидатов.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - restart: Запрос перезапуска ICE.
//   - trickle: Передавать кандидатов отдельным вызовом.
func (f *iceRestartFixture) negotiate(t *testing.T, restart, trickle bool) func() {
	t.Helper()
	offer, err := f.client.CreateOffer(&pion.OfferOptions{ICERestart: restart})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.client.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-pion.GatheringCompletePromise(f.client):
	case <-time.After(4 * time.Second):
		t.Fatal("client ICE gathering timeout")
	}
	offer = *f.client.LocalDescription()

	var toSFU, toClient []pion.ICECandidateInit
	if trickle {
		offer.SDP, toSFU = splitTrickleSDP(offer.SDP)
	}
	id := uuid.NewString()
	_, err = f.m.Offer(t.Context(), f.peer.id, id, offer.SDP)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-pion.GatheringCompletePromise(f.peer.pc):
	case <-time.After(4 * time.Second):
		t.Fatal("server ICE gathering timeout")
	}
	answer := *f.peer.pc.LocalDescription()
	if trickle {
		answer.SDP, toClient = splitTrickleSDP(answer.SDP)
		if len(toSFU) == 0 || len(toClient) == 0 {
			t.Fatal("loopback candidates missing")
		}
	}
	if err = f.client.SetRemoteDescription(answer); err != nil {
		t.Fatal(err)
	}
	if err = f.m.Ready(t.Context(), f.peer.id, id); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		for _, c := range toSFU {
			if err := f.m.ICE(t.Context(), f.peer.id, &c); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range toClient {
			if err := f.client.AddICECandidate(c); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// splitTrickleSDP отделяет ICE-кандидатов от описания сессии для раздельной передачи.
//
// @Parameters:
//   - sdp: Исходное описание сессии.
func splitTrickleSDP(sdp string) (string, []pion.ICECandidateInit) {
	var keep []string
	var candidates []pion.ICECandidateInit
	for _, line := range strings.Split(sdp, "\r\n") {
		switch {
		case strings.HasPrefix(line, "a=candidate:"):
			// Pion дублирует компонент 2 в полном SDP. RTCP-mux использует
			// компонент 1 для trickle, как в OnICECandidate у браузера.
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[1] == "1" {
				candidates = append(candidates, pion.ICECandidateInit{Candidate: strings.TrimPrefix(line, "a=")})
			}
		case line == "a=end-of-candidates":
		default:
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\r\n"), candidates
}

// waitConnected ожидает установки соединения между клиентом и SFU.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
func (f *iceRestartFixture) waitConnected(t *testing.T) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for f.peer.pc.ConnectionState() != pion.PeerConnectionStateConnected || f.client.ConnectionState() != pion.PeerConnectionStateConnected {
		if time.Now().After(until) {
			t.Fatalf("connection states: SFU=%s client=%s", f.peer.pc.ConnectionState(), f.client.ConnectionState())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestICERestartGetsConnectivityTimeout проверяет ограничение времени установки
// связи после перезапуска ICE.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestICERestartGetsConnectivityTimeout(t *testing.T) {
	const timeout = 600 * time.Millisecond
	f := newICERestartFixture(t, timeout)
	f.negotiate(t, false, false)
	f.waitConnected(t)
	time.Sleep(timeout + 100*time.Millisecond)
	deliver := f.negotiate(t, true, true)
	// Два такта сторожевого таймера в состоянии Checking после перезапуска.
	select {
	case <-f.peer.ctx.Done():
		t.Fatal("ICE restart interrupted before its connectivity timeout")
	case <-time.After(200 * time.Millisecond):
	}
	deliver()
	f.waitConnected(t)
}

// TestICEBudgetFollowsGeneration проверяет раздельный учёт лимита
// ICE-кандидатов для каждого поколения.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestICEBudgetFollowsGeneration(t *testing.T) {
	f := newICERestartFixture(t, 5*time.Second)
	f.negotiate(t, false, false)
	f.waitConnected(t)
	desc, err := f.client.LocalDescription().Unmarshal()
	if err != nil {
		t.Fatal(err)
	}
	oldUfrag, _ := desc.MediaDescriptions[0].Attribute("ice-ufrag")
	_, candidates := splitTrickleSDP(f.client.LocalDescription().SDP)
	if oldUfrag == "" || len(candidates) == 0 {
		t.Fatal("missing initial ICE parameters")
	}
	for range 128 {
		if err := f.m.ICE(t.Context(), f.peer.id, &candidates[0]); err != nil {
			t.Fatal(err)
		}
	}
	f.negotiate(t, false, false)
	if err := f.m.ICE(t.Context(), f.peer.id, nil); !errors.Is(err, media.ErrLimit) {
		t.Fatalf("same generation candidate limit: %v", err)
	}
	f.negotiate(t, true, false)
	f.waitConnected(t)
	stale := []pion.ICECandidateInit{
		{UsernameFragment: &oldUfrag},
		{Candidate: "candidate:1 1 udp 2130706431 127.0.0.1 12345 typ host ufrag " + oldUfrag},
	}
	for _, candidate := range stale {
		if err := f.m.ICE(t.Context(), f.peer.id, &candidate); err != nil {
			t.Fatal(err)
		}
	}
	_, candidates = splitTrickleSDP(f.client.LocalDescription().SDP)
	if len(candidates) == 0 {
		t.Fatal("missing restarted ICE candidate")
	}
	for i := range 128 {
		if err := f.m.ICE(t.Context(), f.peer.id, &candidates[0]); err != nil {
			t.Fatalf("new generation candidate %d: %v", i+1, err)
		}
	}
	if err := f.m.ICE(t.Context(), f.peer.id, nil); !errors.Is(err, media.ErrLimit) {
		t.Fatalf("restart candidate limit: %v", err)
	}

}

// TestCandidateGenerationUsesNegotiatedICETransport проверяет выбор поколения кандидатов trickle
// ICE по фактически согласованному транспорту Pion.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCandidateGenerationUsesNegotiatedICETransport(t *testing.T) {
	for _, tc := range []struct {
		name, group string
		session     bool
	}{
		{"session-level", "a=group:BUNDLE 1 0", true},
		{"bundle-master-second", "a=group:BUNDLE 1 0", false},
		{"first-section", "", false},
		{"multiple-group-attributes", "a=group:LS 0 1\r\na=group:BUNDLE 1 0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newICERestartFixture(t, 5*time.Second)
			if _, err := f.client.AddTransceiverFromKind(pion.RTPCodecTypeVideo, pion.RTPTransceiverInit{Direction: pion.RTPTransceiverDirectionRecvonly}); err != nil {
				t.Fatal(err)
			}
			offer, err := f.client.CreateOffer(nil)
			if err != nil {
				t.Fatal(err)
			}
			var lines []string
			section := 0
			for _, line := range strings.Split(offer.SDP, "\r\n") {
				switch {
				case strings.HasPrefix(line, "a=group:BUNDLE "):
					if tc.group != "" {
						lines = append(lines, tc.group)
					}
				case strings.HasPrefix(line, "m="):
					if section == 0 && tc.session {
						lines = append(lines, "a=ice-ufrag:sessionGeneration", "a=ice-pwd:sessionPasswordForLocalTest")
					}
					section++
					lines = append(lines, line)
				case strings.HasPrefix(line, "a=ice-ufrag:"):
					if section == 1 {
						lines = append(lines, "a=ice-ufrag:audioGeneration")
					} else {
						lines = append(lines, "a=ice-ufrag:videoGeneration")
					}
				default:
					lines = append(lines, line)
				}
			}
			if _, err := f.m.Offer(t.Context(), f.peer.id, uuid.NewString(), strings.Join(lines, "\r\n")); err != nil {
				t.Fatal(err)
			}
			transport := f.peer.pc.SCTP().Transport().ICETransport()
			var parameters pion.ICEParameters
			until := time.Now().Add(time.Second)
			for time.Now().Before(until) {
				parameters, err = transport.GetRemoteParameters()
				if err == nil && parameters.UsernameFragment != "" {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if err != nil || parameters.UsernameFragment == "" {
				t.Fatalf("missing applied ICE parameters: %v", err)
			}
			if err := f.m.ICE(t.Context(), f.peer.id, &pion.ICECandidateInit{UsernameFragment: &parameters.UsernameFragment}); err != nil {
				t.Fatal(err)
			}
			if f.peer.remoteICECount != 1 {
				t.Fatal("candidate for the negotiated transport was discarded")
			}
		})
	}
}
