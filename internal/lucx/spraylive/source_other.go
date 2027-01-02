//go:build !linux

// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0
package spraylive

import (
	"errors"

	"golang.org/x/net/bpf"
)

func openSource([]bpf.RawInstruction) (source, error) {
	return nil, errors.New("the live map needs Linux")
}
