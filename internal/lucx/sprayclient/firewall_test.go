// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sprayclient

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// fakeFw mimics the INPUT chains of iptables and ip6tables.
type fakeFw struct {
	chains map[string][]string
	calls  []string
	absent map[string]bool
}

func newFakeFw() *fakeFw { return &fakeFw{chains: map[string][]string{}, absent: map[string]bool{}} }

func (f *fakeFw) run(bin string, args ...string) (string, error) {
	if f.absent[bin] {
		return "", errors.New("not found")
	}
	f.calls = append(f.calls, bin+" "+strings.Join(args, " "))
	if len(args) < 4 || args[0] != "-w" {
		return "", errors.New("bad args")
	}
	switch args[2] {
	case "-S":
		var b strings.Builder
		b.WriteString("-P INPUT DROP\n")
		for _, r := range f.chains[bin] {
			b.WriteString("-A INPUT " + r + "\n")
		}
		return b.String(), nil
	case "-I":
		f.chains[bin] = append([]string{strings.Join(args[5:], " ")}, f.chains[bin]...)
	case "-D":
		spec := strings.Join(args[4:], " ")
		for i, r := range f.chains[bin] {
			if strings.ReplaceAll(r, "\"", "") == spec {
				f.chains[bin] = append(f.chains[bin][:i:i], f.chains[bin][i+1:]...)
				return "", nil
			}
		}
		return "no such rule", errors.New("exit 1")
	}
	return "", nil
}

func fwManager(f *fakeFw) *Manager {
	m := newManager((&fakeNft{}).run, func() time.Time { return time.Unix(1000, 0) })
	m.fw = f.run
	return m
}

func TestReplyRuleAcceptsFoldedReplies(t *testing.T) {
	e := entry(addrpool.PickPacket)
	e.Params.Lane = addrpool.LaneSpray
	e.Params.ClientListen = 51821
	f := newFakeFw()
	fwManager(f).Reconcile([]Entry{e})
	if len(f.chains["ip6tables"]) != 1 || len(f.chains["iptables"]) != 0 {
		t.Fatalf("one ip6tables rule only: %v", f.chains)
	}
	r := f.chains["ip6tables"][0]
	for _, want := range []string{"-s 2001:db8:1::1", "-p udp", "--sport 51820", "--dport 51821", "--comment lucx-spray-reply:awgo-3:", "-j ACCEPT"} {
		if !strings.Contains(r, want) {
			t.Errorf("rule %q lacks %q", r, want)
		}
	}
}

func TestReplyRuleIsIdempotentAndFollowsChanges(t *testing.T) {
	e := entry(addrpool.PickPacket)
	e.Params.ClientListen = 51821
	f := newFakeFw()
	m := fwManager(f)
	m.Reconcile([]Entry{e})
	m.Reconcile([]Entry{e})
	if len(f.chains["ip6tables"]) != 1 {
		t.Fatalf("a second reconcile adds nothing: %v", f.chains)
	}
	e.Params.ClientListen = 51900
	m.Reconcile([]Entry{e})
	if c := f.chains["ip6tables"]; len(c) != 1 || !strings.Contains(c[0], "--dport 51900") {
		t.Fatalf("a changed listen port replaces the rule: %v", c)
	}
}

func TestReplyRuleRemovedWithOutboundAndSweptOnStart(t *testing.T) {
	f := newFakeFw()
	f.chains["iptables"] = []string{"-s 10.0.0.1/32 -p udp -m udp --sport 1 -m comment --comment lucx-spray-reply:awgo-9:10.0.0.1:1:any -j ACCEPT", "-p tcp -m tcp --dport 22 -j ACCEPT"}
	m := fwManager(f)
	e := entry(addrpool.PickPacket)
	m.Reconcile([]Entry{e})
	if len(f.chains["iptables"]) != 1 || !strings.Contains(f.chains["iptables"][0], "--dport 22") {
		t.Fatalf("the stale rule goes, foreign rules stay: %v", f.chains["iptables"])
	}
	m.Reconcile(nil)
	if len(f.chains["ip6tables"]) != 0 {
		t.Fatalf("a removed outbound drops its rule: %v", f.chains["ip6tables"])
	}
	m.Reconcile([]Entry{e})
	m.StopAll()
	if len(f.chains["ip6tables"]) != 0 {
		t.Fatalf("StopAll drops the rules: %v", f.chains["ip6tables"])
	}
}

func TestReplyRuleSkippedForHopAndMissingBinary(t *testing.T) {
	e := entry(addrpool.PickPacket)
	e.Params.Lane = addrpool.LaneHop
	f := newFakeFw()
	fwManager(f).Reconcile([]Entry{e})
	if len(f.chains["ip6tables"]) != 0 {
		t.Fatalf("hop replies are tracked: %v", f.chains)
	}
	f = newFakeFw()
	f.absent["ip6tables"] = true
	fwManager(f).Reconcile([]Entry{entry(addrpool.PickPacket)})
}

func TestReplyRuleIPv4(t *testing.T) {
	e := entry(addrpool.PickPacket)
	e.Params.V6 = false
	e.Params.Spec.Canonical4 = netip.MustParseAddr("192.0.2.1")
	f := newFakeFw()
	fwManager(f).Reconcile([]Entry{e})
	if len(f.chains["iptables"]) != 1 || !strings.Contains(f.chains["iptables"][0], "-s 192.0.2.1") {
		t.Fatalf("%v", f.chains)
	}
}
