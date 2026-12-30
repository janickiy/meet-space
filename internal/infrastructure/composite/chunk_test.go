// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package composite

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/media"
)

type blockedCompositorInput struct {
	*bytes.Reader
	consumed chan struct{}
}

// TestArgumentsAudioMix проверяет нумерацию входов FFmpeg и смещения звука во всех режимах записи.
//
// @Parameters:
//   - t: средства запуска подтестов и проверки аргументов.
func TestArgumentsAudioMix(t *testing.T) {
	c := NewComposer("", 320, 240, 20, 1)
	sources := []Source{
		{Track: media.Track{ID: "screen", Kind: media.KindVideo, Source: media.SourceVideoScreen}, File: "screen.webm", End: 3},
		{Track: media.Track{ID: "mic", Kind: media.KindAudio}, File: "mic.ogg", Offset: 0.1236},
		{Track: media.Track{ID: "sound", Kind: media.KindAudio}, File: "sound.ogg", Offset: -0.321},
	}
	for _, tc := range []struct {
		mode   string
		inputs []string
		mix    string
	}{
		{"composite", []string{"screen.webm", "mic.ogg", "sound.ogg"}, "[silence][a1][a2]"},
		{"screen_focus", []string{"screen.webm", "mic.ogg", "sound.ogg"}, "[silence][a1][a2]"},
		{"audio_only", []string{"mic.ogg", "sound.ogg"}, "[silence][a0][a1]"},
		{"individual_tracks", []string{"mic.ogg", "sound.ogg"}, "[silence][a0][a1]"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			args, err := c.Arguments("capture", Chunk{Mode: tc.mode, Duration: 3, Sources: sources}, "out.mp4")
			if err != nil {
				t.Fatal(err)
			}
			var inputs []string
			var graph string
			for i, arg := range args {
				switch arg {
				case "-i":
					inputs = append(inputs, filepath.Base(args[i+1]))
				case "-filter_complex":
					graph = args[i+1]
				}
			}
			if !slices.Equal(inputs, tc.inputs) {
				t.Fatalf("inputs %v, want %v", inputs, tc.inputs)
			}
			for _, filter := range []string{
				"atrim=start=0.000000,asetpts=PTS-STARTPTS,adelay=124:all=1",
				"atrim=start=0.321000,asetpts=PTS-STARTPTS,adelay=0:all=1",
				tc.mix + "amix=inputs=3:duration=first",
			} {
				if !strings.Contains(graph, filter) {
					t.Errorf("missing %q in %s", filter, graph)
				}
			}
		})
	}
}

// TestArgumentsWithoutAudio проверяет непрерывность звука в отсутствие активных микрофонов.
//
// @Parameters:
//   - t: средства проверки аргументов FFmpeg.
func TestArgumentsWithoutAudio(t *testing.T) {
	c := NewComposer("", 320, 240, 20, 1)
	for _, mode := range []string{"composite", "audio_only"} {
		args, err := c.Arguments("capture", Chunk{Mode: mode, Duration: 2}, "out.mp4")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(args, " "), "atrim=duration=2.000000[silence];[silence]amix=inputs=1:duration=first") {
			t.Errorf("%s: expected one silent track, got %v", mode, args)
		}
	}
}

// TestRecoverRequiresRegularCompletedFiles проверяет восстановление фрагмента записи только из
// завершённых обычных файлов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecoverRequiresRegularCompletedFiles(t *testing.T) {
	for _, entry := range []string{"manifest", "source", "sources", "segment", "partial output", "partial source"} {
		t.Run(entry, func(t *testing.T) {
			dir := t.TempDir()
			manifest := filepath.Join(dir, "chunk_000000.json")
			sources := filepath.Join(dir, "sources")
			synthetic := filepath.Join(dir, "fixture")
			if err := os.Mkdir(synthetic, 0700); err != nil {
				t.Fatal(err)
			}
			original := filepath.Join(synthetic, "sample.ogg")

			// write записывает файл для проверки восстановления фрагмента записи.
			//
			// @Parameters:
			//   - path: Путь к файлу.
			//   - data: Содержимое файла.
			write := func(path string, data []byte) {
				t.Helper()
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}

			// link создаёт символическую ссылку для проверки восстановления фрагмента записи.
			//
			// @Parameters:
			//   - from: Целевой путь ссылки.
			//   - to: Путь создаваемой ссылки.
			link := func(from, to string) {
				t.Helper()
				if err := os.Symlink(from, to); err != nil {
					t.Fatal(err)
				}
			}
			write(original, make([]byte, 2048))
			if entry == "sources" {
				link(synthetic, sources)
			} else if err := os.Mkdir(sources, 0700); err != nil {
				t.Fatal(err)
			}
			name := "sample.ogg"
			switch entry {
			case "source":
				link(original, filepath.Join(sources, name))
			case "partial source":
				name = "sample.partial.ogg"
				write(filepath.Join(sources, name), []byte("fixture"))
			case "segment":
				link(original, filepath.Join(dir, "segment_000000.mp4"))
			case "partial output":
				link(original, filepath.Join(dir, "segment_000000.mp4.partial.mp4"))
			}
			if entry != "source" && entry != "sources" && entry != "partial source" {
				write(filepath.Join(sources, name), []byte("fixture"))
			}
			raw, err := json.Marshal(Chunk{Duration: 1, Sources: []Source{{File: name}}})
			if err != nil {
				t.Fatal(err)
			}
			if entry == "manifest" {
				target := filepath.Join(synthetic, "manifest.json")
				write(target, raw)
				link(target, manifest)
			} else {
				write(manifest, raw)
			}
			c := NewComposer(filepath.Join(dir, "unused-encoder"), 320, 240, 5, 1)
			if err := c.Recover(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "invalid") {
				t.Fatalf("expected file validation before the encoder, got %v", err)
			}
		})
	}
}

