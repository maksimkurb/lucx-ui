// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraynft

import (
	"net/netip"
	"sort"
)

// WireAddrs6 is every IPv6 address of the pool the lanes of t put on the wire, in the current and
// the previous epoch: the addresses clients send to and the server sends from, the mirror
// addresses and the canonical one. Sorted, without repeats.
func WireAddrs6(t Table) []netip.Addr {
	seen := map[netip.Addr]bool{}
	add := func(a netip.Addr) {
		if a.IsValid() && a.Is6() && !a.Is4In6() {
			seen[a] = true
		}
	}
	add(t.Spec.Canonical6)
	for _, l := range t.Lanes {
		cur, prev := mirrorTables(t, l, true)
		for _, ft := range []struct {
			canonical netip.Addr
			addrs     []netip.Addr
			s2a       map[uint16]netip.Addr
		}{{cur.Canonical, cur.Addrs, cur.S2A}, {prev.Canonical, prev.Addrs, prev.S2A}} {
			add(ft.canonical)
			for _, a := range ft.addrs {
				add(a)
			}
			for _, a := range ft.s2a {
				add(a)
			}
		}
	}
	out := make([]netip.Addr, 0, len(seen))
	for a := range seen {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	return out
}
