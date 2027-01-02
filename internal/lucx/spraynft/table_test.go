// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraynft

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

func pfx(s ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, v := range s {
		out = append(out, netip.MustParsePrefix(v))
	}
	return out
}

func testSpec() addrpool.Spec {
	return addrpool.Spec{
		Ban6: 64, Ban4: 32,
		Canonical6: netip.MustParseAddr("2001:db8:1::1"), Canonical4: netip.MustParseAddr("198.51.100.1"),
		Prefixes: pfx("2001:db8:1::/48", "198.51.100.0/29"),
	}
}

func lane(k addrpool.Lane, a, b int, epoch int) LaneTable {
	lc := addrpool.LaneConfig{Lane: k, PortStart: a, PortEnd: b}
	if k == addrpool.LaneMirror {
		lc.ClientPortStart, lc.ClientPortEnd = 20000, 20031
	}
	return LaneTable{Cfg: lc, Plan: addrpool.Sizing{Addrs: 3, Ports: 2, ClientPorts: 4}, Epoch: epoch}
}

func goldenCases() map[string]Table {
	v6only := testSpec()
	v6only.Prefixes = pfx("2001:db8:1::/48")
	return map[string]Table{
		"hop":       {InboundID: 7, Listen: 51820, Spec: testSpec(), CtTimeout: true, Lanes: []LaneTable{lane(addrpool.LaneHop, 40000, 40999, 1)}},
		"mirror":    {InboundID: 7, Listen: 51820, Spec: v6only, Lanes: []LaneTable{lane(addrpool.LaneMirror, 41000, 41999, 1)}},
		"spray":     {InboundID: 7, Listen: 51820, Spec: v6only, Lanes: []LaneTable{lane(addrpool.LaneSpray, 42000, 42003, 1)}},
		"canonical": {InboundID: 7, Listen: 51820, Spec: v6only, Lanes: []LaneTable{lane(addrpool.LaneCanonical, 43000, 43999, 1)}},
	}
}

func TestGenerateMatchesReviewedGolden(t *testing.T) {
	for name, tb := range goldenCases() {
		t.Run(name, func(t *testing.T) {
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				got, gerr := Generate(tb)
				if gerr != nil {
					t.Fatal(gerr)
				}
				if werr := os.WriteFile("testdata/"+name+".golden", []byte(got), 0o644); werr != nil {
					t.Fatal(werr)
				}
			}
			want, err := os.ReadFile("testdata/" + name + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			got, err := Generate(tb)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("output differs from testdata/%s.golden:\n%s", name, got)
			}
		})
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	tb := goldenCases()["mirror"]
	a, _ := Generate(tb)
	b, _ := Generate(tb)
	if a != b {
		t.Fatal("the same input must render the same table")
	}
}

func TestMirrorKeepsThePreviousEpochSoClientsSwitchWithoutAGap(t *testing.T) {
	tb := goldenCases()["mirror"]
	tb.Lanes[0].Epoch = 4
	at4, _ := Generate(tb)
	prevKeys := addrpool.Derive(tb.Spec, tb.Lanes[0].Cfg, tb.Lanes[0].Plan, 3).V6.ClientPorts
	tb.Lanes[0].Epoch = 5
	at5, _ := Generate(tb)
	for _, p := range prevKeys {
		if !strings.Contains(at4, "\n            "+itoa(p)+" : ") {
			t.Fatalf("epoch 4 must still hold the epoch 3 port %d", p)
		}
	}
	oldEpoch4 := addrpool.Derive(tb.Spec, tb.Lanes[0].Cfg, tb.Lanes[0].Plan, 4).V6.ClientPorts
	for _, p := range oldEpoch4 {
		if !strings.Contains(at5, "\n            "+itoa(p)+" : ") {
			t.Fatalf("epoch 5 must still hold the epoch 4 port %d", p)
		}
	}
	for _, p := range prevKeys {
		if strings.Contains(at5, "\n            "+itoa(p)+" : ") {
			t.Fatalf("epoch 5 must have dropped the epoch 3 port %d", p)
		}
	}
}

