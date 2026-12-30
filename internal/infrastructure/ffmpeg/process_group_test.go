// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

//go:build unix

package ffmpeg

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestCancelStopsEncoderDescendant проверяет остановку дочернего кодировщика даже при успешном
// завершении обёртки и закрытии каналов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestCancelStopsEncoderDescendant(t *testing.T) {
	for _, tc := range []struct {
		name, wrapper, redirect string
		cancel, wantSuccess     bool
	}{
		{name: "cancelled", wrapper: "wait", cancel: true},
		{name: "wrapper-exited", wrapper: "exit 0"},
		{name: "wrapper-succeeded", wrapper: "exit 0", redirect: " >/dev/null 2>&1", wantSuccess: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			live := filepath.Join(dir, "child")
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := runBounded(ctx, "sh", "-c", `trap 'exit 1' TERM
 sh -c 'trap "" TERM; echo $$ > "$1"; exec sleep 15' child "$1"`+tc.redirect+` &
 while [ ! -s "$1" ]; do sleep 0.01; done
 `+tc.wrapper, "wrapper", live)
				done <- err
			}()
			var pid int
			for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
				raw, _ := os.ReadFile(live)
				pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
				if pid > 0 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if pid <= 0 {
				t.Fatal("encoder child did not start")
			}
			defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
			if tc.cancel {
				cancel()
			}
			if err := <-done; (err == nil) != tc.wantSuccess {
				t.Fatalf("unexpected wrapper result: %v (want success %t)", err, tc.wantSuccess)
			}
			for until := time.Now().Add(time.Second); time.Now().Before(until); {
				if encoderChildExited(pid) {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("encoder child survived the finished command")
		})
	}
}

// encoderChildExited определяет, завершился ли дочерний процесс кодировщика.
//
// @Parameters:
//   - pid: Идентификатор проверяемого процесса.
func encoderChildExited(pid int) bool {
	if syscall.Kill(pid, 0) == syscall.ESRCH {
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}
	// Linux leaves an exited orphan visible as a zombie until PID 1 reaps it.
	// A container's PID 1 may never reap it even though it has stopped running.
	status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	return err == nil && bytes.Contains(status, []byte("\nState:\tZ"))
}
