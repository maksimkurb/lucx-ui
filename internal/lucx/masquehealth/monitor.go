// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package masquehealth watches MASQUE outbounds of a running Xray core: a long-lived
// tunnel can keep reaching Cloudflare while every other destination hangs.
package masquehealth

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"sync"
	"time"
)

// Defaults and limits of Settings.
const (
	DefaultProbeURL      = "https://www.google.com/generate_204"
	DefaultCloudflareURL = "https://cloudflare.com/cdn-cgi/trace"

	defaultInterval  = 60
	defaultThreshold = 3
	defaultMaxPerHr  = 4

	minInterval = 10
	maxInterval = 3600
	maxThresh   = 20
	maxPerHour  = 60

	minBackoff = 5 * time.Minute
	maxBackoff = 30 * time.Minute
)

// State of one outbound as the last cycle saw it.
const (
	StateUnknown     = "unknown"
	StateOK          = "ok"
	StateDegraded    = "degraded"
	StateNetworkDown = "network_down"
	StateRecovering  = "recovering"
	StateLimited     = "limited"
)

// EventKind tells a notifier what happened.
type EventKind string

const (
	EventReconnected     EventKind = "reconnected"
	EventReconnectFailed EventKind = "reconnect_failed"
	EventLimited         EventKind = "limited"
	EventRecovered       EventKind = "recovered"
)

// Settings of the health check; the zero numeric fields mean defaults.
type Settings struct {
	Enabled              bool   `json:"enabled" form:"enabled"`
	IntervalSec          int    `json:"intervalSec" form:"intervalSec"`
	FailThreshold        int    `json:"failThreshold" form:"failThreshold"`
	MaxReconnectsPerHour int    `json:"maxReconnectsPerHour" form:"maxReconnectsPerHour"`
	ProbeURL             string `json:"probeUrl" form:"probeUrl"`
	CloudflareURL        string `json:"cloudflareUrl" form:"cloudflareUrl"`
}

// DefaultSettings returns the settings used before the operator saves any.
func DefaultSettings() Settings {
	return Settings{
		Enabled:              true,
		IntervalSec:          defaultInterval,
		FailThreshold:        defaultThreshold,
		MaxReconnectsPerHour: defaultMaxPerHr,
		ProbeURL:             DefaultProbeURL,
		CloudflareURL:        DefaultCloudflareURL,
	}
}

// Normalize fills the defaults in and rejects values outside the supported range.
func (s Settings) Normalize() (Settings, error) {
	def := DefaultSettings()
	if s.IntervalSec == 0 {
		s.IntervalSec = def.IntervalSec
	}
	if s.FailThreshold == 0 {
		s.FailThreshold = def.FailThreshold
	}
	if s.MaxReconnectsPerHour == 0 {
		s.MaxReconnectsPerHour = def.MaxReconnectsPerHour
	}
	if s.ProbeURL == "" {
		s.ProbeURL = def.ProbeURL
	}
	if s.CloudflareURL == "" {
		s.CloudflareURL = def.CloudflareURL
	}
	if s.IntervalSec < minInterval || s.IntervalSec > maxInterval {
		return s, fmt.Errorf("intervalSec must be between %d and %d", minInterval, maxInterval)
	}
	if s.FailThreshold < 1 || s.FailThreshold > maxThresh {
		return s, fmt.Errorf("failThreshold must be between 1 and %d", maxThresh)
	}
	if s.MaxReconnectsPerHour < 1 || s.MaxReconnectsPerHour > maxPerHour {
		return s, fmt.Errorf("maxReconnectsPerHour must be between 1 and %d", maxPerHour)
	}
	for name, raw := range map[string]string{"probeUrl": s.ProbeURL, "cloudflareUrl": s.CloudflareURL} {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return s, fmt.Errorf("%s must be an http(s) URL without credentials", name)
		}
	}
	return s, nil
}