func itoa(p uint16) string { return strconv.Itoa(int(p)) }

func TestValidate(t *testing.T) {
	ok := goldenCases()["hop"]
	mut := func(f func(*Table)) Table {
		c := ok
		c.Lanes = append([]LaneTable(nil), ok.Lanes...)
		f(&c)
		return c
	}
	cases := []struct {
		name string
		t    Table
		want string
	}{
		{"valid", ok, ""},
		{"no lanes", mut(func(t *Table) { t.Lanes = nil }), "no lanes"},
		{"listen inside range", mut(func(t *Table) { t.Listen = 40500 }), "contains the listen port"},
		{"overlapping lanes", mut(func(t *Table) { t.Lanes = append(t.Lanes, lane(addrpool.LaneCanonical, 40900, 41100, 1)) }), "overlap"},
		{"same lane twice", mut(func(t *Table) { t.Lanes = append(t.Lanes, lane(addrpool.LaneHop, 45000, 45010, 1)) }), "twice"},
		{"spray with another lane", mut(func(t *Table) { t.Lanes = append(t.Lanes, lane(addrpool.LaneSpray, 45000, 45010, 1)) }), "no other lane"},
		{"mirror without client ports", mut(func(t *Table) {
			l := lane(addrpool.LaneMirror, 45000, 45010, 1)
			l.Cfg.ClientPortStart, l.Cfg.ClientPortEnd = 0, 0
			t.Lanes = append(t.Lanes, l)
		}), "client source-port range"},
		{"canonical outside the pool", mut(func(t *Table) { t.Spec.Canonical6 = netip.MustParseAddr("2001:db9::1") }), "outside the pool"},
		{"missing canonical", mut(func(t *Table) { t.Spec.Canonical4 = netip.Addr{} }), "no canonical IPv4"},
		{"bad ports", mut(func(t *Table) { t.Lanes[0].Cfg.PortEnd = 10 }), "invalid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Validate(c.t)
			if c.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
}

// nft parses and type-checks the table without loading it. Inside an unprivileged namespace the
// kernel stage cannot load expression modules, so only those errors are tolerated.
func TestGeneratedTablesPassNftCheck(t *testing.T) {
	if os.Getenv("LUCX_NFT_CHECK_TEST") != "1" {
		t.Skip("opt-in: needs nft and unshare")
	}
	for name, tb := range goldenCases() {
		t.Run(name, func(t *testing.T) {
			text, err := Generate(tb)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("unshare", "--user", "--map-root-user", "--net", "nft", "-c", "-f", "-")
			cmd.Stdin = strings.NewReader(text)
			out, err := cmd.CombinedOutput()
			if err == nil {
				return
			}
			for _, l := range strings.Split(string(out), "\n") {
				kernelStage := strings.Contains(l, "Could not process rule: No such file or directory") ||
					strings.Contains(l, "Could not process rule: Operation not permitted") ||
					strings.HasPrefix(l, "Error: Operation not permitted") || strings.HasPrefix(l, "Error: No such file or directory")
				if strings.Contains(l, "Error:") && !kernelStage {
					t.Fatalf("nft rejects the table: %s\n%s", l, out)
				}
			}
		})
	}
}

func TestRepliesAreRewrittenOnlyForLearnedPeers(t *testing.T) {
	for _, name := range []string{"mirror", "spray"} {
		out, err := Generate(goldenCases()[name])
		if err != nil {
			t.Fatal(err)
		}
		key := " . udp sport }"
		reply := "ip6 daddr . udp dport @peers6"
		if name == "spray" {
			// Many source ports would fill a set keyed on them: spray keys on the address alone.
			key, reply = " }", "ip6 daddr @peers6"
		}
		for _, want := range []string{"set peers6 {", "flags dynamic,timeout", "update @peers6 { ip6 saddr" + key, reply} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: missing %q: a hop client or a direct canonical client would get its replies rewritten", name, want)
			}
		}
	}
	out, _ := Generate(goldenCases()["canonical"])
	if strings.Contains(out, "peers") {
		t.Error("canonical lane rewrites no replies and needs no peers set")
	}
}

