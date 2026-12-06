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

func TestParseClientPool(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		got, err := ParseClientPool([]string{"2001:db8:1::/56", "198.51.100.0/24"})
		if err != nil || len(got) != 2 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	bad := map[string][]string{
		"empty":    nil,
		"wide6":    {"2001:db8::/8"},
		"wide4":    {"10.0.0.0/4"},
		"loopback": {"127.0.0.0/8"},
		"link6":    {"fe80::/64"},
		"multi":    {"ff00::/8"},
		"too many": {
			"2001:db8::/32", "2001:db9::/32", "2001:dba::/32", "2001:dbb::/32",
			"2001:dbc::/32", "2001:dbd::/32", "2001:dbe::/32", "2001:dbf::/32",
			"2001:dc0::/32", "2001:dc1::/32", "2001:dc2::/32", "2001:dc3::/32",
			"2001:dc4::/32", "2001:dc5::/32", "2001:dc6::/32", "2001:dc7::/32",
			"2001:dc8::/32",
		},
	}
	for name, list := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseClientPool(list); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestClientPoolAddrsDeterministic(t *testing.T) {
	spec := ClientPoolSpec([]netip.Prefix{netip.MustParsePrefix("2001:db8:1::/56")})
	a := ClientPoolAddrs(spec, true, 3)
	b := ClientPoolAddrs(spec, true, 3)
	if len(a) != MinClientPoolAddrs && len(a) != 256 {
		t.Fatalf("unexpected size %d", len(a))
	}
	if len(a) != len(b) {
		t.Fatalf("sizes differ: %d vs %d", len(a), len(b))
	}
	seen := map[netip.Addr]bool{}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("address %d differs: %s vs %s", i, a[i], b[i])
		}
		if !netip.MustParsePrefix("2001:db8:1::/56").Contains(a[i]) {
			t.Fatalf("address %s is outside the pool", a[i])
		}
		if seen[a[i]] {
			t.Fatalf("duplicate address %s", a[i])
		}
		seen[a[i]] = true
	}
	if c := ClientPoolAddrs(spec, true, 4); len(c) == 0 || c[0] == a[0] {
		t.Fatal("a new epoch must yield other addresses")
	}
	if got := ClientPoolAddrs(spec, false, 3); got != nil {
		t.Fatalf("a v6-only pool must have no v4 addresses, got %v", got)
	}
}

func TestClientPoolAddrsSmallPrefix(t *testing.T) {
	spec := ClientPoolSpec([]netip.Prefix{netip.MustParsePrefix("2001:db8::1/128")})
	got := ClientPoolAddrs(spec, true, 1)
	if len(got) != 1 || got[0] != netip.MustParseAddr("2001:db8::1") {
		t.Fatalf("a /128 yields exactly its address, got %v", got)
	}
}
