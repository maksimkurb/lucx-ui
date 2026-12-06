// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"net/netip"
	"slices"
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

func spec4(ban int, prefixes ...string) Spec {
	s := Spec{Ban6: 64, Ban4: ban}
	for _, p := range prefixes {
		s.Prefixes = append(s.Prefixes, netip.MustParsePrefix(p))
	}
	return s
}

func TestPickAnyBanLengthKeepsUnitsDistinctAndInsidePool(t *testing.T) {
	for _, c := range []struct {
		name   string
		spec   Spec
		n      int
		units  uint64
		netBad []string
	}{
		{"v6 /60 in /48", spec6(60, "2001:db8:1::/48"), 40, 4096, nil},
		{"v6 /62 in /56", spec6(62, "2001:db8:1::/56"), 40, 64, nil},
		{"v6 /127 in /120", spec6(127, "2001:db8:1::/120"), 20, 128, nil},
		{"v6 /128 in /120", spec6(128, "2001:db8:1::/120"), 20, 254, nil},
		{"v4 /29 in /24", spec4(29, "198.51.100.0/24"), 20, 32, nil},
		{"v4 /30 in /24", spec4(30, "198.51.100.0/24"), 20, 64, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.spec.Units(); got != c.units {
				t.Fatalf("Units() = %d, want %d", got, c.units)
			}
			got := Pick(c.spec, c.n, 9)
			if len(got) != c.n {
				t.Fatalf("len = %d", len(got))
			}
			units := map[netip.Prefix]bool{}
			for _, a := range got {
				if !c.spec.Prefixes[0].Contains(a) {
					t.Fatalf("%s is outside the pool", a)
				}
				if u := c.spec.UnitPrefix(a); units[u] {
					t.Fatalf("two addresses share the ban unit %s", u)
				} else {
					units[u] = true
				}
			}
			again := Pick(c.spec, c.n, 9)
			for i := range got {
				if got[i] != again[i] {
					t.Fatal("the same seed must give the same picks")
				}
			}
		})
	}
}

func TestPickSingleAddressUnitsAvoidReservedAndCanonical(t *testing.T) {
	s := spec6(128, "2001:db8:1::/124")
	s.Canonical6 = netip.MustParseAddr("2001:db8:1::5")
	if got := s.Units(); got != 13 {
		t.Fatalf("16 addresses minus ::, ::1 and the canonical: %d", got)
	}
	for seed := uint64(0); seed < 30; seed++ {
		seen := map[netip.Addr]bool{}
		for _, a := range Pick(s, 13, seed) {
			switch a {
			case netip.MustParseAddr("2001:db8:1::"), netip.MustParseAddr("2001:db8:1::1"), s.Canonical6:
				t.Fatalf("seed %d returned the reserved address %s", seed, a)
			}
			if seen[a] {
				t.Fatalf("seed %d repeated %s although every address is its own unit", seed, a)
			}
			seen[a] = true
		}
	}
}

func TestPickSlashHundredTwentyEightOfAHugePrefixSpreadsOverIt(t *testing.T) {
	s := spec6(128, "2001:db8:1::/48")
	nets := map[netip.Prefix]bool{}
	for _, a := range Pick(s, 30, 5) {
		nets[netip.PrefixFrom(a, 64).Masked()] = true
	}
	if len(nets) < 25 {
		t.Fatalf("30 single-address units of a /48 landed in only %d /64s: the pool is not sampled evenly", len(nets))
	}
}

func TestPickAnyBanLengthNeverReturnsCanonical(t *testing.T) {
	for _, ban := range []int{126, 127} {
		s := spec6(ban, "2001:db8:1::/120")
		s.Canonical6 = netip.MustParseAddr("2001:db8:1::7")
		for seed := uint64(0); seed < 40; seed++ {
			for _, a := range Pick(s, 8, seed) {
				if a == s.Canonical6 {
					t.Fatalf("/%d seed %d returned the canonical address", ban, seed)
				}
			}
		}
	}
}

// goldenCases are shared with frontend/src/test/pool-pick.test.ts: the TS Pick must return exactly these lists.
func goldenCases() []struct {
	name string
	spec Spec
	n    int
	seed uint64
	want []string
} {
	single := spec6(128, "2001:db8:1::/124")
	single.Canonical6 = netip.MustParseAddr("2001:db8:1::5")
	mixed := spec6(56, "2001:db8::/40", "2001:db9::/52")
	mixed.Ban4 = 29
	mixed.Prefixes = append(mixed.Prefixes, netip.MustParsePrefix("198.51.100.0/24"))
	return []struct {
		name string
		spec Spec
		n    int
		seed uint64
		want []string
	}{
		{"v6 /60", spec6(60, "2001:db8:1::/48"), 4, 12345, []string{"2001:db8:1:f0cc:f9c9:efdf:42a:130a", "2001:db8:1:7db2:eeb:f66d:e534:eedf", "2001:db8:1:c7de:eab5:9b11:3269:7826", "2001:db8:1:3a4b:bd8d:8c7a:1cc7:11fb"}},
		{"v4 /29", spec4(29, "198.51.100.0/24"), 4, 12345, []string{"198.51.100.100", "198.51.100.218", "198.51.100.234", "198.51.100.38"}},
		{"v6 /128 with canonical", single, 5, 7, []string{"2001:db8:1::a", "2001:db8:1::f", "2001:db8:1::c", "2001:db8:1::d", "2001:db8:1::7"}},
		{"mixed prefixes", mixed, 6, 99, []string{"2001:db8:75:f1fe:f3a5:6727:e5d4:b9c9", "2001:db9:0:c90:18ec:6013:603a:1680", "198.51.100.122", "2001:db8:c0:6740:141:a2d:40c2:6f5b", "2001:db8:ec:b712:1f01:5ae2:62cc:d4c9", "2001:db8:a0:eb08:2736:c34d:a8b6:da6"}},
	}
}

func TestPickGoldenVectorsForTheTypescriptPort(t *testing.T) {
	for _, c := range goldenCases() {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, a := range Pick(c.spec, c.n, c.seed) {
				got = append(got, a.String())
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %q\nwant %q", got, c.want)
			}
		})
	}
}