func TestMirrorPrevEpochComesFromTheStoredOldConfig(t *testing.T) {
	tb := goldenCases()["mirror"]
	l := tb.Lanes[0]
	l.Epoch = 5
	// The previous epoch was built with a smaller plan than the current one.
	old := l.Plan
	old.Addrs, old.Ports = max(old.Addrs-1, 1), max(old.Ports-1, 1)
	l.Prev = &PrevEpoch{Spec: tb.Spec, Cfg: l.Cfg, Plan: old, Epoch: 4}
	_, prev := mirrorTables(tb, l, true)
	want := addrpool.Derive(tb.Spec, l.Cfg, old, 4).V6
	if fmt.Sprint(prev.S2A) != fmt.Sprint(want.S2A) {
		t.Fatalf("prev must be the old config's table")
	}
	l.Prev = nil
	_, naive := mirrorTables(tb, l, true)
	if fmt.Sprint(naive.S2A) == fmt.Sprint(want.S2A) {
		t.Fatal("the test must tell the stored config from the recomputed one")
	}
}

func TestClientPoolRewritesReplyAddress(t *testing.T) {
	tb := goldenCases()["spray"]
	tb.ClientPools = []ClientPool{{Key: "c0", Prefixes: pfx("2001:db8:aa::/56")}}
	out, err := Generate(tb)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"set cpool_c06 {", "elements = { 2001:db8:aa::/56 }", "map caddr_c06 {",
		"ip6 daddr @cpool_c06", "ip6 daddr set numgen random mod",
		"comment \"lucx spray spray lucx-ui:address-pool\"",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	addrs := clientPoolAddrs(tb.ClientPools[0], true, tb.Lanes[0].Epoch)
	for _, a := range addrs {
		if !strings.Contains(out, a.String()) {
			t.Fatalf("address %s is missing from the map", a)
		}
	}
	if got := clientPoolAddrs(tb.ClientPools[0], false, 1); got != nil {
		t.Fatalf("a v6 client pool must add no v4 map, got %v", got)
	}
}

func TestClientPoolNeedsSpray(t *testing.T) {
	tb := goldenCases()["mirror"]
	tb.ClientPools = []ClientPool{{Key: "c0", Prefixes: pfx("2001:db8:aa::/56")}}
	if err := Validate(tb); err == nil {
		t.Fatal("a client pool without a spray lane must be refused")
	}
	bad := goldenCases()["spray"]
	bad.ClientPools = []ClientPool{{Key: "c0", Prefixes: pfx("2001:db8::/8")}}
	if err := Validate(bad); err == nil {
		t.Fatal("a too wide client prefix must be refused")
	}
	dup := goldenCases()["spray"]
	dup.ClientPools = []ClientPool{{Key: "c0", Prefixes: pfx("2001:db8:aa::/56")}, {Key: "c0", Prefixes: pfx("2001:db8:bb::/56")}}
	if err := Validate(dup); err == nil {
		t.Fatal("a repeated key must be refused")
	}
}

// A dynamic set that is full makes `update` leave its rule. Spray has up to 1024x1024 address and
// port pairs against 65536 elements, so a count in the rewriting rule stops the traffic.
func TestFullSeenSetDoesNotStopTheRewrite(t *testing.T) {
	for name, tb := range goldenCases() {
		out, err := Generate(tb)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(out, "\n") {
			if _, rest, ok := strings.Cut(l, "update @seen_re"); ok && strings.Contains(rest, " set ") {
				t.Errorf("%s: a full set skips the rewrite in: %s", name, strings.TrimSpace(l))
			}
		}
	}
}
