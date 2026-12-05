// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"sort"
)

// Sizing limits of the dynamic derivation.
const (
	MinAddrs        = 16
	MaxAddrs        = 1024
	MaxPorts        = 1024
	MinClientPorts  = 16
	MaxClientPorts  = 4096
	addrsPerUnit    = 4
	clientPortsEach = 4
)

// Sizing is how many addresses, server ports and client source ports a table set holds.
type Sizing struct {
	Addrs       int
	Ports       int
	ClientPorts int
}

// SizingInput is everything the sizes derive from; a non-zero Override field wins.
type SizingInput struct {
	Units          uint64
	Clients        int
	ServerPorts    int
	ClientPortSpan int
	Override       Sizing
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }

// Plan derives the sizes: addresses follow the ban units (a few per unit), server ports follow
// the lane range, client ports follow the client count and fit half of the client range.
func Plan(in SizingInput) Sizing {
	units := int(min(in.Units, 1<<20))
	s := Sizing{
		Addrs:       clamp(units*addrsPerUnit, MinAddrs, MaxAddrs),
		Ports:       clamp(in.ServerPorts, 1, MaxPorts),
		ClientPorts: clamp(max(in.Clients, 1)*clientPortsEach, MinClientPorts, MaxClientPorts),
	}
	if half := in.ClientPortSpan / 2; half > 0 {
		s.ClientPorts = min(s.ClientPorts, half)
	}
	if in.Override.Addrs > 0 {
		s.Addrs = min(in.Override.Addrs, 4*MaxAddrs)
	}
	if in.Override.Ports > 0 {
		s.Ports = min(in.Override.Ports, max(in.ServerPorts, 1))
	}
	if in.Override.ClientPorts > 0 {
		s.ClientPorts = in.Override.ClientPorts
		if half := in.ClientPortSpan / 2; half > 0 {
			s.ClientPorts = min(s.ClientPorts, half)
		}
	}
	return s
}

// FamilyTables is the derived data of one address family for one epoch.
type FamilyTables struct {
	Canonical   netip.Addr
	Addrs       []netip.Addr
	Ports       []uint16
	ClientPorts []uint16
	// S2A and S2P map a client source port to the server address and port it stands for.
	S2A map[uint16]netip.Addr
	S2P map[uint16]uint16
}

// Tables is everything both sides derive from (config version, epoch).
type Tables struct {
	Epoch   int
	Version string
	V6      FamilyTables
	V4      FamilyTables
}

func seedOf(version string, epoch int, family string) uint64 {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", version, epoch, family)))
	return binary.BigEndian.Uint64(sum[:8])
}

// ClientHalf is the part of the client source-port range epoch uses; even and odd epochs are disjoint.
func ClientHalf(lc LaneConfig, epoch int) (lo, hi int) {
	span := lc.ClientPortEnd - lc.ClientPortStart + 1
	half := span / 2
	if epoch%2 == 0 {
		return lc.ClientPortStart, lc.ClientPortStart + half - 1
	}
	return lc.ClientPortStart + half, lc.ClientPortStart + 2*half - 1
}

func pickPorts(seed uint64, lo, hi, n int) []uint16 {
	if hi < lo || n <= 0 {
		return nil
	}
	r := newRand(seed)
	idx := distinctIndexes(r, uint64(hi-lo+1), n)
	out := make([]uint16, len(idx))
	for i, v := range idx {
		out[i] = uint16(lo + int(v))
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out
}

// Derive builds the tables of one epoch. The same inputs give the same tables on every machine.
func Derive(spec Spec, lc LaneConfig, plan Sizing, epoch int) Tables {
	version := ConfigVersion(spec, lc, plan)
	t := Tables{Epoch: epoch, Version: version}
	for _, v6 := range []bool{true, false} {
		fs := spec.Family(v6)
		if len(fs.Prefixes) == 0 {
			continue
		}
		name := map[bool]string{true: "v6", false: "v4"}[v6]
		seed := seedOf(version, epoch, name)
		ft := FamilyTables{Canonical: spec.Canonical4}
		if v6 {
			ft.Canonical = spec.Canonical6
		}
		fp := plan
		if units := fs.Units(); units < uint64(fp.Addrs) && !v6 {
			fp.Addrs = max(int(units), 1)
		}
		ft.Addrs = Pick(fs, fp.Addrs, seed)
		ft.Ports = pickPorts(seed^0x1111, lc.PortStart, lc.PortEnd, plan.Ports)
		if lc.Lane == LaneMirror && lc.ClientPortEnd > lc.ClientPortStart {
			lo, hi := ClientHalf(lc, epoch)
			ft.ClientPorts = pickPorts(seed^0x2222, lo, hi, plan.ClientPorts)
			ft.S2A = make(map[uint16]netip.Addr, len(ft.ClientPorts))
			ft.S2P = make(map[uint16]uint16, len(ft.ClientPorts))
			r := newRand(seed ^ 0x3333)
			for _, cp := range ft.ClientPorts {
				ft.S2A[cp] = ft.Addrs[r.IntN(len(ft.Addrs))]
				ft.S2P[cp] = ft.Ports[r.IntN(len(ft.Ports))]
			}
		}
		if v6 {
			t.V6 = ft
		} else {
			t.V4 = ft
		}
	}
	return t
}

// EffectiveEpoch is the lane epoch at time now (unix seconds): the stored epoch plus the periods elapsed since it started.
func EffectiveEpoch(epoch int, start int64, period int, now int64) int {
	if period <= 0 || now <= start {
		return epoch
	}
	return epoch + int((now-start)/int64(period))
}

// MinEpochPeriod keeps timed epochs longer than twice the router refetch interval (10 minutes).
const MinEpochPeriod = 1200

// Digest is a short fingerprint of the derived tables of an epoch. A node publishes it so a master
// that derives different tables (a different build) can warn instead of silently breaking paths.
func Digest(spec Spec, lc LaneConfig, plan Sizing, epoch int) string {
	t := Derive(spec, lc, plan, epoch)
	h := sha256.New()
	for _, ft := range []FamilyTables{t.V6, t.V4} {
		fmt.Fprintf(h, "c=%s;", ft.Canonical)
		for _, a := range ft.Addrs {
			fmt.Fprintf(h, "a=%s;", a)
		}
		for _, p := range ft.Ports {
			fmt.Fprintf(h, "p=%d;", p)
		}
		keys := make([]int, 0, len(ft.S2A))
		for k := range ft.S2A {
			keys = append(keys, int(k))
		}
		sort.Ints(keys)
		for _, k := range keys {
			fmt.Fprintf(h, "m=%d>%s:%d;", k, ft.S2A[uint16(k)], ft.S2P[uint16(k)])
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}
