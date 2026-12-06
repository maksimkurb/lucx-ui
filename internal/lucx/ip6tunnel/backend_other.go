//go:build !linux

// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"errors"
	"net/netip"
)

type unsupportedBackend struct{}

func newBackend() backend { return unsupportedBackend{} }

func (unsupportedBackend) ensure(Config) (netip.Addr, error) {
	return netip.Addr{}, errors.New("IPv6 tunnels need Linux")
}
func (unsupportedBackend) remove(int) {}
func (unsupportedBackend) probe(Config) ProbeResult {
	return ProbeResult{Detail: "unsupported platform"}
}
func (unsupportedBackend) ensureLocal([]netip.Addr) error      { return nil }
func (unsupportedBackend) sweep(_, _ map[int]bool)             {}
func (unsupportedBackend) ensureEgress(Config) (string, error) { return "", nil }
func (unsupportedBackend) dropEgress(int)                      {}
