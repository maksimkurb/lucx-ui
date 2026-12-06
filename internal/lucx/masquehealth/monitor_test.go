// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package masquehealth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

const (
	testNonCF = "https://www.google.com/generate_204"
	testCF    = "https://cloudflare.com/cdn-cgi/trace"
)

type fakeProber struct {
	mu      sync.Mutex
	nonCFOK bool
	cfOK    bool
	calls   int
}

func (p *fakeProber) Probe(_ context.Context, _ string, url string) MasqueProbeResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	ok := p.nonCFOK
	if url == testCF {
		ok = p.cfOK
	}
	if !ok {
		return MasqueProbeResult{Error: "timeout"}
	}
	return MasqueProbeResult{OK: true, LatencyMs: 42, Status: 204}
}

func (p *fakeProber) set(nonCF, cf bool) {
	p.mu.Lock()
	p.nonCFOK, p.cfOK = nonCF, cf
	p.mu.Unlock()
}

type fakeReconnector struct {
	tags []string
	err  error
}

func (r *fakeReconnector) Reconnect(tag string) error {
	r.tags = append(r.tags, tag)
	return r.err
}

type harness struct {
	m      *Monitor
	prober *fakeProber
	rec    *fakeReconnector
	events []Event
	now    time.Time
	set    MasqueHealthSettings
}

func newHarness() *harness {
	h := &harness{
		prober: &fakeProber{nonCFOK: true, cfOK: true},
		rec:    &fakeReconnector{},
		now:    time.Unix(1_700_000_000, 0),
		set:    DefaultSettings(),
	}
	h.set.ProbeURL, h.set.CloudflareURL = testNonCF, testCF
	h.m = NewMonitor(h.prober, h.rec, func(e Event) { h.events = append(h.events, e) })
	h.m.now = func() time.Time { return h.now }
	return h
}

func (h *harness) tick(d time.Duration) {
	h.now = h.now.Add(d)
	h.m.Check(context.Background(), []string{"warp"}, h.set)
}

func (h *harness) status(t *testing.T) MasqueHealthStatus {
	t.Helper()
	for _, s := range h.m.Statuses() {
		if s.Tag == "warp" {
			return s
		}
	}
	t.Fatal("no status for warp")
	return MasqueHealthStatus{}
}

func TestHealthyProbesNeverReconnect(t *testing.T) {
	h := newHarness()
	for range 10 {
		h.tick(time.Minute)
	}
	if len(h.rec.tags) != 0 || len(h.events) != 0 {
		t.Fatalf("unexpected reconnects %v events %v", h.rec.tags, h.events)
	}
	st := h.status(t)
	if st.State != StateOK || !st.Probe.NonCloudflare.OK || !st.Probe.Cloudflare.OK || st.LastProbeAt == 0 {
		t.Fatalf("status %+v", st)
	}
}

func TestReconnectAfterThresholdConsecutiveNonCloudflareFailures(t *testing.T) {
	h := newHarness()
	h.prober.set(false, true)
	h.tick(time.Minute)
	h.tick(time.Minute)
	if len(h.rec.tags) != 0 {
		t.Fatal("reconnected before the threshold")
	}
	if st := h.status(t); st.State != StateDegraded || st.ConsecutiveFailures != 2 {
		t.Fatalf("status %+v", st)
	}
	h.tick(time.Minute)
	if len(h.rec.tags) != 1 || h.rec.tags[0] != "warp" {
		t.Fatalf("reconnects %v", h.rec.tags)
	}
	st := h.status(t)
	if st.Reconnects != 1 || st.LastReconnectAt == 0 || st.ConsecutiveFailures != 0 {
		t.Fatalf("status %+v", st)
	}
	if len(h.events) != 1 || h.events[0].Kind != EventReconnected {
		t.Fatalf("events %v", h.events)
	}
}

func TestSuccessResetsFailureStreak(t *testing.T) {
	h := newHarness()
	h.prober.set(false, true)
	h.tick(time.Minute)
	h.tick(time.Minute)
	h.prober.set(true, true)
	h.tick(time.Minute)
	h.prober.set(false, true)
	h.tick(time.Minute)
	h.tick(time.Minute)
	if len(h.rec.tags) != 0 {
		t.Fatalf("a broken streak must not reconnect: %v", h.rec.tags)
	}
}

func TestBothFailingIsNetworkProblem(t *testing.T) {
	h := newHarness()
	h.prober.set(false, false)
	for range 10 {
		h.tick(time.Minute)
	}
	if len(h.rec.tags) != 0 {
		t.Fatalf("network outage must not reconnect: %v", h.rec.tags)
	}
	if st := h.status(t); st.State != StateNetworkDown {
		t.Fatalf("status %+v", st)
	}
}

func TestBothFailingBreaksTheStreak(t *testing.T) {
	h := newHarness()
	h.prober.set(false, true)
	h.tick(time.Minute)
	h.tick(time.Minute)
	h.prober.set(false, false)
	h.tick(time.Minute)
	h.prober.set(false, true)
	h.tick(time.Minute)
	h.tick(time.Minute)
	if len(h.rec.tags) != 0 {
		t.Fatalf("reconnect after an interrupted streak: %v", h.rec.tags)
	}
}

