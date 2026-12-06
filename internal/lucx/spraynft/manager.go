// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraynft

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// runner executes nft with text on stdin and returns its combined output.
type runner func(stdin string, args ...string) (string, error)

func execNft(stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nft", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// Manager keeps the per-inbound tables loaded. Only tables named lucx_pool_<id> that carry
// OwnerComment are ever replaced or removed.
type Manager struct {
	mu        sync.Mutex
	run       runner
	applied   map[int]string
	noTimeout bool
	last      map[int]string
}

var (
	defaultMgr  *Manager
	defaultOnce sync.Once
)

// GetManager returns the process-wide manager.
func GetManager() *Manager {
	defaultOnce.Do(func() { defaultMgr = newManager(execNft) })
	return defaultMgr
}

func newManager(r runner) *Manager { return &Manager{run: r, applied: map[int]string{}} }

func (m *Manager) listTables() (map[string]bool, error) {
	out, err := m.run("", "list", "tables")
	if err != nil {
		return nil, fmt.Errorf("nft list tables: %w: %s", err, strings.TrimSpace(out))
	}
	owned := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && f[0] == "table" && f[1] == "inet" && strings.HasPrefix(f[2], TablePrefix) {
			owned[f[2]] = true
		}
	}
	return owned, nil
}

func (m *Manager) isOurs(name string) bool {
	out, err := m.run("", "list", "table", "inet", name)
	return err == nil && strings.Contains(out, OwnerComment)
}

// Reconcile loads every table in want, replaces changed ones in one transaction each and
// removes owned tables that are no longer wanted. The result maps inbound id to its error.
func (m *Manager) Reconcile(want []Table) map[int]error {
	m.mu.Lock()
	defer m.mu.Unlock()
	errs := map[int]error{}
	have, err := m.listTables()
	if err != nil {
		for _, t := range want {
			errs[t.InboundID] = err
		}
		return errs
	}
	defer func() {
		m.last = map[int]string{}
		for id, e := range errs {
			m.last[id] = e.Error()
		}
	}()
	desired := map[string]bool{}
	for _, t := range want {
		name := TableName(t.InboundID)
		desired[name] = true
		if err := m.apply(t, have[name]); err != nil {
			errs[t.InboundID] = err
			logger.Warningf("address pool: inbound %d: %v", t.InboundID, err)
		}
	}
	for name := range have {
		if !desired[name] && m.isOurs(name) {
			if out, err := m.run("", "delete", "table", "inet", name); err != nil {
				logger.Warningf("address pool: remove %s: %v: %s", name, err, strings.TrimSpace(out))
			}
		}
	}
	for id := range m.applied {
		if !desired[TableName(id)] {
			delete(m.applied, id)
		}
	}
	return errs
}

func (m *Manager) apply(t Table, present bool) error {
	t.CtTimeout = t.CtTimeout && !m.noTimeout
	text, err := Generate(t)
	if err != nil {
		return err
	}
	if prev, ok := m.applied[t.InboundID]; ok && prev == text && present {
		return nil
	}
	if present && m.applied[t.InboundID] == "" && !m.isOurs(TableName(t.InboundID)) {
		return fmt.Errorf("table %s exists and is not owned by the panel", TableName(t.InboundID))
	}
	if out, err := m.run(text, "-c", "-f", "-"); err != nil {
		if t.CtTimeout && strings.Contains(out, "timeout") {
			m.noTimeout = true
			logger.Warning("address pool: ct timeout objects are unavailable, hop lanes use the default UDP timeouts")
			return m.apply(t, present)
		}
		return fmt.Errorf("nft rejected the table: %s", strings.TrimSpace(out))
	}
	if out, err := m.run(text, "-f", "-"); err != nil {
		return fmt.Errorf("nft load failed: %s", strings.TrimSpace(out))
	}
	m.applied[t.InboundID] = text
	return nil
}

// LastErrors is the error text per inbound id of the latest Reconcile.
func (m *Manager) LastErrors() map[int]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[int]string, len(m.last))
	for id, e := range m.last {
		out[id] = e
	}
	return out
}

