// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// LaneConfig is the lane part of what both sides derive their tables from.
type LaneConfig struct {
	Lane            Lane
	PortStart       int
	PortEnd         int
	ClientPortStart int
	ClientPortEnd   int
	Addrs           int
	Ports           int
	ClientPorts     int
	Clients         int
}

// ConfigVersion is a stable digest of the pool and lane config. A change of
// any input, the effective sizing included, yields a new value, which starts a new epoch.
func ConfigVersion(spec Spec, lc LaneConfig, plan Sizing) string {
	var b strings.Builder
	for _, p := range spec.Prefixes {
		b.WriteString(p.String())
		b.WriteByte(',')
	}
	fmt.Fprintf(&b, "|%d|%d|%s|%s|%+v|%+v", spec.Ban6, spec.Ban4, spec.Canonical6, spec.Canonical4, lc, plan)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}