// Close закрывает сигнальный канал о завершении чтения потока.
func (r *blockedCompositorInput) Close() error { close(r.consumed); return nil }

// TestBacklogPreservesCompletedChunk проверяет остановку захвата при переполнении очереди и
// сохранность завершённого фрагмента.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestBacklogPreservesCompletedChunk(t *testing.T) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	const tick = 500 * time.Millisecond
	for i := range 18 {
		kind := "ping"
		if i == 0 {
			kind = "hello"
		}
		if err := enc.Encode(media.EgressFrame{Type: kind, Sequence: uint64(i + 1), CapturedAt: 1 + int64(i)*int64(tick)}); err != nil {
			t.Fatal(err)
		}
	}
	input := &blockedCompositorInput{bytes.NewReader(buf.Bytes()), make(chan struct{})}
	c := NewComposer("false", 320, 240, 5, 1)
	c.slots <- struct{}{} // Имитируем занятую единственную ячейку кодировщика.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() { done <- c.Capture(ctx, ctx, input, dir, CaptureOptions{SegmentDuration: time.Second}) }()
	select {
	case <-input.consumed:
	case <-ctx.Done():
		t.Fatal("capture did not stop at the queue limit")
	}
	<-c.slots
	if err := <-done; err == nil || !strings.Contains(err.Error(), "backlog") {
		t.Fatalf("expected queue overflow: %v", err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "chunk_*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("missing completed chunks: %v", err)
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var chunk Chunk
		if err := json.Unmarshal(raw, &chunk); err != nil {
			t.Fatal(err)
		}
		if chunk.Duration != 1 {
			t.Errorf("%s: saved %.2fs of a completed 1s chunk", filepath.Base(path), chunk.Duration)
		}
	}
}

// TestComposeFailureReleasesIdleEgress проверяет освобождение простаивающего HTTP-потока
// медиа после отказа кодировщика.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestComposeFailureReleasesIdleEgress(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "encoder-failed")
	script := filepath.Join(dir, "encoder")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+ready+"'\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	c := NewComposer(script, 320, 240, 5, 1)
	r, w := io.Pipe()
	defer w.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Capture(ctx, ctx, r, dir, CaptureOptions{SegmentDuration: time.Second}) }()
	for i, kind := range []string{"hello", "ping"} {
		if err := json.NewEncoder(w).Encode(media.EgressFrame{Type: kind, Sequence: uint64(i + 1), CapturedAt: 1 + int64(i)*int64(time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("encoder did not start")
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "compose segment") {
			t.Fatalf("missing FFmpeg error: %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		w.Close()
		<-done
		t.Fatal("failed encoder left capture waiting for the next egress frame")
	}
}

// TestAudioHeaderFailureStopsSourceCreation проверяет остановку подготовки источника при
// ошибке записи аудиозаголовка. В Linux файл /dev/full позволяет успешно открыть и закрыть
// поток, но отклоняет запись.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAudioHeaderFailureStopsSourceCreation(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("requires /dev/full")
	}
	dir := t.TempDir()
	sources := filepath.Join(dir, "sources")
	if err := os.Mkdir(sources, 0700); err != nil {
		t.Fatal(err)
	}
	track := media.EgressTrack{Track: media.Track{ID: "audio", Kind: media.KindAudio}, Channels: 1, ClockRate: 48000}
	if err := os.Symlink("/dev/full", filepath.Join(sources, "000000_audio.ogg")); err != nil {
		t.Fatal(err)
	}
	writer, err := newSourceWriterState(dir, 0, track, nil)
	if err == nil || writer != nil {
		t.Fatal("failed Ogg header returned an active source")
	}
}
