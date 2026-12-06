// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"net/netip"
	"testing"
)

func spec6(ban int, prefixes ...string) Spec {
	s := Spec{Ban6: ban, Ban4: 32}
	for _, p := range prefixes {
		s.Prefixes = append(s.Prefixes, netip.MustParsePrefix(p))
	}
	return s
}

func unitOf(s Spec, a netip.Addr) netip.Prefix {
	for _, p := range s.Prefixes {
		if p.Contains(a) {
			bits := s.unitLen(p)
			return netip.PrefixFrom(a, bits).Masked()
		}
	}
	return netip.Prefix{}
}

func TestPickUsesDistinctBanUnits(t *testing.T) {
	s := spec6(64, "2001:db8:1::/48")
	s.Canonical6 = netip.MustParseAddr("2001:db8:1::1")
	got := Pick(s, 100, 42)
	if len(got) != 100 {
		t.Fatalf("len = %d", len(got))
	}
	units := map[netip.Prefix]bool{}
	for _, a := range got {
		if !s.Prefixes[0].Contains(a) {
			t.Fatalf("%s is outside the pool", a)
		}
		units[unitOf(s, a)] = true
	}
	if len(units) != 100 {
		t.Fatalf("100 addresses must sit in 100 different /64s, got %d", len(units))
	}
}

func TestPickIsProportionalAndCoversEveryPrefix(t *testing.T) {
	s := spec6(64, "2001:db8::/32", "2001:db9::/48", "2001:dba::/56")
	got := Pick(s, 50, 7)
	count := map[int]int{}
	for _, a := range got {
		for i, p := range s.Prefixes {
			if p.Contains(a) {
				count[i]++
			}
		}
	}
	if count[1] != 1 || count[2] != 1 {
		t.Fatalf("each small prefix is used exactly once when the big one dwarfs them: %v", count)
	}
	if count[0] != 48 {
		t.Fatalf("the /32 gets the rest: %v", count)
	}
	balanced := spec6(64, "2001:db8::/48", "2001:db9::/48")
	c := map[bool]int{}
	for _, a := range Pick(balanced, 40, 1) {
		c[balanced.Prefixes[0].Contains(a)]++
	}
	if c[true] != 20 || c[false] != 20 {
		t.Fatalf("equal prefixes split evenly: %v", c)
	}
}

func TestPickSmallerThanPrefixCountPicksDistinctPrefixes(t *testing.T) {
	s := spec6(64, "2001:db8::/48", "2001:db9::/48", "2001:dba::/48", "2001:dbb::/48")
	got := Pick(s, 2, 3)
	a, b := unitOf(s, got[0]), unitOf(s, got[1])
	if len(got) != 2 || a == b || s.Prefixes[0].Contains(got[0]) && s.Prefixes[0].Contains(got[1]) {
		t.Fatalf("%v", got)
	}
}

func TestPickRepeatsUnitsButNotAddresses(t *testing.T) {
	s := spec6(64, "2001:db8:1:2::/64")
	got := Pick(s, 10, 9)
	seen := map[netip.Addr]bool{}
	for _, a := range got {
		seen[a] = true
	}
	if len(got) != 10 || len(seen) != 10 {
		t.Fatalf("one /64 must still give 10 different addresses: %d distinct of %d", len(seen), len(got))
	}
}

func TestPickAvoidsReservedAddresses(t *testing.T) {
	s := Spec{Ban6: 64, Ban4: 24, Canonical6: netip.MustParseAddr("2001:db8:1::1"), Canonical4: netip.MustParseAddr("198.51.100.1")}
	s.Prefixes = []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/120"), netip.MustParsePrefix("198.51.100.0/24")}
	for seed := uint64(0); seed < 40; seed++ {
		for _, a := range Pick(s, 6, seed) {
			if a == s.Canonical6 || a == s.Canonical4 || a == netip.MustParseAddr("2001:db8:1::") || a == netip.MustParseAddr("198.51.100.0") || a == netip.MustParseAddr("198.51.100.255") {
				t.Fatalf("seed %d produced reserved %s", seed, a)
			}
		}
	}
}

