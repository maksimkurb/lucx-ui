// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"net/netip"
	"strings"
	"testing"
)

func TestPlanEgressInstallsWhenNoDefaultExists(t *testing.T) {
	install, note := planEgress(nil)
	if !install || note != "" {
		t.Fatalf("empty main table: install=%v note=%q", install, note)
	}
}

func TestPlanEgressKeepsOwnRoute(t *testing.T) {
	install, note := planEgress([]mainDefault{{Proto: RouteProto, Metric: EgressMetric}})
	if !install || note != "" {
		t.Fatalf("our own route is re-converged: install=%v note=%q", install, note)
	}
}

func TestPlanEgressNeverClobbersNativeDefault(t *testing.T) {
	install, note := planEgress([]mainDefault{{Proto: 9, Metric: 1024}, {Proto: RouteProto, Metric: EgressMetric}})
	if install {
		t.Fatal("a native default route must win")
	}
	if !strings.Contains(note, "already") || !strings.Contains(note, "main") {
		t.Fatalf("note must explain: %q", note)
	}
}

func TestEgressSourceOrder(t *testing.T) {
	pfx := []netip.Prefix{netip.MustParsePrefix("2001:db8:5::/48")}
	inner := netip.MustParsePrefix("2001:db8:1::2/64")
	cases := []struct {
		name   string
		canon  []netip.Addr
		prefix []netip.Prefix
		inner  netip.Prefix
		want   string
	}{
		{"pool canonical wins", []netip.Addr{netip.MustParseAddr("2001:db8:5::7")}, pfx, inner, "2001:db8:5::7"},
		{"canonical outside the prefixes is ignored", []netip.Addr{netip.MustParseAddr("2001:db8:9::7")}, pfx, inner, "2001:db8:5::1"},
		{"first prefix address without a pool", nil, pfx, inner, "2001:db8:5::1"},
		{"inner address when nothing is routed", nil, nil, inner, "2001:db8:1::2"},
		{"nothing known", nil, nil, netip.Prefix{}, ""},
	}
	for _, c := range cases {
		got := EgressSource(c.canon, c.prefix, c.inner)
		if (c.want == "" && got.IsValid()) || (c.want != "" && got.String() != c.want) {
			t.Errorf("%s: got %v want %q", c.name, got, c.want)
		}
	}
}
