// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

//go:build !linux

package controller

import "syscall"

// bindToDevice has no equivalent off Linux, where kernel AWG outbounds do not exist.
func bindToDevice(string) func(network, address string, c syscall.RawConn) error { return nil }
