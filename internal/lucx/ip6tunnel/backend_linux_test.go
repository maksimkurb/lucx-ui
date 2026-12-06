//go:build linux

// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vishvananda/netlink"
)

// The kernel side runs on a veth stand-in inside a throwaway user+net namespace:
// sit/gre modules cannot load there, but addresses, routes and rules are the real thing.
func TestBackendNetns(t *testing.T) {
	if os.Getenv("LUCX_IP6TUNNEL_NETNS_TEST") != "1" {
		t.Skip("opt-in: needs unshare with user namespaces")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("unshare", "--user", "--map-root-user", "--net", "--", exe, "-test.run=^TestBackendNetnsChild$", "-test.v")
	cmd.Env = append(os.Environ(), "LUCX_IP6TUNNEL_NETNS_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("namespace test: %v\n%s", err, out)
	}
}

func ours(t *testing.T, table int) (rules []netlink.Rule) {
	t.Helper()
	all, err := netlink.RuleList(netlink.FAMILY_V6)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if r.Protocol == RouteProto && r.Table == table {
			rules = append(rules, r)
		}
	}
	return rules
}

func TestBackendNetnsChild(t *testing.T) {
	if os.Getenv("LUCX_IP6TUNNEL_NETNS_CHILD") != "1" {
		t.Skip("runs only inside the disposable namespace")
	}
	lo, _ := netlink.LinkByName("lo")
	_ = netlink.LinkSetUp(lo)
	b := newBackend().(*linuxBackend)
	b.statePath = filepath.Join(os.TempDir(), "lucx-lo-test.json")
	_ = os.Remove(b.statePath)
	b.mkLink = func(c Config) (netlink.Link, error) {
		v := &netlink.Veth{LinkAttrs: netlink.LinkAttrs{Name: IfName(c.ID)}, PeerName: "peer7"}
		if err := netlink.LinkAdd(v); err != nil {
			return nil, err
		}
		peer, _ := netlink.LinkByName("peer7")
		_ = netlink.LinkSetUp(peer)
		return netlink.LinkByName(IfName(c.ID))
	}
	foreign := netlink.NewRule()
	foreign.Family, foreign.Priority, foreign.Table = netlink.FAMILY_V6, 100, 252
	foreign.Src = &net.IPNet{IP: net.ParseIP("fd00::"), Mask: net.CIDRMask(8, 128)}
	if err := netlink.RuleAdd(foreign); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		ID: 7, Type: "sit", Mtu: 1480, Ttl: 255, Table: 4607, Prio: 4607,
		InnerLocal:  netip.MustParsePrefix("2001:db8:1::2/64"),
		InnerRemote: netip.MustParseAddr("2001:db8:1::1"),
		Prefixes:    []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/48")},
		Canonicals:  []netip.Addr{netip.MustParseAddr("2001:db8:2::1")},
	}
	for i := 0; i < 2; i++ {
		if _, err := b.ensure(cfg); err != nil {
			t.Fatalf("ensure #%d: %v", i, err)
		}
	}
	link, _ := netlink.LinkByName("lx6t7")
	addrs, _ := netlink.AddrList(link, netlink.FAMILY_V6)
	found := map[string]bool{}
	for _, a := range addrs {
		found[a.IPNet.String()] = true
	}
	if !found["2001:db8:1::2/64"] || !found["2001:db8:2::1/128"] {
		t.Fatalf("addresses: %v", found)
	}
	routes, _ := netlink.RouteListFiltered(netlink.FAMILY_V6, &netlink.Route{Table: 4607}, netlink.RT_FILTER_TABLE)
	if len(routes) != 1 || routes[0].Gw.String() != "2001:db8:1::1" || routes[0].Protocol != RouteProto {
		t.Fatalf("table 4607: %+v", routes)
	}
	if got := len(ours(t, 4607)); got != 2 {
		t.Fatalf("want rules from the prefix and from the inner address, once each; got %d", got)
	}

	cfg.Prefixes = []netip.Prefix{netip.MustParsePrefix("2001:db8:3::/48")}
	if _, err := b.ensure(cfg); err != nil {
		t.Fatal(err)
	}
	for _, r := range ours(t, 4607) {
		if r.Src.String() == "2001:db8:2::/48" {
			t.Fatal("the rule of the removed prefix is still there")
		}
	}

	cfg.DefaultEgress, cfg.EgressSrc = true, netip.MustParseAddr("2001:db8:2::1")
	for i := 0; i < 2; i++ {
		if note, err := b.ensureEgress(cfg); err != nil || note != "" {
			t.Fatalf("egress #%d: note=%q err=%v", i, note, err)
		}
	}
	def := mainDefaults()
	if len(def) != 1 || def[0].Src.String() != "2001:db8:2::1" || def[0].Priority != EgressMetric || def[0].Protocol != RouteProto {
		t.Fatalf("main defaults: %+v", def)
	}
	b.dropEgress(7)
	if len(mainDefaults()) != 0 {
		t.Fatal("egress route survived dropEgress")
	}
	nat := &netlink.Route{LinkIndex: link.Attrs().Index, Table: 254, Protocol: 9, Family: netlink.FAMILY_V6, Dst: defaultDst(), Priority: 1024}
	if err := netlink.RouteAdd(nat); err != nil {
		t.Fatal(err)
	}
	if note, err := b.ensureEgress(cfg); err != nil || note == "" {
		t.Fatalf("a native default must produce a note: %q %v", note, err)
	}
	if d := mainDefaults(); len(d) != 1 || d[0].Protocol != 9 {
		t.Fatalf("native default must stay alone: %+v", d)
	}
	_ = netlink.RouteDel(nat)

	b.remove(7)
	if _, err := netlink.LinkByName("lx6t7"); err == nil {
		t.Fatal("link survived remove")
	}
	if len(ours(t, 4607)) != 0 {
		t.Fatal("tagged rules survived remove")
	}
	rest, _ := netlink.RuleList(netlink.FAMILY_V6)
	kept := false
	for _, r := range rest {
		kept = kept || (r.Priority == 100 && r.Table == 252)
	}
	if !kept {
		t.Fatal("a foreign rule was removed")
	}

	manual := &netlink.Addr{IPNet: &net.IPNet{IP: net.ParseIP("2001:db8:9::77"), Mask: net.CIDRMask(128, 128)}}
	if err := netlink.AddrAdd(lo, manual); err != nil {
		t.Fatal(err)
	}
	if err := b.ensureLocal([]netip.Addr{netip.MustParseAddr("2001:db8:9::1"), netip.MustParseAddr("2001:db8:9::77")}); err != nil {
		t.Fatal(err)
	}
	loAddrs, _ := netlink.AddrList(lo, netlink.FAMILY_V6)
	hasLo := false
	for _, a := range loAddrs {
		hasLo = hasLo || a.IP.String() == "2001:db8:9::1"
	}
	if !hasLo {
		t.Fatal("canonical not added on lo")
	}
	// A restart keeps knowing what it added, and an address added by hand stays.
	b2 := newBackend().(*linuxBackend)
	b2.statePath = b.statePath
	b2.loadLo()
	_ = b2.ensureLocal(nil)
	loAddrs, _ = netlink.AddrList(lo, netlink.FAMILY_V6)
	manualLeft := false
	for _, a := range loAddrs {
		if a.IP.String() == "2001:db8:9::1" {
			t.Fatal("canonical not removed from lo")
		}
		manualLeft = manualLeft || a.IP.String() == "2001:db8:9::77"
	}
	if !manualLeft {
		t.Fatal("an address added by hand was removed")
	}
}

