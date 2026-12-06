// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package addrpool holds the vendor-neutral address pool model: prefixes,
// ban units, lane and pick modes, and the deterministic Pick/epoch derivation.
package addrpool

import (
	"fmt"
	"net/netip"
	"strings"
)

// Lane is how a server inbound accepts and answers traffic sent to pool addresses.
type Lane string

const (
	LaneHop       Lane = "hop"
	LaneMirror    Lane = "mirror"
	LaneCanonical Lane = "canonical"
	LaneSpray     Lane = "spray"
)

// Mode is how a client chooses the path of its packets.
type Mode string

const (
	PickPacket   Mode = "packet"
	PickInterval Mode = "interval"
	PickSession  Mode = "session"
	PickMirror   Mode = "mirror"
)

// Item sources.
const (
	SourceStatic = "static"
	SourceTunnel = "tunnel"
)

// Item is one pool member: a static prefix or every prefix of one tunnel.
type Item struct {
	Source   string `json:"source"`
	Prefix   string `json:"prefix,omitempty"`
	TunnelId int    `json:"tunnelId,omitempty"`
}

// Spec is a pool with its items already resolved to concrete prefixes.
type Spec struct {
	Prefixes   []netip.Prefix
	Ban6       int
	Ban4       int
	Canonical6 netip.Addr
	Canonical4 netip.Addr
}

// Lanes lists every lane in display order.
func Lanes() []Lane { return []Lane{LaneHop, LaneMirror, LaneCanonical, LaneSpray} }

// ValidLane reports whether l is a known lane.
func ValidLane(l Lane) bool {
	for _, k := range Lanes() {
		if k == l {
			return true
		}
	}
	return false
}

// ValidatePickLane rejects a lane and pick that cannot work together.
func ValidatePickLane(l Lane, p Mode) error {
	if !ValidLane(l) {
		return fmt.Errorf("unknown lane %q", l)
	}
	switch p {
	case PickPacket, PickInterval, PickSession, PickMirror:
	default:
		return fmt.Errorf("unknown pick %q", p)
	}
	switch {
	case l == LaneHop && p == PickPacket:
		return fmt.Errorf("pick packet cannot be used with lane hop: every packet would open a conntrack entry")
	case l == LaneMirror && p != PickMirror, p == PickMirror && l != LaneMirror:
		return fmt.Errorf("pick mirror and lane mirror go together")
	}
	return nil
}

// ClassALane reports whether clients without own rules can use the lane.
func ClassALane(l Lane) bool { return l == LaneHop }

// NormalizeBan returns the ban length for the family: 0 is the default, any /1../128 (/1../32
// for IPv4) is valid. A prefix longer than the ban is one unit, so no further check is needed.
func NormalizeBan(bits int, v6 bool) (int, error) {
	max, def := 32, 32
	if v6 {
		max, def = 128, 64
	}
	switch {
	case bits == 0:
		return def, nil
	case bits < 1 || bits > max:
		return 0, fmt.Errorf("ban unit /%d must be between /1 and /%d", bits, max)
	}
	return bits, nil
}

// ParsePrefix parses a pool prefix, masked to its network.
func ParsePrefix(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("prefix %q: %w", s, err)
	}
	return p.Masked(), nil
}