// Counter is what the rules of one lane have matched since the table was loaded.
type Counter struct {
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
}

// Diag is the per-stage counters and the sizes of the diagnostics sets of one table.
type Diag struct {
	Stages map[string]Counter `json:"stages"`
	Sets   map[string]int     `json:"sets"`
}

// Diag reports the counters the rules carry per lane and stage ("spray/fold", "spray/spray")
// and how many distinct addresses and ports are in the dynamic sets right now.
func (m *Manager) Diag(inboundId int) (Diag, bool) {
	m.mu.Lock()
	out, err := m.run("", "-j", "list", "table", "inet", TableName(inboundId))
	m.mu.Unlock()
	if err != nil {
		return Diag{Stages: map[string]Counter{}, Sets: map[string]int{}}, false
	}
	return parseDiagJSON(out)
}

func parseDiagJSON(out string) (Diag, bool) {
	var doc struct {
		Nftables []struct {
			Rule *struct {
				Chain   string `json:"chain"`
				Comment string `json:"comment"`
				Expr    []struct {
					Counter *Counter `json:"counter"`
				} `json:"expr"`
			} `json:"rule"`
			Set *struct {
				Name string `json:"name"`
				Elem []any  `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	d := Diag{Stages: map[string]Counter{}, Sets: map[string]int{}}
	if json.Unmarshal([]byte(out), &doc) != nil {
		return d, false
	}
	for _, it := range doc.Nftables {
		if it.Set != nil {
			d.Sets[it.Set.Name] = len(it.Set.Elem)
			continue
		}
		if it.Rule == nil {
			continue
		}
		f := strings.Fields(it.Rule.Comment)
		if len(f) < 2 || f[0] != "lucx" {
			continue
		}
		key := f[1]
		if len(f) > 2 {
			key += "/" + f[2]
		}
		for _, e := range it.Rule.Expr {
			if e.Counter == nil {
				continue
			}
			c := d.Stages[key]
			c.Packets += e.Counter.Packets
			c.Bytes += e.Counter.Bytes
			d.Stages[key] = c
		}
	}
	return d, true
}

// Counters reports what the inbound's table matched per lane since it was loaded, and whether the table is
// loaded at all. Only the lane's inbound rules count (the prerouting_raw chain, or the NAT chain of hop
// without a ct timeout), so replies and the rules behind them are not added up twice.
func (m *Manager) Counters(inboundId int) (map[string]Counter, bool) {
	m.mu.Lock()
	out, err := m.run("", "-j", "list", "table", "inet", TableName(inboundId))
	m.mu.Unlock()
	res := map[string]Counter{}
	if err != nil {
		return res, false
	}
	var doc struct {
		Nftables []struct {
			Rule *struct {
				Chain   string `json:"chain"`
				Comment string `json:"comment"`
				Expr    []struct {
					Counter *Counter `json:"counter"`
				} `json:"expr"`
			} `json:"rule"`
		} `json:"nftables"`
	}
	if json.Unmarshal([]byte(out), &doc) != nil {
		return res, false
	}
	byChain := map[string]map[string]Counter{}
	for _, it := range doc.Nftables {
		if it.Rule == nil {
			continue
		}
		f := strings.Fields(it.Rule.Comment)
		if len(f) < 2 || f[0] != "lucx" {
			continue
		}
		for _, e := range it.Rule.Expr {
			if e.Counter == nil {
				continue
			}
			if byChain[f[1]] == nil {
				byChain[f[1]] = map[string]Counter{}
			}
			c := byChain[f[1]][it.Rule.Chain]
			c.Packets += e.Counter.Packets
			c.Bytes += e.Counter.Bytes
			byChain[f[1]][it.Rule.Chain] = c
		}
	}
	for lane, chains := range byChain {
		if c, ok := chains["prerouting_raw"]; ok {
			res[lane] = c
			continue
		}
		for _, c := range chains {
			if c.Packets >= res[lane].Packets {
				res[lane] = c
			}
		}
	}
	return res, true
}

// StopAll removes every owned table.
func (m *Manager) StopAll() {
	m.Reconcile(nil)
}
