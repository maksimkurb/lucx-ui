// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package sprayclient applies client-side spray rules on this machine, for outbounds that
// run here (AWG outbounds), and rotates the interval pick on a timer.
package sprayclient

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

// TablePrefix names every table this package owns; nothing else is ever touched.
const TablePrefix = "lucx_spray_"

// Entry is one outbound's rule set. Key must be unique and stable, such as "awgo-3".
type Entry struct {
	Key    string
	Params spraysnippet.Params
}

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

// Manager keeps the rule tables of the given entries loaded.
type Manager struct {
	mu      sync.Mutex
	run     runner
	fw      fwRunner
	now     func() time.Time
	entries map[string]Entry
	applied map[string]string
	// fallback marks keys loaded from the interval variant, which Tick keeps rotating.
	fallback map[string]bool
	errs     map[string]string
	stop     chan struct{}
	// probe checks a candidate address before an interval pick moves to it; nil skips the check.
	probe prober
	rot   map[string]*rotState
}

var (
	defaultMgr  *Manager
	defaultOnce sync.Once
)

// GetManager returns the process-wide manager.
func GetManager() *Manager {
	defaultOnce.Do(func() {
		defaultMgr = newManager(execNft, time.Now)
		defaultMgr.fw = execFw
		defaultMgr.probe = pingProber()
	})
	return defaultMgr
}

func newManager(r runner, now func() time.Time) *Manager {
	return &Manager{run: r, now: now, entries: map[string]Entry{}, applied: map[string]string{}, fallback: map[string]bool{}, errs: map[string]string{}, rot: map[string]*rotState{}}
}

func tableName(key string) string {
	var b strings.Builder
	for _, r := range key {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return TablePrefix + b.String()
}

func (m *Manager) render(e Entry, now time.Time) (string, string, error) {
	p := e.Params
	p.Format = spraysnippet.FormatNft
	p.Table = tableName(e.Key)
	if p.IntervalSec > 0 {
		p.Slot = m.slotFor(e, now)
	}
	b, err := spraysnippet.Render(p)
	if err != nil {
		return "", "", err
	}
	return b.Nft, b.Fallback, nil
}

// Reconcile makes the loaded tables match entries: changed ones are replaced atomically, removed ones deleted.
func (m *Manager) Reconcile(entries []Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make(map[string]Entry, len(entries))
	for _, e := range entries {
		next[e.Key] = e
	}
	for k := range m.applied {
		if _, ok := next[k]; !ok {
			m.drop(k)
		}
	}
	m.sweep(next)
	m.entries = next
	m.syncFirewall(next)
	now := m.now()
	for _, e := range entries {
		m.apply(e, now)
	}
}

// sweep removes tables of this package that no entry wants, such as the ones a crashed panel left behind.
func (m *Manager) sweep(want map[string]Entry) {
	out, err := m.run("", "list", "tables")
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for k := range want {
		keep[tableName(k)] = true
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && f[0] == "table" && f[1] == "inet" && strings.HasPrefix(f[2], TablePrefix) && !keep[f[2]] {
			if o, err := m.run("", "delete", "table", "inet", f[2]); err != nil {
				logger.Warningf("spray client: delete %s: %v %s", f[2], err, strings.TrimSpace(o))
			}
		}
	}
}

func (m *Manager) drop(key string) {
	if out, err := m.run("", "delete", "table", "inet", tableName(key)); err != nil {
		logger.Warningf("spray client: delete %s: %v %s", tableName(key), err, strings.TrimSpace(out))
	}
	delete(m.applied, key)
	delete(m.fallback, key)
	delete(m.errs, key)
	delete(m.rot, key)
}

// slotFor is the interval slot to load for e at now. When the time slot moves on, the loaded slot
// stays until a probe in the background has chosen the next one (see chooseSlot).
func (m *Manager) slotFor(e Entry, now time.Time) int {
	p := e.Params
	raw := SlotAt(now, p.IntervalSec, p.IntervalMaxSec)
	st := m.rot[e.Key]
	if st == nil || p.Pick != addrpool.PickInterval || m.probe == nil {
		m.rot[e.Key] = &rotState{raw: raw, eff: raw}
		return raw
	}
	if st.raw == raw || st.probing {
		return st.eff
	}
	st.probing = true
	// After a skip the loaded slot is ahead of the time slot: go on after it, not back to it.
	start := raw
	if st.eff >= raw {
		start = st.eff + 1
	}
	go m.probeSlot(e.Key, p, raw, start, st.eff)
	return st.eff
}

func (m *Manager) probeSlot(key string, p spraysnippet.Params, raw, start, cur int) {
	slot := chooseSlot(p, start, cur, m.probe)
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rot[key]
	if st == nil {
		return
	}
	st.raw, st.eff, st.probing = raw, slot, false
	if e, ok := m.entries[key]; ok {
		m.apply(e, m.now())
		warm(e.Params, slot, m.probe)
	}
}

func (m *Manager) apply(e Entry, now time.Time) {
	text, fallback, err := m.render(e, now)
	if err != nil {
		m.errs[e.Key] = err.Error()
		return
	}
	if m.applied[e.Key] == text && !m.fallback[e.Key] || (m.fallback[e.Key] && m.applied[e.Key] == fallback) {
		return
	}
	if out, err := m.run(text, "-f", "-"); err != nil {
		if fallback == "" || !strings.Contains(out, "jhash") {
			m.errs[e.Key] = fmt.Sprintf("%v: %s", err, strings.TrimSpace(out))
			logger.Warningf("spray client: apply %s: %s", e.Key, m.errs[e.Key])
			return
		}
		// The kernel has no jhash on the transport header: load the variant that picks by address only.
		if out, err := m.run(fallback, "-f", "-"); err != nil {
			m.errs[e.Key] = fmt.Sprintf("%v: %s", err, strings.TrimSpace(out))
			return
		}
		delete(m.errs, e.Key)
		m.applied[e.Key], m.fallback[e.Key] = fallback, true
		return
	}
	delete(m.errs, e.Key)
	m.applied[e.Key], m.fallback[e.Key] = text, false
}

// Tick reloads the entries whose interval slot has moved on at time now.
func (m *Manager) Tick(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		if e.Params.Pick == addrpool.PickInterval || m.fallback[e.Key] {
			m.apply(e, now)
		}
	}
}

// Errors reports the last apply error per key.
func (m *Manager) Errors() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(m.errs))
	for k, v := range m.errs {
		out[k] = v
	}
	return out
}

// Diag reports the per-stage counters and set sizes of the loaded table of key.
func (m *Manager) Diag(key string) (spraysnippet.Diag, bool) {
	m.mu.Lock()
	out, err := m.run("", "-j", "list", "table", "inet", tableName(key))
	m.mu.Unlock()
	if err != nil {
		return spraysnippet.Diag{Stages: map[string]spraysnippet.Counter{}, Sets: map[string]int{}}, false
	}
	return spraysnippet.ParseDiag(out)
}

// UsesClientPool reports whether the loaded rules of key rewrite the source address to a client pool.
func (m *Manager) UsesClientPool(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[key]
	return ok && e.Params.ClientPool != nil
}

// Start runs the interval goroutine; it is safe to call twice.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop != nil {
		return
	}
	m.stop = make(chan struct{})
	go func(stop chan struct{}) {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				m.Tick(m.now())
			}
		}
	}(m.stop)
}

// StopAll stops the goroutine and removes every table it loaded.
func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop != nil {
		close(m.stop)
		m.stop = nil
	}
	for k := range m.applied {
		m.drop(k)
	}
	m.entries = map[string]Entry{}
	m.syncFirewall(nil)
}