func TestBackoffBetweenReconnects(t *testing.T) {
	h := newHarness()
	h.prober.set(false, true)
	for range 3 {
		h.tick(time.Minute)
	}
	if len(h.rec.tags) != 1 {
		t.Fatalf("first reconnect: %v", h.rec.tags)
	}
	for range 3 {
		h.tick(time.Minute)
	}
	if len(h.rec.tags) != 1 {
		t.Fatalf("second reconnect inside the back-off window: %v", h.rec.tags)
	}
	h.tick(10 * time.Minute)
	h.tick(time.Minute)
	if len(h.rec.tags) != 2 {
		t.Fatalf("no reconnect after the back-off: %v", h.rec.tags)
	}
}

func TestBackoffGrowsAndIsCapped(t *testing.T) {
	h := newHarness()
	h.set.MaxReconnectsPerHour = 1000
	h.prober.set(false, true)
	var last time.Time
	var gaps []time.Duration
	for range 400 {
		before := len(h.rec.tags)
		h.tick(time.Minute)
		if len(h.rec.tags) > before {
			if !last.IsZero() {
				gaps = append(gaps, h.now.Sub(last))
			}
			last = h.now
		}
	}
	if len(gaps) < 3 {
		t.Fatalf("too few reconnects: %v", gaps)
	}
	for i := 1; i < len(gaps); i++ {
		if gaps[i] < gaps[i-1] {
			t.Fatalf("back-off shrank: %v", gaps)
		}
		if gaps[i] > maxBackoff+time.Duration(h.set.FailThreshold+1)*time.Minute {
			t.Fatalf("back-off above the cap: %v", gaps)
		}
	}
}

func TestHourlyCap(t *testing.T) {
	h := newHarness()
	h.set.MaxReconnectsPerHour = 2
	h.set.FailThreshold = 1
	h.prober.set(false, true)
	for range 55 {
		h.tick(time.Minute)
	}
	if got := len(h.rec.tags); got != 2 {
		t.Fatalf("reconnects within the first hour: %d", got)
	}
	var limited int
	for _, e := range h.events {
		if e.Kind == EventLimited {
			limited++
		}
	}
	if limited != 1 {
		t.Fatalf("the cap must be reported once, got %d: %v", limited, h.events)
	}
	for range 120 {
		h.tick(time.Minute)
	}
	if len(h.rec.tags) <= 2 {
		t.Fatalf("the cap never released: %v", h.rec.tags)
	}
}

func TestRecoveryNotifiesOnce(t *testing.T) {
	h := newHarness()
	h.prober.set(false, true)
	for range 3 {
		h.tick(time.Minute)
	}
	h.prober.set(true, true)
	h.tick(time.Minute)
	h.tick(time.Minute)
	var recovered int
	for _, e := range h.events {
		if e.Kind == EventRecovered {
			recovered++
		}
	}
	if recovered != 1 {
		t.Fatalf("recovered events: %d (%v)", recovered, h.events)
	}
	if st := h.status(t); st.State != StateOK {
		t.Fatalf("status %+v", st)
	}
}

func TestReconnectFailureIsRecordedAndCounted(t *testing.T) {
	h := newHarness()
	h.rec.err = errors.New("api down")
	h.prober.set(false, true)
	for range 3 {
		h.tick(time.Minute)
	}
	st := h.status(t)
	if st.Reconnects != 0 || st.LastError == "" {
		t.Fatalf("status %+v", st)
	}
	if len(h.events) != 1 || h.events[0].Kind != EventReconnectFailed {
		t.Fatalf("events %v", h.events)
	}
	for range 3 {
		h.tick(time.Minute)
	}
	if len(h.rec.tags) != 1 {
		t.Fatalf("a failed reconnect must still back off: %v", h.rec.tags)
	}
}

func TestDisabledSkipsProbing(t *testing.T) {
	h := newHarness()
	h.set.Enabled = false
	h.tick(time.Minute)
	if h.prober.calls != 0 {
		t.Fatalf("probed while disabled: %d", h.prober.calls)
	}
}

func TestVanishedTagIsForgotten(t *testing.T) {
	h := newHarness()
	h.tick(time.Minute)
	h.m.Check(context.Background(), nil, h.set)
	if got := h.m.Statuses(); len(got) != 0 {
		t.Fatalf("stale statuses: %+v", got)
	}
}

func TestDue(t *testing.T) {
	h := newHarness()
	if !h.m.Due(h.now, 60*time.Second) {
		t.Fatal("first run must be due")
	}
	h.tick(0)
	if h.m.Due(h.now.Add(30*time.Second), 60*time.Second) {
		t.Fatal("due too early")
	}
	if !h.m.Due(h.now.Add(60*time.Second), 60*time.Second) {
		t.Fatal("not due after the interval")
	}
}

func TestSettingsNormalize(t *testing.T) {
	got, err := MasqueHealthSettings{}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	def := DefaultSettings()
	def.Enabled = false
	if got != def {
		t.Fatalf("zero value must normalise to defaults with Enabled kept: %+v", got)
	}
	bad := []MasqueHealthSettings{
		{IntervalSec: 5},
		{IntervalSec: 100000},
		{FailThreshold: 99},
		{MaxReconnectsPerHour: 999},
		{ProbeURL: "ftp://x"},
		{CloudflareURL: "not a url"},
		{ProbeURL: "https://u:p@example.com/"},
	}
	for _, s := range bad {
		if _, err := s.Normalize(); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}
