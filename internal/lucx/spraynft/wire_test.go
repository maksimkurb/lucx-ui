// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraynft

import (
	"net/netip"
	"regexp"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

var v6InTable = regexp.MustCompile(`2001:db8:1:[0-9a-f:]+`)

// Every IPv6 address of the pool that the rendered table names must be in WireAddrs6, so the
// kernel answers neighbor solicitations for each of them.
func TestWireAddrs6CoversTheTable(t *testing.T) {
	for name, tb := range goldenCases() {
		text, err := Generate(tb)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := map[netip.Addr]bool{}
		for _, a := range WireAddrs6(tb) {
			got[a] = true
		}
		if !got[tb.Spec.Canonical6] {
			t.Fatalf("%s: the canonical address is missing", name)
		}
		for _, ix := range v6InTable.FindAllStringIndex(text, -1) {
			if ix[1] < len(text) && text[ix[1]] == '/' {
				continue // a prefix, not an address
			}
			a, err := netip.ParseAddr(text[ix[0]:ix[1]])
			if err != nil {
				continue
			}
			if !got[a] {
				t.Fatalf("%s: %s is in the table but not in WireAddrs6", name, a)
			}
		}
		if name == "spray" || name == "hop" || name == "mirror" {
			d := addrpool.Derive(tb.Spec, tb.Lanes[0].Cfg, tb.Lanes[0].Plan, tb.Lanes[0].Epoch-1)
			for _, a := range d.V6.Addrs {
				if !got[a] {
					t.Fatalf("%s: %s of the previous epoch is missing: clients still use it", name, a)
				}
			}
		}
	}
}
