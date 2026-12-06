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
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

type fakeNft struct {
	loads []string
	cmds  []string
	fail  bool
	// tables is what "list tables" reports; noJhash makes loads of text with jhash fail.
	tables  []string
	noJhash bool
}

func (f *fakeNft) run(stdin string, args ...string) (string, error) {
	if f.fail {
		return "boom", errors.New("exit 1")
	}
	if len(args) == 2 && args[0] == "list" {
		var b strings.Builder
		for _, n := range f.tables {
			b.WriteString("table inet " + n + "\n")
		}
		return b.String(), nil
	}
	if f.noJhash && len(args) > 0 && args[0] == "-f" && strings.Contains(stdin, "jhash") {
		return "Error: jhash expression is not supported", errors.New("exit 1")
	}
	if len(args) > 0 && args[0] == "-f" {
		f.loads = append(f.loads, stdin)
	} else {
		f.cmds = append(f.cmds, strings.Join(args, " "))
	}
	return "", nil
}

func entry(pick addrpool.Mode) Entry {
	spec := addrpool.Spec{Ban6: 64, Ban4: 32, Canonical6: netip.MustParseAddr("2001:db8:1::1"), Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/48")}}
	return Entry{Key: "awgo-3", Params: spraysnippet.Params{
		Lane: addrpool.LaneCanonical, Pick: pick, V6: true, Spec: spec,
		Cfg:   addrpool.LaneConfig{Lane: addrpool.LaneCanonical, PortStart: 41000, PortEnd: 41999},
		Plan:  addrpool.Sizing{Addrs: 3, Ports: 2, ClientPorts: 4},
		Epoch: 1, ServerPort: 51820, IntervalSec: 30,
	}}
}

func TestReconcileLoadsOnceAndReplacesOnChange(t *testing.T) {
	f := &fakeNft{}
	m := newManager(f.run, func() time.Time { return time.Unix(1000, 0) })
	m.Reconcile([]Entry{entry(addrpool.PickPacket)})
	m.Reconcile([]Entry{entry(addrpool.PickPacket)})
	if len(f.loads) != 1 || !strings.Contains(f.loads[0], "table inet lucx_spray_awgo_3 {") {
		t.Fatalf("an unchanged entry loads once: %d", len(f.loads))
	}
	e := entry(addrpool.PickPacket)
	e.Params.Epoch = 2
	m.Reconcile([]Entry{e})
	if len(f.loads) != 2 {
		t.Fatalf("a new epoch reloads: %d", len(f.loads))
	}
}

func TestReconcileDeletesRemovedEntriesOnly(t *testing.T) {
	f := &fakeNft{}
	m := newManager(f.run, time.Now)
	m.Reconcile([]Entry{entry(addrpool.PickPacket)})
	m.Reconcile(nil)
	if len(f.cmds) != 1 || f.cmds[0] != "delete table inet lucx_spray_awgo_3" {
		t.Fatalf("only the owned table is deleted: %v", f.cmds)
	}
}

func TestTickRotatesIntervalPickAndSkipsOthers(t *testing.T) {
	f := &fakeNft{}
	now := time.Unix(0, 0)
	m := newManager(f.run, func() time.Time { return now })
	m.Reconcile([]Entry{entry(addrpool.PickInterval), func() Entry { e := entry(addrpool.PickPacket); e.Key = "awgo-4"; return e }()})
	if len(f.loads) != 2 {
		t.Fatalf("both load: %d", len(f.loads))
	}
	m.Tick(now.Add(10 * time.Second))
	if len(f.loads) != 2 {
		t.Fatal("same slot must not reload")
	}
	m.Tick(now.Add(31 * time.Second))
	if len(f.loads) != 3 || f.loads[2] == f.loads[0] && f.loads[2] == f.loads[1] {
		t.Fatalf("next slot reloads the interval entry only: %d", len(f.loads))
	}
}

func TestApplyErrorIsReportedAndRetried(t *testing.T) {
	f := &fakeNft{fail: true}
	m := newManager(f.run, time.Now)
	m.Reconcile([]Entry{entry(addrpool.PickPacket)})
	if m.Errors()["awgo-3"] == "" {
		t.Fatal("error must be recorded")
	}
	f.fail = false
	m.Reconcile([]Entry{entry(addrpool.PickPacket)})
	if len(f.loads) != 1 || len(m.Errors()) != 0 {
		t.Fatal("a failed entry is retried and the error cleared")
	}
}

func TestInvalidParamsAreReportedNotLoaded(t *testing.T) {
	f := &fakeNft{}
	m := newManager(f.run, time.Now)
	e := entry(addrpool.PickPacket)
	e.Params.ServerPort = 0
	m.Reconcile([]Entry{e})
	if len(f.loads) != 0 || m.Errors()["awgo-3"] == "" {
		t.Fatal("invalid params must not reach nft")
	}
}

func TestReconcileSweepsOrphanTablesOfThisPackageOnly(t *testing.T) {
	f := &fakeNft{tables: []string{"lucx_spray_awgo_9", "lucx_spray", "lucx_pool_3", "filter"}}
	m := newManager(f.run, time.Now)
	m.Reconcile(nil)
	if len(f.cmds) != 1 || f.cmds[0] != "delete table inet lucx_spray_awgo_9" {
		t.Fatalf("only the orphan with our prefix goes: %v", f.cmds)
	}
}

func TestSessionPickFallsBackWhenTheKernelHasNoJhash(t *testing.T) {
	f := &fakeNft{noJhash: true}
	m := newManager(f.run, time.Now)
	m.Reconcile([]Entry{entry(addrpool.PickSession)})
	if len(m.Errors()) != 0 || len(f.loads) != 1 || strings.Contains(f.loads[0], "jhash") {
		t.Fatalf("want the fallback loaded, errors %v loads %d", m.Errors(), len(f.loads))
	}
}

func TestSessionEntryRendersJhashAndAFallback(t *testing.T) {
	m := newManager((&fakeNft{}).run, time.Now)
	main, fb, err := m.render(entry(addrpool.PickSession), time.Unix(0, 0))
	if err != nil || !strings.Contains(main, "jhash") || fb == "" || strings.Contains(fb, "jhash") {
		t.Fatalf("main has jhash %v, fallback %q, err %v", strings.Contains(main, "jhash"), fb, err)
	}
}

func TestFallbackKeepsRotatingWithTheClock(t *testing.T) {
	f := &fakeNft{noJhash: true}
	now := time.Unix(0, 0)
	m := newManager(f.run, func() time.Time { return now })
	m.Reconcile([]Entry{entry(addrpool.PickSession)})
	if len(f.loads) != 1 {
		t.Fatalf("fallback loads once: %d", len(f.loads))
	}
	now = now.Add(31 * time.Second)
	m.Tick(now)
	if len(f.loads) != 2 || f.loads[0] == f.loads[1] {
		t.Fatalf("the fallback must move to the next slot: %d loads", len(f.loads))
	}
	m.Tick(now)
	if len(f.loads) != 2 {
		t.Fatal("an unchanged slot loads nothing")
	}
}
