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
	"fmt"
	"os"
	"path/filepath"
)

// FinalizeAudio преобразует записанные входные данные в ограниченный аудиоконтент, необходимый
// для последующей обработки.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - dir: Проверенный локальный каталог.
//
// @returns:
//   - result1: Результирующий результат.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func (p *PostProcessor) FinalizeAudio(ctx context.Context, dir string) (Result, error) {
	paths, err := findSegments(dir)
	if err != nil {
		return Result{}, err
	}
	if err := p.checkSegments(ctx, paths); err != nil {
		return Result{}, err
	}
	if len(paths) == 0 {
		return Result{}, fmt.Errorf("no audio segments")
	}
	list := filepath.Join(dir, "concat.txt")
	if err = writeConcatList(list, paths); err != nil {
		return Result{}, err
	}
	final := filepath.Join(dir, "final.mp4")
	validated, err := p.concat(ctx, list, final, false)
	if err != nil {
		return Result{}, err
	}
	stat, err := os.Stat(final)
	if err != nil {
		return Result{}, err
	}
	sum, err := checksumSHA256(final)
	if err != nil {
		return Result{}, err
	}
	segments, err := segmentInfos(paths)
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	duration := int(validated.Duration + 0.5)
	return Result{FinalPath: final, FinalSizeBytes: stat.Size(), FinalChecksum: sum, DurationSec: duration, Segments: segments}, nil
}
