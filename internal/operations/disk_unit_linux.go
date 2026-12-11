// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package operations

import "golang.org/x/sys/unix"

// Счётчики блоков Linux выражены во фрагментах. Размер блока ввода-вывода
// служит запасным значением для файловых систем без отдельного размера фрагмента.
func diskBlockUnit(stat unix.Statfs_t) uint64 {
	if stat.Frsize > 0 {
		return uint64(stat.Frsize)
	}
	return uint64(stat.Bsize)
}
