// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ndproxy

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"testing"
)

// fakeSys keeps proxy entries per interface and sysctl values like the kernel would.
type fakeSys struct {
	entries map[string]map[string]bool
	sysctl  map[string]string
	batches []string
	defDev  string
}

func newFake() *fakeSys {
	return &fakeSys{
		entries: map[string]map[string]bool{"eth0": {"2001:db8:ffff::5": true}},
		sysctl: map[string]string{
			"/proc/sys/net/ipv6/conf/eth0/proxy_ndp":    "0",
			"/proc/sys/net/ipv6/neigh/eth0/proxy_delay": "80",
		},
		defDev: "eth0",
	}
}

func (f *fakeSys) ip(stdin string, args ...string) (string, error) {
	cmd := strings.Join(args, " ")
	switch {
	case cmd == "-6 route show default":
		return fmt.Sprintf("default via fe80::1 dev %s proto static metric 1024 pref medium\n", f.defDev), nil
	case strings.HasPrefix(cmd, "-6 neigh show proxy dev "):
		dev := strings.TrimPrefix(cmd, "-6 neigh show proxy dev ")
		var lines []string
		for a := range f.entries[dev] {
			lines = append(lines, a+" dev "+dev+" proxy")
		}
		sort.Strings(lines)
		return strings.Join(lines, "\n") + "\n", nil
	case cmd == "-6 -force -batch -":
		f.batches = append(f.batches, stdin)
		for _, l := range strings.Split(strings.TrimSpace(stdin), "\n") {
			x := strings.Fields(l) // neigh add|del proxy ADDR dev IF
			if len(x) != 6 {
				return "", fmt.Errorf("bad batch line %q", l)
			}
			if f.entries[x[5]] == nil {
				f.entries[x[5]] = map[string]bool{}
			}
			if x[1] == "add" {
				f.entries[x[5]][x[3]] = true
			} else {
				delete(f.entries[x[5]], x[3])
			}
		}
		return "", nil
	}
	return "", fmt.Errorf("unexpected ip %s", cmd)
}

func (f *fakeSys) readSysctl(p string) (string, error) {
	v, ok := f.sysctl[p]
	if !ok {
		return "", fmt.Errorf("no %s", p)
	}
	return v, nil
}

func (f *fakeSys) writeSysctl(p, v string) error { f.sysctl[p] = v; return nil }

func addrs(s ...string) []netip.Addr {
	var out []netip.Addr
	for _, x := range s {
		out = append(out, netip.MustParseAddr(x))
	}
	return out
}

func entries(f *fakeSys, dev string) string {
	var out []string
	for a := range f.entries[dev] {
		out = append(out, a)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestReconcileAddsRemovesAndRestores(t *testing.T) {
	f := newFake()
	m := newManager(f)
	pool := []netip.Prefix{netip.MustParsePrefix("2001:db8:de0b::/49")}

	m.Reconcile([]Want{{Prefixes: pool, Addrs: addrs("2001:db8:de0b::10", "2001:db8:de0b:1::1", "2001:db8:aaaa::1", "192.0.2.1")}})
	if got := entries(f, "eth0"); got != "2001:db8:de0b:1::1 2001:db8:de0b::10 2001:db8:ffff::5" {
		t.Fatalf("entries after the first run: %q (an address outside the pool and IPv4 are skipped, a foreign entry stays)", got)
	}
	if f.sysctl["/proc/sys/net/ipv6/conf/eth0/proxy_ndp"] != "1" || f.sysctl["/proc/sys/net/ipv6/neigh/eth0/proxy_delay"] != "0" {
		t.Fatalf("sysctls not set: %v", f.sysctl)
	}
	if m.LastError() != "" {
		t.Fatal(m.LastError())
	}

	// A new epoch: one address goes, one comes; nothing else is rewritten.
	f.batches = nil
	m.Reconcile([]Want{{Prefixes: pool, Addrs: addrs("2001:db8:de0b::10", "2001:db8:de0b:2::2")}})
	if got := entries(f, "eth0"); got != "2001:db8:de0b:2::2 2001:db8:de0b::10 2001:db8:ffff::5" {
		t.Fatalf("entries after the epoch change: %q", got)
	}
	if len(f.batches) != 1 || strings.Count(f.batches[0], "\n") != 2 {
		t.Fatalf("one batch with one add and one del expected: %q", f.batches)
	}

	// Unchanged: no batch at all.
	f.batches = nil
	m.Reconcile([]Want{{Prefixes: pool, Addrs: addrs("2001:db8:de0b::10", "2001:db8:de0b:2::2")}})
	if len(f.batches) != 0 {
		t.Fatalf("an unchanged set must not run ip: %q", f.batches)
	}

	// The option is turned off: entries in the pool go, the foreign one stays, sysctls come back.
	m.Reconcile(nil)
	if got := entries(f, "eth0"); got != "2001:db8:ffff::5" {
		t.Fatalf("entries after turning off: %q", got)
	}
	if f.sysctl["/proc/sys/net/ipv6/conf/eth0/proxy_ndp"] != "0" || f.sysctl["/proc/sys/net/ipv6/neigh/eth0/proxy_delay"] != "80" {
		t.Fatalf("sysctls not restored: %v", f.sysctl)
	}
}

func TestReconcileExplicitIfaceAndBadName(t *testing.T) {
	f := newFake()
	f.sysctl["/proc/sys/net/ipv6/conf/ens3/proxy_ndp"] = "0"
	f.sysctl["/proc/sys/net/ipv6/neigh/ens3/proxy_delay"] = "80"
	m := newManager(f)
	pool := []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")}
	m.Reconcile([]Want{
		{Iface: "ens3", Prefixes: pool, Addrs: addrs("2001:db8:1::7")},
		{Iface: "bad/name", Prefixes: pool, Addrs: addrs("2001:db8:1::8")},
	})
	if got := entries(f, "ens3"); got != "2001:db8:1::7" {
		t.Fatalf("ens3 entries: %q", got)
	}
	if !strings.Contains(m.LastError(), "bad/name") {
		t.Fatalf("a bad interface name must be reported: %q", m.LastError())
	}
}

func TestReconcileRefusesTooMany(t *testing.T) {
	f := newFake()
	m := newManager(f)
	pool := []netip.Prefix{netip.MustParsePrefix("2001:db8::/32")}
	var many []netip.Addr
	a := netip.MustParseAddr("2001:db8::1")
	for i := 0; i <= MaxEntries; i++ {
		many = append(many, a)
		a = a.Next()
	}
	m.Reconcile([]Want{{Prefixes: pool, Addrs: many}})
	if len(f.batches) != 0 || !strings.Contains(m.LastError(), "exceed") {
		t.Fatalf("too many addresses must change nothing: %d batches, %q", len(f.batches), m.LastError())
	}
}
