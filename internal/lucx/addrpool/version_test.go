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

func TestConfigVersionChangesWithEveryInput(t *testing.T) {
	spec := Spec{
		Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8::/48")},
		Ban6:     64, Ban4: 32,
		Canonical6: netip.MustParseAddr("2001:db8::1"),
	}
	lc := LaneConfig{Lane: LaneSpray, PortStart: 40000, PortEnd: 40999}
	base := ConfigVersion(spec, lc, Sizing{})
	if base != ConfigVersion(spec, lc, Sizing{}) {
		t.Fatal("version must be stable")
	}
	mut := map[string]func(*Spec, *LaneConfig){
		"prefix": func(s *Spec, _ *LaneConfig) {
			s.Prefixes = append(s.Prefixes, netip.MustParsePrefix("198.51.100.0/24"))
		},
		"ban6":      func(s *Spec, _ *LaneConfig) { s.Ban6 = 56 },
		"canonical": func(s *Spec, _ *LaneConfig) { s.Canonical6 = netip.MustParseAddr("2001:db8::2") },
		"port":      func(_ *Spec, l *LaneConfig) { l.PortEnd = 41000 },
		"override":  func(_ *Spec, l *LaneConfig) { l.Addrs = 12 },
		"lane":      func(_ *Spec, l *LaneConfig) { l.Lane = LaneHop },
	}
	for name, f := range mut {
		s, l := spec, lc
		s.Prefixes = append([]netip.Prefix(nil), spec.Prefixes...)
		f(&s, &l)
		if ConfigVersion(s, l, Sizing{}) == base {
			t.Errorf("%s change did not change the version", name)
		}
	}
}

func TestVersionFollowsTheEffectivePlan(t *testing.T) {
	spec := Spec{Ban6: 64, Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8::/48")}}
	lc := LaneConfig{Lane: LaneMirror, PortStart: 40000, PortEnd: 40999}
	a := ConfigVersion(spec, lc, Sizing{Addrs: 8, Ports: 8, ClientPorts: 8})
	b := ConfigVersion(spec, lc, Sizing{Addrs: 8, Ports: 8, ClientPorts: 12})
	if a == b {
		t.Fatal("a changed client port count must change the version, or the server and the clients derive different tables")
	}
}

func TestDigestIsStableAndSensitive(t *testing.T) {
	spec := Spec{Ban6: 64, Canonical6: netip.MustParseAddr("2001:db8::1"), Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8::/48")}}
	lc := LaneConfig{Lane: LaneMirror, PortStart: 40000, PortEnd: 40999, ClientPortStart: 20000, ClientPortEnd: 20063}
	plan := Sizing{Addrs: 4, Ports: 4, ClientPorts: 8}
	if first, second := Digest(spec, lc, plan, 1), Digest(spec, lc, plan, 1); first != second {
		t.Fatal("digest must be deterministic")
	}
	if Digest(spec, lc, plan, 1) == Digest(spec, lc, plan, 2) {
		t.Fatal("another epoch derives other tables")
	}
}
