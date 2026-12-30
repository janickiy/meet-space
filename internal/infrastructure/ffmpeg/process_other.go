// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

//go:build !unix

package ffmpeg

import "os/exec"

// configureProcessGroup сохраняет стандартную отмену через CommandContext на платформах без
// поддержки групп процессов Unix.
//
// @Parameters:
//   - arg1: запускаемая команда.
func configureProcessGroup(*exec.Cmd) func() { return func() {} }
