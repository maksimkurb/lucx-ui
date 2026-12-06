// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

//go:build unix

package spraysnippet

import (
	"os/exec"
	"syscall"
	"time"
)

// ownGroup puts cmd in its own process group so settle can see what it left behind.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// settle waits for every process the installer started to exit, then kills stragglers,
// so nothing keeps writing into the temp dir after the test.
func settle(cmd *exec.Cmd) {
	pgid := cmd.Process.Pid
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if syscall.Kill(-pgid, 0) != nil {
			return
		}
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}
