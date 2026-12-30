// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

//go:build !linux

package operations

import "golang.org/x/sys/unix"

// diskBlockUnit возвращает размер блока файловой системы для пересчёта дискового пространства в
// байты.
//
// @Parameters:
//   - stat: статистика файловой системы, полученная через statfs.
func diskBlockUnit(stat unix.Statfs_t) uint64 {
	return uint64(stat.Bsize)
}
