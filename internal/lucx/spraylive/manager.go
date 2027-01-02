// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0
package spraylive

import (
	"errors"
	"reflect"
	"sync"
	"time"

	"golang.org/x/net/bpf"
)

const (
	// idleAfter ends a capture nobody polled for: the page is closed.
	idleAfter  = 10 * time.Second
	maxSamples = 1500
	maxDivisor = 1 << 16
)

var errTimeout = errors.New("no packet yet")

// source delivers the packets a filter accepts. read returns errTimeout at least once a second.
type source interface {
	read(b []byte) (int, error)
	setFilter(f []bpf.RawInstruction) error
	close()
}

type session struct {
	col   *collector
	mu    sync.Mutex
	cfg   Config
	asked time.Time
}

// Manager runs at most one capture per lane.
type Manager struct {
	mu       sync.Mutex
	open     func(f []bpf.RawInstruction) (source, error)
	now      func() time.Time
	sessions map[int]*session
}

var defaultMgr = newManager(openSource, time.Now)

// GetManager returns the process-wide manager.
func GetManager() *Manager { return defaultMgr }

func newManager(open func(f []bpf.RawInstruction) (source, error), now func() time.Time) *Manager {
	return &Manager{open: open, now: now, sessions: map[int]*session{}}
}

// Snapshot returns what the lane carried since the packet with that seq. The first call starts the
// capture, and ten seconds without a call end it.
func (m *Manager) Snapshot(laneID int, cfg Config, since uint64) (LaneLive, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	s := m.sessions[laneID]
	if s == nil {
		f, err := buildFilter(cfg, 1)
		if err != nil {
			return LaneLive{}, err
		}
		src, err := m.open(f)
		if err != nil {
			return LaneLive{}, err
		}
		s = &session{col: newCollector(cfg, now), cfg: cfg, asked: now}
		m.sessions[laneID] = s
		go m.run(laneID, s, src)
	}
	s.mu.Lock()
	s.cfg, s.asked = cfg, now
	s.mu.Unlock()
	return s.col.snapshot(since, now), nil
}

// drop forgets the session unless somebody polled for it in the meantime.
func (m *Manager) drop(laneID int, s *session, force bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.mu.Lock()
	idle := m.now().Sub(s.asked) >= idleAfter
	s.mu.Unlock()
	if !force && !idle {
		return false
	}
	delete(m.sessions, laneID)
	return true
}

func (m *Manager) run(laneID int, s *session, src source) {
	defer src.close()
	buf := make([]byte, 256)
	cfg, divisor, samples := s.col.cfg, 1, 0
	tick := m.now()
	for {
		n, err := src.read(buf)
		if err != nil && !errors.Is(err, errTimeout) {
			m.drop(laneID, s, true)
			return
		}
		now := m.now()
		if err == nil {
			s.col.add(buf[:n], now)
			samples++
		}
		if now.Sub(tick) < time.Second {
			continue
		}
		if m.drop(laneID, s, false) {
			return
		}
		next := nextDivisor(divisor, int(float64(samples)/now.Sub(tick).Seconds()))
		tick, samples = now, 0
		s.mu.Lock()
		want := s.cfg
		s.mu.Unlock()
		if next == divisor && reflect.DeepEqual(want, cfg) {
			continue
		}
		f, err := buildFilter(want, uint32(next))
		if err == nil {
			err = src.setFilter(f)
		}
		if err != nil {
			m.drop(laneID, s, true)
			return
		}
		cfg, divisor = want, next
		s.col.setConfig(want)
		s.col.setDivisor(next)
	}
}

// nextDivisor keeps the capture under maxSamples packets a second: a busy lane is sampled thinner.
func nextDivisor(divisor, perSecond int) int {
	for perSecond > maxSamples && divisor < maxDivisor {
		divisor, perSecond = divisor*2, perSecond/2
	}
	for perSecond < maxSamples/4 && divisor > 1 {
		divisor, perSecond = divisor/2, perSecond*2
	}
	return divisor
}
