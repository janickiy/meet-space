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
	"io"
	"os/exec"
	"time"

	"github.com/janickiy/meet-space/internal/operations"
)

// runBounded запускает внешний процесс с возможностью отмены и ограничением вывода
// диагностических данных.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - binary: Путь к настроенному внешнему исполняемому файлу.
//   - args: Аргументы командной строки, процесса или протокола.
//
// @returns:
//   - result1: Собранные байтовые значения.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func runBounded(ctx context.Context, binary string, args ...string) ([]byte, error) {
	output := &logTail{}
	err := RunCommand(ctx, binary, args, output, output)
	return []byte(output.String()), err
}

// RunCommand выполняет FFmpeg или ffprobe с общим учётом процессов и ограниченным ожиданием
// остановки.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - binary: путь или имя исполняемого файла.
//   - args: аргументы запуска исполняемого файла.
//   - stdout: получатель стандартного вывода команды.
//   - stderr: получатель диагностического вывода команды.
func RunCommand(ctx context.Context, binary string, args []string, stdout, stderr io.Writer) error {
	started := time.Now()
	operations.FFmpegActive(1)
	defer func() { operations.FFmpegActive(-1); operations.Observe("ffmpeg", time.Since(started).Seconds()) }()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 3 * time.Second
	finish := configureProcessGroup(cmd)
	err := cmd.Run()
	finish()
	if err != nil {
		operations.Event("ffmpeg_failed")
	}
	return err
}
