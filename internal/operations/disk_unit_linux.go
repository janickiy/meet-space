// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package operations

import "golang.org/x/sys/unix"

// diskBlockUnit определяет размер фрагмента для счётчиков диска Linux, используя размер блока
// ввода-вывода как запасной вариант.
//
// @Parameters:
//   - stat: статистика файловой системы, полученная через statfs.
func diskBlockUnit(stat unix.Statfs_t) uint64 {
	if stat.Frsize > 0 {
		return uint64(stat.Frsize)
	}
	return uint64(stat.Bsize)
}
