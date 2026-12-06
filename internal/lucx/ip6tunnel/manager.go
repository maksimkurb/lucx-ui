// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"context"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

const (
	probeEvery    = 30 * time.Second
	updateRetry   = time.Minute
	updateTimeout = 10 * time.Second
)

// backend is the kernel side; the linux one uses netlink.
type backend interface {
	// ensure converges link, addresses, routes and rules; localV4 is the address used to reach the broker.
	ensure(c Config) (localV4 netip.Addr, err error)
	remove(id int)
	probe(c Config) ProbeResult
	ensureLocal(addrs []netip.Addr) error
	// sweep removes leftovers of tunnels that no longer exist; called once per process.
	sweep(keepIDs, keepTables map[int]bool)
	// ensureEgress converges our default route in the main table; note explains why it was not added.
	ensureEgress(c Config) (note string, err error)
	dropEgress(id int)
}

// Change is one state transition, for the event bus.
type Change struct {
	ID     int
	Name   string
	From   State
	To     State
	Detail string
}

type entry struct {
	cfg        Config
	health     *health
	lastProbe  time.Time
	lastV4     netip.Addr
	updatedV4  netip.Addr
	nextUpdate time.Time
	egressOn   bool
	egressNote string
}

// Manager converges the desired tunnels with the kernel and tracks their health.
type Manager struct {
	mu       sync.Mutex
	be       backend
	now      func() time.Time
	entries  map[int]*entry
	local    []netip.Addr
	swept    bool
	OnChange func(Change)
	httpGet  func(url string) error
}

var (
	defaultMgr     *Manager
	defaultMgrOnce sync.Once
)

// GetManager returns the process-wide manager.
func GetManager() *Manager {
	defaultMgrOnce.Do(func() { defaultMgr = newManager(newBackend(), time.Now) })
	return defaultMgr
}

func newManager(be backend, now func() time.Time) *Manager {
	return &Manager{be: be, now: now, entries: map[int]*entry{}, httpGet: httpGetOK}
}

func httpGetOK(url string) error {
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errRedacted{}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errRedacted{}
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return errStatus(resp.StatusCode)
	}
	return nil
}

// Reconcile converges the desired tunnels; local lists extra addresses to keep on lo.
func (m *Manager) Reconcile(cfgs []Config, local []netip.Addr) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[int]bool{}
	if !m.swept {
		m.swept = true
		ids, tables := map[int]bool{}, map[int]bool{}
		for _, c := range cfgs {
			ids[c.ID], tables[c.Table] = true, true
		}
		m.be.sweep(ids, tables)
	}
	for _, c := range cfgs {
		want[c.ID] = true
		m.reconcileOne(c)
	}
	for id := range m.entries {
		if !want[id] {
			m.be.remove(id)
			delete(m.entries, id)
		}
	}
	if len(local) > 0 || len(m.local) > 0 {
		if err := m.be.ensureLocal(local); err != nil {
			logger.Warning("ip6tunnel: local addresses:", err)
		}
		m.local = local
	}
}

func (m *Manager) reconcileOne(c Config) {
	now := m.now()
	e := m.entries[c.ID]
	if e == nil {
		e = &entry{health: newHealth(now)}
		m.entries[c.ID] = e
	}
	e.cfg = c
	before := e.health.status.State
	v4, err := m.be.ensure(c)
	switch {
	case err != nil:
		e.health.applyFailed(err, now)
	case now.Sub(e.lastProbe) >= probeEvery:
		e.lastProbe = now
		e.health.observe(m.be.probe(c), now)
	}
	if v4.IsValid() {
		e.lastV4 = v4
		e.health.status.LocalV4 = v4.String()
	}
	m.applyEgress(e, c)
	m.pushIPv4(e, now)
	if after := e.health.status.State; after != before && m.OnChange != nil {
		m.OnChange(Change{ID: c.ID, Name: c.Name, From: before, To: after, Detail: e.health.status.Detail})
	}
}

// applyEgress keeps the main-table default route only while the tunnel is up and asks for it.
func (m *Manager) applyEgress(e *entry, c Config) {
	note := ""
	if c.DefaultEgress && c.HasLink() && e.health.status.State == StateUp {
		n, err := m.be.ensureEgress(c)
		if err != nil {
			n = "default IPv6 route: " + err.Error()
		}
		note, e.egressOn = n, true
	} else if e.egressOn {
		m.be.dropEgress(c.ID)
		e.egressOn = false
	}
	if note != e.egressNote && note != "" {
		logger.Warningf("ip6tunnel %s: %s", c.Name, note)
	}
	e.egressNote = note
}

// pushIPv4 tells the broker about a changed local IPv4; the URL is logged without its secret.
func (m *Manager) pushIPv4(e *entry, now time.Time) {
	if e.cfg.UpdateURL == "" || !e.lastV4.IsValid() || e.lastV4 == e.updatedV4 || now.Before(e.nextUpdate) {
		return
	}
	ip := e.lastV4.String()
	if err := m.httpGet(ExpandUpdateURL(e.cfg.UpdateURL, ip, e.cfg.UpdateSecret)); err != nil {
		e.nextUpdate = now.Add(updateRetry)
		logger.Warningf("ip6tunnel %s: IPv4 update %s failed: %v", e.cfg.Name, RedactUpdateURL(e.cfg.UpdateURL, ip), err)
		return
	}
	e.updatedV4 = e.lastV4
	logger.Infof("ip6tunnel %s: reported IPv4 %s via %s", e.cfg.Name, ip, RedactUpdateURL(e.cfg.UpdateURL, ip))
}

// Status returns the health of one tunnel; ok is false for an unknown id.
func (m *Manager) Status(id int) (Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return Status{}, false
	}
	st := e.health.status
	if e.egressNote != "" {
		st.Egress = e.egressNote
		if st.State == StateUp {
			st.Detail = "ok; " + e.egressNote
		}
	}
	return st, true
}

// StopAll removes every tunnel the manager brought up.
func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.entries {
		m.be.remove(id)
		delete(m.entries, id)
	}
	_ = m.be.ensureLocal(nil)
	m.local = nil
}