func TestPickIPv4SlashThirtyTwoUnitsAreWholeAddresses(t *testing.T) {
	s := Spec{Ban4: 32, Ban6: 64, Prefixes: []netip.Prefix{netip.MustParsePrefix("198.51.100.0/30")}}
	got := Pick(s, 2, 5)
	seen := map[netip.Addr]bool{}
	for _, a := range got {
		seen[a] = true
	}
	if len(seen) != 2 {
		t.Fatalf("a /30 holds two usable /32 units (not the network or broadcast address): %v", got)
	}
}

func TestPickIsDeterministicPerSeed(t *testing.T) {
	s := spec6(64, "2001:db8::/32", "198.51.100.0/24")
	a, b, c := Pick(s, 12, 77), Pick(s, 12, 77), Pick(s, 12, 78)
	for i := range a {
		if a[i] != b[i] {
			t.Fatal("same seed must give the same addresses")
		}
	}
	same := true
	for i := range a {
		same = same && a[i] == c[i]
	}
	if same {
		t.Fatal("a different seed must change the picks")
	}
}

func TestBanLengthChangesUnitCount(t *testing.T) {
	if got := spec6(64, "2001:db8::/48").Units(); got != 65536 {
		t.Fatalf("/48 in /64 units: %d", got)
	}
	if got := spec6(56, "2001:db8::/48").Units(); got != 256 {
		t.Fatalf("/48 in /56 units: %d", got)
	}
	if got := spec6(64, "2001:db8::/120").Units(); got != 1 {
		t.Fatalf("a prefix longer than the ban is one unit: %d", got)
	}
}

func TestSingleAddressUnitsSkipNetworkBroadcastAndCanonical(t *testing.T) {
	spec := Spec{Ban4: 32, Canonical4: netip.MustParseAddr("198.51.100.1"), Prefixes: []netip.Prefix{netip.MustParsePrefix("198.51.100.0/29")}}
	for seed := uint64(0); seed < 40; seed++ {
		for _, a := range Pick(spec, 8, seed) {
			if s := a.String(); s == "198.51.100.0" || s == "198.51.100.7" || s == "198.51.100.1" {
				t.Fatalf("seed %d picked the network, broadcast or canonical address %s", seed, s)
			}
		}
	}
	seen := map[netip.Addr]bool{}
	for _, a := range Pick(spec, 5, 1) {
		seen[a] = true
	}
	if len(seen) != 5 {
		t.Fatalf("a /29 has 5 usable units besides the canonical: %v", seen)
	}
	if spec.Units() != 5 {
		t.Fatalf("Units must count usable addresses: %d", spec.Units())
	}
}

func TestPickNeverReturnsNetworkGatewayBroadcastOrCanonical(t *testing.T) {
	for _, c := range []struct {
		prefix string
		ban    int
		canon  string
	}{
		{"198.51.100.0/28", 32, "198.51.100.2"},
		{"198.51.100.0/28", 32, "198.51.100.1"},
		{"198.51.100.0/29", 32, ""},
		{"198.51.100.0/24", 24, "198.51.100.9"},
	} {
		spec := Spec{Prefixes: []netip.Prefix{netip.MustParsePrefix(c.prefix)}, Ban4: c.ban, Ban6: 64}
		if c.canon != "" {
			spec.Canonical4 = netip.MustParseAddr(c.canon)
		}
		bad := map[string]bool{"198.51.100.0": true, "198.51.100.1": true}
		if c.prefix != "198.51.100.0/24" {
			bad[map[string]string{"198.51.100.0/28": "198.51.100.15", "198.51.100.0/29": "198.51.100.7"}[c.prefix]] = true
		} else {
			bad["198.51.100.255"] = true
		}
		if c.canon != "" {
			bad[c.canon] = true
		}
		for seed := uint64(0); seed < 300; seed++ {
			for _, a := range Pick(spec, 6, seed) {
				if bad[a.String()] {
					t.Fatalf("%s canonical %q seed %d: picked %s", c.prefix, c.canon, seed, a)
				}
			}
		}
	}
}
