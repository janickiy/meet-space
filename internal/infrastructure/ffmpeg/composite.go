// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package ffmpeg

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// OutputValidation содержит проверку сгенерированного медиаконтента с помощью ffprobe.
type OutputValidation struct {
	Duration      float64 `json:"duration"`
	VideoDuration float64 `json:"videoDuration"`
	AudioDuration float64 `json:"audioDuration"`
	VideoCodec    string  `json:"videoCodec"`
	AudioCodec    string  `json:"audioCodec"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	Size          int64   `json:"size"`
}

// concat публикует объединённые сегменты после проверки ошибок FFmpeg и контейнера.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - listPath: путь к перечню сегментов для FFmpeg.
//   - finalPath: путь к готовому медиафайлу.
//   - includeVideo: включать ли видеодорожку в итоговую запись.
func (p *PostProcessor) concat(ctx context.Context, listPath, finalPath string, includeVideo bool) (OutputValidation, error) {
	dir, err := os.MkdirTemp(filepath.Dir(finalPath), ".concat-*")
	if err != nil {
		return OutputValidation{}, err
	}
	defer os.RemoveAll(dir)
	staged := filepath.Join(dir, "final.mp4")
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "concat", "-safe", "0", "-i", listPath}
	if includeVideo {
		args = append(args, "-map", "0:v:0")
	}
	args = append(args, "-map", "0:a:0", "-c", "copy", "-movflags", "+faststart", staged)
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	var stderr logTail
	err = RunCommand(runCtx, p.ffmpegPath, args, nil, &stderr)
	cancel()
	if err != nil {
		return OutputValidation{}, fmt.Errorf("concat recording: %w: %s", err, stderr.String())
	}
	// FFmpeg может вернуть код 0 после ошибки чтения части сегмента. При
	// loglevel=error вывод содержит ошибки, а предупреждения о DTS исключены.
	if diagnostic := strings.TrimSpace(stderr.String()); diagnostic != "" {
		return OutputValidation{}, fmt.Errorf("concat recording reported an error: %s", diagnostic)
	}
	validated, err := p.validateOutput(ctx, staged, true, includeVideo)
	if err != nil {
		return OutputValidation{}, err
	}
	if err := ctx.Err(); err != nil {
		return OutputValidation{}, err
	}
	if err := os.Rename(staged, finalPath); err != nil {
		return OutputValidation{}, fmt.Errorf("publish finalized recording: %w", err)
	}
	return validated, nil
}

// ValidateOutput проверяет, что сгенерированный медиаконтент не пуст и его можно
// проанализировать.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - path: Проверенный путь к локальной файловой системе или объекту.
//   - requireAudio: Должен ли итоговый медиаконтент содержать аудиопоток.
//
// @returns:
//   - result1: Проверка результата вывода.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (p *PostProcessor) ValidateOutput(ctx context.Context, path string, requireAudio bool) (OutputValidation, error) {
	return p.validateOutput(ctx, path, requireAudio, true)
}

// validateOutput проверяет сгенерированный медиафайл, прежде чем он будет признан успешно
// обработанным.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - path: Проверенный путь к локальной файловой системе или объекту.
//   - requireAudio: Должен ли итоговый медиаконтент содержать аудиопоток.
//   - requireVideo: Должен ли результирующий медиафайл содержать видеопоток.
//
// @returns:
//   - result1: Проверка результата вывода.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (p *PostProcessor) validateOutput(ctx context.Context, path string, requireAudio, requireVideo bool) (OutputValidation, error) {
	result := OutputValidation{}
	info, err := os.Stat(path)
	if err != nil {
		return result, err
	}
	result.Size = info.Size()
	if info.Size() < 1024 {
		return result, fmt.Errorf("recording output is too small")
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	data, err := runBounded(runCtx, p.ffprobePath, "-v", "error", "-show_entries", "format=duration,format_name:stream=codec_type,codec_name,duration,width,height", "-of", "json", path)
	if err != nil {
		return result, fmt.Errorf("probe recording output: %w", err)
	}
	var probe struct {
		Format struct {
			Duration string `json:"duration"`
			Name     string `json:"format_name"`
		} `json:"format"`
		Streams []struct {
			Type     string `json:"codec_type"`
			Codec    string `json:"codec_name"`
			Duration string `json:"duration"`
			Width    int    `json:"width"`
			Height   int    `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return result, err
	}
	result.Duration, _ = strconv.ParseFloat(probe.Format.Duration, 64)
	if !strings.Contains(probe.Format.Name, "mp4") || result.Duration <= 0 || math.IsInf(result.Duration, 0) || math.IsNaN(result.Duration) {
		return result, fmt.Errorf("invalid MP4 duration or container")
	}
	for _, stream := range probe.Streams {
		duration, _ := strconv.ParseFloat(stream.Duration, 64)
		switch stream.Type {
		case "video":
			result.VideoCodec = stream.Codec
			result.VideoDuration = duration
			result.Width = stream.Width
			result.Height = stream.Height
		case "audio":
			result.AudioCodec = stream.Codec
			result.AudioDuration = duration
		}
	}
	if requireVideo && (result.VideoCodec != "h264" || result.Width <= 0 || result.Height <= 0 || result.VideoDuration <= 0) {
		return result, fmt.Errorf("composite output lacks valid H.264 video")
	}
	if requireAudio && (result.AudioCodec != "aac" || result.AudioDuration <= 0) {
		return result, fmt.Errorf("composite output lacks valid AAC audio")
	}
	if !requireVideo && result.VideoCodec != "" {
		return result, fmt.Errorf("audio output unexpectedly contains video")
	}
	if requireVideo && result.AudioDuration > 0 && math.Abs(result.VideoDuration-result.AudioDuration) > 0.35 {
		return result, fmt.Errorf("composite A/V duration mismatch: video %.3fs audio %.3fs", result.VideoDuration, result.AudioDuration)
	}
	return result, nil
}
