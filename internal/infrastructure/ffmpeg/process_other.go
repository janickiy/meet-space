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

// CommandContext использует штатный механизм отмены для остальных платформ.
func configureProcessGroup(*exec.Cmd) func() { return func() {} }
