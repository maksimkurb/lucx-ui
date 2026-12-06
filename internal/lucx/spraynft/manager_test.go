// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraynft

import (
	"errors"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// fakeNft models only what the manager asks of nft: the table list, ownership markers and loads.
type fakeNft struct {
	tables  map[string]string // name -> body
	loads   int
	deleted []string
	failC   func(text string) string
	json    string
}

func (f *fakeNft) run(stdin string, args ...string) (string, error) {
	switch {
	case len(args) == 2 && args[0] == "list" && args[1] == "tables":
		var b strings.Builder
		for n := range f.tables {
			b.WriteString("table inet " + n + "\n")
		}
		return b.String(), nil
	case len(args) == 4 && args[0] == "list" && args[1] == "table":
		body, ok := f.tables[args[3]]
		if !ok {
			return "", errors.New("no such table")
		}
		return body, nil
	case len(args) == 5 && args[0] == "-j":
		return f.json, nil
	case len(args) == 4 && args[0] == "delete":
		f.deleted = append(f.deleted, args[3])
		delete(f.tables, args[3])
		return "", nil
	case args[0] == "-c":
		if f.failC != nil {
			if msg := f.failC(stdin); msg != "" {
				return msg, errors.New("exit 1")
			}
		}
		return "", nil
	case args[0] == "-f":
		f.loads++
		for _, l := range strings.Split(stdin, "\n") {
			if strings.HasPrefix(l, "table inet ") && strings.HasSuffix(l, "{") {
				f.tables[strings.Fields(l)[2]] = stdin
			}
		}
		return "", nil
	}
	return "", errors.New("unexpected nft call")
}

func tableFor(id int) Table {
	tb := goldenCases()["hop"]
	tb.InboundID = id
	return tb
}

func TestManagerLoadsOnceAndReloadsWhenTheTableVanishes(t *testing.T) {
	f := &fakeNft{tables: map[string]string{}}
	m := newManager(f.run)
	if errs := m.Reconcile([]Table{tableFor(7)}); len(errs) != 0 {
		t.Fatal(errs)
	}
	m.Reconcile([]Table{tableFor(7)})
	if f.loads != 1 {
		t.Fatalf("an unchanged table must not be reloaded, loads=%d", f.loads)
	}
	delete(f.tables, "lucx_pool_7")
	m.Reconcile([]Table{tableFor(7)})
	if f.loads != 2 {
		t.Fatalf("a flushed table must be restored, loads=%d", f.loads)
	}
	changed := tableFor(7)
	changed.Lanes[0].Epoch = 9
	changed.Lanes = append([]LaneTable(nil), changed.Lanes...)
	changed.Lanes[0].Cfg.PortEnd = 40500
	m.Reconcile([]Table{changed})
	if f.loads != 3 {
		t.Fatalf("a changed table must be reloaded, loads=%d", f.loads)
	}
}

func TestManagerNeverTouchesForeignTables(t *testing.T) {
	f := &fakeNft{tables: map[string]string{
		"lucx_pool_7": "table inet lucx_pool_7 { chain x { } }", // same name, no owner marker
		"lucx_pool_8": "table inet lucx_pool_8 { # " + OwnerComment + "\n }",
		"lucx_pool_9": "table inet lucx_pool_9 { chain y { } }", // not wanted, not ours
	}}
	m := newManager(f.run)
	errs := m.Reconcile([]Table{tableFor(7)})
	if err := errs[7]; err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("a foreign table of the same name must be refused, got %v", err)
	}
	if f.loads != 0 {
		t.Fatal("nothing may be loaded over a foreign table")
	}
	if len(f.deleted) != 1 || f.deleted[0] != "lucx_pool_8" {
		t.Fatalf("only the owned orphan goes: %v", f.deleted)
	}
	if _, ok := f.tables["lucx_pool_9"]; !ok {
		t.Fatal("a foreign table was removed")
	}
}

func TestManagerFallsBackWithoutCtTimeout(t *testing.T) {
	f := &fakeNft{tables: map[string]string{}}
	f.failC = func(text string) string {
		if strings.Contains(text, "ct timeout") {
			return "Error: Could not process rule: No such file or directory\n ct timeout hop_udp6"
		}
		return ""
	}
	m := newManager(f.run)
	if errs := m.Reconcile([]Table{tableFor(7)}); len(errs) != 0 {
		t.Fatal(errs)
	}
	if strings.Contains(f.tables["lucx_pool_7"], "ct timeout") {
		t.Fatal("the loaded table must not use ct timeout objects")
	}
	if !strings.Contains(f.tables["lucx_pool_7"], "dnat") {
		t.Fatal("the hop lane itself must still be loaded")
	}
}

func TestManagerReportsInvalidTablesPerInbound(t *testing.T) {
	f := &fakeNft{tables: map[string]string{}}
	m := newManager(f.run)
	bad := tableFor(5)
	bad.Lanes = append(bad.Lanes, LaneTable{Cfg: addrpool.LaneConfig{Lane: addrpool.LaneSpray, PortStart: 50000, PortEnd: 50010}})
	errs := m.Reconcile([]Table{bad, tableFor(6)})
	if errs[5] == nil || errs[6] != nil {
		t.Fatalf("errors: %v", errs)
	}
	if _, ok := f.tables["lucx_pool_6"]; !ok {
		t.Fatal("a bad inbound must not block the others")
	}
}

func TestCountersCountInboundRulesOnce(t *testing.T) {
	f := &fakeNft{tables: map[string]string{}, json: `{"nftables":[{"metainfo":{}},
	{"rule":{"chain":"prerouting_raw","comment":"lucx mirror lucx-ui:address-pool","expr":[{"match":{}},{"counter":{"packets":3,"bytes":300}}]}},
	{"rule":{"chain":"prerouting_raw","comment":"lucx mirror lucx-ui:address-pool","expr":[{"counter":{"packets":2,"bytes":100}}]}},
	{"rule":{"chain":"output_raw","comment":"lucx mirror lucx-ui:address-pool","expr":[{"counter":{"packets":50,"bytes":5000}}]}},
	{"rule":{"chain":"prerouting_raw","comment":"lucx hop lucx-ui:address-pool","expr":[{"counter":{"packets":40,"bytes":4000}}]}},
	{"rule":{"chain":"prerouting_nat","comment":"lucx hop","expr":[{"counter":{"packets":4,"bytes":400}}]}},
	{"rule":{"chain":"prerouting_raw","comment":"lucx flowlabel lucx-ui:address-pool","expr":[{"counter":{"packets":9,"bytes":9}}]}},
	{"rule":{"chain":"x","comment":"foreign","expr":[{"counter":{"packets":7,"bytes":7}}]}}]}`}
	got, loaded := newManager(f.run).Counters(4)
	if !loaded || got["mirror"] != (Counter{Packets: 5, Bytes: 400}) || got["hop"].Packets != 40 || got["foreign"].Packets != 0 {
		t.Fatalf("counters: %+v loaded %v", got, loaded)
	}
	if _, loaded := newManager((&fakeNft{tables: map[string]string{}, json: ""}).run).Counters(4); loaded {
		t.Fatal("an answer that is not nft JSON is not a loaded table")
	}
}
