// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package operations

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestDiskBlockUnitUsesFragmentSize проверяет выбор размера фрагмента файловой системы и запасного
// размера блока при подсчёте места.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDiskBlockUnitUsesFragmentSize(t *testing.T) {
	stat := unix.Statfs_t{Bsize: 1 << 20, Frsize: 4096}
	if got := diskBlockUnit(stat); got != 4096 {
		t.Fatalf("fragment size = %d, want 4096", got)
	}
	stat.Frsize = 0
	if got := diskBlockUnit(stat); got != 1<<20 {
		t.Fatalf("fallback block size = %d, want %d", got, 1<<20)
	}
}