// ProbeResult is one request through the outbound.
type ProbeResult struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Status    int    `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ProbePair holds both probes of a cycle.
type ProbePair struct {
	NonCloudflare ProbeResult `json:"nonCloudflare"`
	Cloudflare    ProbeResult `json:"cloudflare"`
}

// Status is what the panel shows for one MASQUE outbound.
type Status struct {
	Tag                 string    `json:"tag"`
	State               string    `json:"state"`
	LastProbeAt         int64     `json:"lastProbeAt"`
	Probe               ProbePair `json:"probe"`
	ConsecutiveFailures int       `json:"consecutiveFailures"`
	Reconnects          int       `json:"reconnects"`
	LastReconnectAt     int64     `json:"lastReconnectAt"`
	NextReconnectAt     int64     `json:"nextReconnectAt"`
	LastError           string    `json:"lastError,omitempty"`
}

// Event is handed to the notifier; Err is the human-readable reason.
type Event struct {
	Tag  string
	Kind EventKind
	Err  string
}

// Prober requests url through the live outbound with the given tag.
type Prober interface {
	Probe(ctx context.Context, tag, url string) ProbeResult
}

// Reconnector drops the outbound's tunnel and builds a new one.
type Reconnector interface {
	Reconnect(tag string) error
}

type tagState struct {
	status    Status
	history   []time.Time
	streak    int
	attempts  int
	nextAllow time.Time
	notified  bool
	limited   bool
	netDown   bool
}

// Monitor runs the probe cycle and decides when an outbound is reconnected.
type Monitor struct {
	prober      Prober
	reconnector Reconnector
	notify      func(Event)
	now         func() time.Time

	mu      sync.Mutex
	lastRun time.Time
	tags    map[string]*tagState
}

// NewMonitor wires a monitor; notify may be nil.
func NewMonitor(p Prober, r Reconnector, notify func(Event)) *Monitor {
	return &Monitor{prober: p, reconnector: r, notify: notify, now: time.Now, tags: map[string]*tagState{}}
}

// Due reports whether a cycle is owed at now for the given interval.
func (m *Monitor) Due(now time.Time, interval time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastRun.IsZero() || now.Sub(m.lastRun) >= interval
}

// Statuses returns a snapshot ordered by tag.
func (m *Monitor) Statuses() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.tags))
	for _, st := range m.tags {
		out = append(out, st.status)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tag < out[j].Tag })
	return out
}

// Check probes every tag once and reconnects the degraded ones.
func (m *Monitor) Check(ctx context.Context, tags []string, set Settings) {
	m.mu.Lock()
	m.lastRun = m.now()
	keep := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		keep[tag] = struct{}{}
	}
	for tag := range m.tags {
		if _, ok := keep[tag]; !ok {
			delete(m.tags, tag)
		}
	}
	m.mu.Unlock()
	if !set.Enabled {
		return
	}
	for _, tag := range tags {
		if ctx.Err() != nil {
			return
		}
		m.checkTag(ctx, tag, set)
	}
}

func (m *Monitor) checkTag(ctx context.Context, tag string, set Settings) {
	var pair ProbePair
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); pair.NonCloudflare = m.prober.Probe(ctx, tag, set.ProbeURL) }()
	go func() { defer wg.Done(); pair.Cloudflare = m.prober.Probe(ctx, tag, set.CloudflareURL) }()
	wg.Wait()

	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.tags[tag]
	if st == nil {
		st = &tagState{status: Status{Tag: tag, State: StateUnknown}}
		m.tags[tag] = st
	}
	now := m.now()
	st.status.LastProbeAt = now.UnixMilli()
	st.status.Probe = pair
	st.netDown = false

	switch {
	case pair.NonCloudflare.OK:
		m.recover(st, tag)
	case pair.Cloudflare.OK:
		st.streak++
		st.status.ConsecutiveFailures = st.streak
		st.status.State = StateDegraded
		if st.streak >= set.FailThreshold {
			m.reconnect(st, tag, set, now)
		}
	default:
		st.streak = 0
		st.status.ConsecutiveFailures = 0
		st.status.State = StateNetworkDown
		st.netDown = true
	}
}

func (m *Monitor) recover(st *tagState, tag string) {
	wasDown := st.notified
	st.streak, st.status.ConsecutiveFailures = 0, 0
	st.status.State = StateOK
	st.status.LastError = ""
	st.nextAllow, st.attempts = time.Time{}, 0
	st.status.NextReconnectAt = 0
	st.history = trimHistory(st.history, m.now())
	st.limited, st.notified = false, false
	if wasDown {
		m.emit(Event{Tag: tag, Kind: EventRecovered})
	}
}

func (m *Monitor) reconnect(st *tagState, tag string, set Settings, now time.Time) {
	st.history = trimHistory(st.history, now)
	if len(st.history) >= set.MaxReconnectsPerHour {
		st.status.State = StateLimited
		st.status.NextReconnectAt = st.history[0].Add(time.Hour).UnixMilli()
		if !st.limited {
			st.limited = true
			st.notified = true
			m.emit(Event{Tag: tag, Kind: EventLimited, Err: fmt.Sprintf("reconnect limit of %d per hour reached", set.MaxReconnectsPerHour)})
		}
		return
	}
	if now.Before(st.nextAllow) {
		return
	}
	st.history = append(st.history, now)
	st.attempts++
	err := m.reconnector.Reconnect(tag)
	st.streak, st.status.ConsecutiveFailures = 0, 0
	st.nextAllow = now.Add(backoff(set, st.attempts))
	st.status.NextReconnectAt = st.nextAllow.UnixMilli()
	if err != nil {
		st.status.LastError = err.Error()
		m.emit(Event{Tag: tag, Kind: EventReconnectFailed, Err: err.Error()})
		st.notified = true
		return
	}
	st.status.Reconnects++
	st.status.LastReconnectAt = now.UnixMilli()
	st.status.LastError = ""
	st.status.State = StateRecovering
	if !st.notified {
		m.emit(Event{Tag: tag, Kind: EventReconnected})
	}
	st.notified = true
}

// backoff doubles per attempt of one outage, from a floor that outlasts a failure streak.
func backoff(set Settings, attempts int) time.Duration {
	d := max(minBackoff, 2*time.Duration(set.IntervalSec)*time.Second*time.Duration(set.FailThreshold))
	for i := 1; i < attempts && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

func trimHistory(h []time.Time, now time.Time) []time.Time {
	cut := now.Add(-time.Hour)
	i := 0
	for i < len(h) && !h[i].After(cut) {
		i++
	}
	return h[i:]
}

func (m *Monitor) emit(e Event) {
	if m.notify != nil {
		m.notify(e)
	}
}
