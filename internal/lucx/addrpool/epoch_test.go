// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"net/netip"
	"reflect"
	"testing"
)

func mirrorLane() LaneConfig {
	return LaneConfig{Lane: LaneMirror, PortStart: 40000, PortEnd: 40999, ClientPortStart: 20000, ClientPortEnd: 29999}
}

func TestPlanScalesWithPoolAndClients(t *testing.T) {
	small := Plan(SizingInput{Units: 1, Clients: 1, ServerPorts: 10, ClientPortSpan: 10000})
	if small.Addrs != MinAddrs || small.Ports != 10 || small.ClientPorts != MinClientPorts {
		t.Fatalf("small: %+v", small)
	}
	big := Plan(SizingInput{Units: 1 << 30, Clients: 5000, ServerPorts: 20000, ClientPortSpan: 6000})
	if big.Addrs != MaxAddrs || big.Ports != MaxPorts || big.ClientPorts != 3000 {
		t.Fatalf("big: %+v (client ports are capped by half of the range)", big)
	}
	mid := Plan(SizingInput{Units: 50, Clients: 100, ServerPorts: 500, ClientPortSpan: 10000})
	if mid.Addrs != 200 || mid.ClientPorts != 400 {
		t.Fatalf("mid: %+v", mid)
	}
	over := Plan(SizingInput{Units: 50, Clients: 100, ServerPorts: 500, ClientPortSpan: 10000, Override: Sizing{Addrs: 32, ClientPorts: 64}})
	if over.Addrs != 32 || over.ClientPorts != 64 || over.Ports != 500 {
		t.Fatalf("override: %+v", over)
	}
}

func TestDeriveIsDeterministicAndEpochsDiffer(t *testing.T) {
	s := spec6(64, "2001:db8::/48")
	s.Canonical6 = netip.MustParseAddr("2001:db8::1")
	lc := mirrorLane()
	plan := Sizing{Addrs: 32, Ports: 16, ClientPorts: 24}
	a, b := Derive(s, lc, plan, 4), Derive(s, lc, plan, 4)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("both sides must derive the same tables from the same inputs")
	}
	if reflect.DeepEqual(a.V6.S2A, Derive(s, lc, plan, 6).V6.S2A) {
		t.Fatal("another epoch must give another mapping")
	}
}

func TestDeriveEvenAndOddEpochsUseDisjointClientPorts(t *testing.T) {
	s := spec6(64, "2001:db8::/48")
	lc := mirrorLane()
	plan := Sizing{Addrs: 16, Ports: 8, ClientPorts: 100}
	even, odd := Derive(s, lc, plan, 2), Derive(s, lc, plan, 3)
	in := map[uint16]bool{}
	for _, p := range even.V6.ClientPorts {
		if p < 20000 || p >= 25000 {
			t.Fatalf("even epoch port %d outside the lower half", p)
		}
		in[p] = true
	}
	for _, p := range odd.V6.ClientPorts {
		if p < 25000 || p > 29999 || in[p] {
			t.Fatalf("odd epoch port %d must be in the upper half and not shared", p)
		}
	}
	if len(even.V6.ClientPorts) != 100 || len(odd.V6.ClientPorts) != 100 {
		t.Fatal("the planned number of client ports")
	}
}

func TestDeriveServerPortsStayInLaneRangeAndAreDistinct(t *testing.T) {
	s := spec6(64, "2001:db8::/48", "198.51.100.0/24")
	lc := LaneConfig{Lane: LaneSpray, PortStart: 41000, PortEnd: 41063}
	tb := Derive(s, lc, Sizing{Addrs: 20, Ports: 64}, 1)
	if len(tb.V6.Ports) != 64 || len(tb.V4.Ports) != 64 {
		t.Fatalf("all 64 ports of the range: %d %d", len(tb.V6.Ports), len(tb.V4.Ports))
	}
	seen := map[uint16]bool{}
	for _, p := range tb.V6.Ports {
		if p < 41000 || p > 41063 || seen[p] {
			t.Fatalf("port %d out of range or repeated", p)
		}
		seen[p] = true
	}
	for _, a := range tb.V4.Addrs {
		if !a.Is4() {
			t.Fatalf("v4 table holds %s", a)
		}
	}
	if tb.V6.S2A != nil {
		t.Fatal("only mirror lanes carry client-port maps")
	}
}

func TestMirrorMapsCoverEveryClientPort(t *testing.T) {
	s := spec6(64, "2001:db8::/48")
	tb := Derive(s, mirrorLane(), Sizing{Addrs: 16, Ports: 8, ClientPorts: 30}, 1)
	for _, cp := range tb.V6.ClientPorts {
		a, ok := tb.V6.S2A[cp]
		p, ok2 := tb.V6.S2P[cp]
		if !ok || !ok2 || !s.Prefixes[0].Contains(a) || p < 40000 || p > 40999 {
			t.Fatalf("client port %d maps to %v %d", cp, a, p)
		}
	}
}

func TestEffectiveEpochAdvancesPerPeriod(t *testing.T) {
	cases := []struct {
		epoch  int
		start  int64
		period int
		now    int64
		want   int
	}{
		{3, 1000, 0, 99999, 3},
		{3, 1000, 600, 1599, 3},
		{3, 1000, 600, 1600, 4},
		{3, 1000, 600, 3400, 7},
		{3, 1000, 600, 500, 3},
	}
	for _, c := range cases {
		if got := EffectiveEpoch(c.epoch, c.start, c.period, c.now); got != c.want {
			t.Errorf("%+v: got %d", c, got)
		}
	}
}