func TestSaveLoWritesOnlyOnChange(t *testing.T) {
	b := &linuxBackend{lo: map[netip.Addr]bool{netip.MustParseAddr("2001:db8::1"): true}, statePath: filepath.Join(t.TempDir(), "lo.json")}
	b.saveLo()
	first, err := os.Stat(b.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(b.statePath, first.ModTime().Add(-time.Hour), first.ModTime().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	b.saveLo()
	again, _ := os.Stat(b.statePath)
	if !again.ModTime().Before(first.ModTime()) {
		t.Fatal("an unchanged set must not rewrite the state file")
	}
	b.lo[netip.MustParseAddr("2001:db8::2")] = true
	b.saveLo()
	raw, _ := os.ReadFile(b.statePath)
	if !strings.Contains(string(raw), "2001:db8::2") {
		t.Fatalf("a changed set must be written: %s", raw)
	}
}

func TestWireguardCommandsKeepSecretsOffTheCommandLine(t *testing.T) {
	c := Config{
		ID: 7, Type: "wireguard", Remote: "vpn.example:51820", WgPrivateKey: "PRIV-SECRET", WgPeerPublicKey: "PEER-PUB",
		WgPresharedKey: "PSK-SECRET", WgKeepalive: 15, WgListenPort: 51821,
	}
	cmds, err := wireguardCommands("lx6t7", c)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 2 {
		t.Fatalf("want a base call and a preshared-key call, got %d", len(cmds))
	}
	wantBase := "set lx6t7 private-key /dev/stdin listen-port 51821 peer PEER-PUB endpoint vpn.example:51820 allowed-ips ::/0,0.0.0.0/0 persistent-keepalive 15"
	if got := strings.Join(cmds[0].args, " "); got != wantBase {
		t.Fatalf("base call:\n got %s\nwant %s", got, wantBase)
	}
	if cmds[0].stdin != "PRIV-SECRET\n" {
		t.Fatalf("private key must go on stdin, got %q", cmds[0].stdin)
	}
	if got := strings.Join(cmds[1].args, " "); got != "set lx6t7 peer PEER-PUB preshared-key /dev/stdin" {
		t.Fatalf("preshared call: %s", got)
	}
	if cmds[1].stdin != "PSK-SECRET\n" {
		t.Fatalf("preshared key must go on stdin, got %q", cmds[1].stdin)
	}
	for _, cmd := range cmds {
		for _, a := range cmd.args {
			if strings.Contains(a, "SECRET") {
				t.Fatalf("a secret reached the command line: %v", cmd.args)
			}
		}
	}
}

func TestWireguardCommandsClearAnOldPresharedKeyAndTurnKeepaliveOff(t *testing.T) {
	c := Config{ID: 1, Type: "wireguard", Remote: "[2001:db8::1]:51820", WgPrivateKey: "k", WgPeerPublicKey: "p"}
	cmds, err := wireguardCommands("lx6t1", c)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cmds[0].args, " "); !strings.Contains(got, "persistent-keepalive 0") || !strings.Contains(got, "listen-port 0") {
		t.Fatalf("keepalive and listen port must be set explicitly so a reconfigure resets them: %s", got)
	}
	if got := strings.Join(cmds[1].args, " "); got != "set lx6t1 peer p preshared-key /dev/null" || cmds[1].stdin != "" {
		t.Fatalf("an unset preshared key must be cleared from the interface: %s %q", got, cmds[1].stdin)
	}
}

func TestWireguardCommandsRejectABadEndpoint(t *testing.T) {
	if _, err := wireguardCommands("lx6t1", Config{Remote: "no-port"}); err == nil || !strings.Contains(err.Error(), "no-port") {
		t.Fatalf("want an endpoint error naming the value, got %v", err)
	}
}

func TestEgressRouteViaBrokerGatewayWithSource(t *testing.T) {
	c := Config{ID: 7, InnerRemote: netip.MustParseAddr("2001:db8:1::1"), EgressSrc: netip.MustParseAddr("2001:db8:5::1")}
	r := egressRoute(c, 12)
	if r.Table != 254 || r.Protocol != RouteProto || r.Priority != EgressMetric || r.LinkIndex != 12 {
		t.Fatalf("route identity: %+v", r)
	}
	if r.Dst.String() != "::/0" || r.Gw.String() != "2001:db8:1::1" || r.Src.String() != "2001:db8:5::1" {
		t.Fatalf("route addressing: dst=%v gw=%v src=%v", r.Dst, r.Gw, r.Src)
	}
}

func TestEgressRouteDevOnlyWithoutGateway(t *testing.T) {
	r := egressRoute(Config{ID: 7}, 12)
	if r.Gw != nil || r.Src != nil {
		t.Fatalf("no gateway and no source known: %+v", r)
	}
}
