// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package ffmpeg

import (
	"bytes"
	"context"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFinalizeRejectsUnreadableCompletedSegment проверяет отказ сборки записи при нечитаемом
// завершённом сегменте в середине.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestFinalizeRejectsUnreadableCompletedSegment(t *testing.T) {
	for _, audio := range []bool{false, true} {
		mode := "composite"
		if audio {
			mode = "audio"
		}
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			// Три завершённых сегмента, средний не проходит ffprobe.
			for _, name := range []string{"segment_000000.mp4", "segment_000001.mp4", "segment_000002.mp4"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			probe := filepath.Join(dir, "ffprobe")
			if err := os.WriteFile(probe, []byte("#!/bin/sh\ncase \"$*\" in *segment_000001.mp4) exit 1;; esac\nprintf '%s' '{\"format\":{\"duration\":\"1\"}}'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			p := NewPostProcessor(filepath.Join(dir, "ffmpeg"))
			var err error
			if audio {
				_, err = p.FinalizeAudio(context.Background(), dir)
			} else {
				_, err = p.FinalizeComposite(context.Background(), dir)
			}
			if err == nil || !strings.Contains(err.Error(), "segment_000001.mp4") {
				t.Fatalf("missing damaged segment name: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "concat.txt")); !os.IsNotExist(err) {
				t.Fatal("prepared incomplete recording for concatenation")
			}
		})
	}
}

// TestFinalizeRejectsTruncatedSegmentWithIntactHeader проверяет отклонение обрезанного
// сегмента с корректным заголовком.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestFinalizeRejectsTruncatedSegmentWithIntactHeader(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("requires FFmpeg and ffprobe")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("requires FFmpeg and ffprobe")
	}
	p := NewPostProcessor(ffmpeg)
	dir := t.TempDir()
	path := filepath.Join(dir, "segment_000000.mp4")
	runFixtureFFmpeg(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=s=176x144:r=15",
		"-f", "lavfi", "-i", "sine=sample_rate=48000", "-t", "2", "-c:v", "libx264",
		"-threads", "1", "-c:a", "aac", "-movflags", "+faststart", path)
	valid, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	middle := filepath.Join(dir, "segment_000001.mp4")
	if err := os.WriteFile(middle, valid, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "segment_000002.mp4"), valid, 0600); err != nil {
		t.Fatal(err)
	}
	modes := []struct {
		name     string
		finalize func(context.Context, string) (Result, error)
	}{
		{"composite", p.FinalizeComposite},
		{"audio", p.FinalizeAudio},
	}
	for _, mode := range modes {
		t.Run(mode.name+"/healthy", func(t *testing.T) {
			got, err := mode.finalize(t.Context(), dir)
			if err != nil || len(got.Segments) != 3 || got.DurationSec != 6 {
				t.Fatalf("healthy segments: got %+v, err %v", got, err)
			}
		})
	}
	if err := os.Truncate(middle, int64(len(valid)*2/3)); err != nil {
		t.Fatal(err)
	}
	if duration, err := p.durationFloat(t.Context(), middle); err != nil || duration != 2 {
		t.Fatalf("fixture must pass duration probe: duration %.3f, err %v", duration, err)
	}
	finalPath := filepath.Join(dir, "final.mp4")
	prior, err := os.ReadFile(finalPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range modes {
		t.Run(mode.name+"/truncated", func(t *testing.T) {
			if got, err := mode.finalize(t.Context(), dir); err == nil {
				t.Errorf("truncated source accepted as a %d-second output with %d complete segments", got.DurationSec, len(got.Segments))
			}
			current, err := os.ReadFile(finalPath)
			if err != nil || !bytes.Equal(current, prior) {
				t.Fatalf("failed attempt replaced the completed file: %v", err)
			}
		})
	}
}

// TestPreviewRetryReplacesExistingCoverForShortVideo проверяет замену обложки короткого видео при
// повторном создании предпросмотра.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPreviewRetryReplacesExistingCoverForShortVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("requires FFmpeg")
	}
	p := NewPostProcessor(ffmpeg)
	dir := t.TempDir()
	final, cover := filepath.Join(dir, "short.mp4"), filepath.Join(dir, "preview.jpg")
	runFixtureFFmpeg(t, ffmpeg, "-f", "lavfi", "-i", "color=c=red:s=64x64:r=10",
		"-t", "0.4", "-c:v", "libx264", "-threads", "1", final)
	runFixtureFFmpeg(t, ffmpeg, "-f", "lavfi", "-i", "color=c=blue:s=64x64",
		"-frames:v", "1", "-update", "1", cover)
	if err := p.preview(t.Context(), final, cover); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(cover)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	frame, err := jpeg.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	pixel := color.NRGBAModel.Convert(frame.At(16, 16)).(color.NRGBA)
	if pixel.R < 200 || pixel.B > 50 {
		t.Fatalf("cover did not contain a red video frame: %+v", pixel)
	}
}

// runFixtureFFmpeg запускает FFmpeg с аргументами для подготовки тестовых медиафайлов.
//
// @Parameters:
//   - t: Объект вызывающего теста для регистрации ошибок.
//   - ffmpeg: Путь к исполняемому файлу FFmpeg.
//   - args: Параметры запуска FFmpeg.
func runFixtureFFmpeg(t *testing.T, ffmpeg string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), ffmpeg, append([]string{"-v", "error", "-nostdin", "-y"}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("prepare FFmpeg fixture: %v: %s", err, output)
	}
}

// TestOnlyIncompleteSegmentsAreSkipped проверяет пропуск только незавершённых
// сегментов при сборке записи.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestOnlyIncompleteSegmentsAreSkipped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "segment_000001.partial.mp4"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	paths, err := findSegments(dir)
	if err != nil || len(paths) != 0 {
		t.Fatalf("temporary segment should be ignored: %v, %v", paths, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "segment_000002.mp4"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := findSegments(dir); err == nil {
		t.Fatal("empty completed segment accepted")
	}
}

// TestConcatUsesListDirectoryForRelativeStorage проверяет разрешение относительных путей
// от каталога списка сегментов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestConcatUsesListDirectoryForRelativeStorage(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := filepath.Join("record data", "test")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(dir, "concat.txt")
	if err := writeConcatList(list, []string{filepath.Join(dir, "segment_000000.mp4")}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "file 'segment_000000.mp4'\n" {
		t.Fatalf("entry not relative to the concat list: %s", raw)
	}
}
