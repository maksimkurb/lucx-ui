// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHealthStaysWaitingDuringGraceThenErrors(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	h := newHealth(t0)
	bad := ProbeResult{Detail: "no reply from broker"}
	if got := h.observe(bad, t0.Add(time.Minute)); got != StateWaiting {
		t.Fatalf("a fresh tunnel is waiting, got %s", got)
	}
	if got := h.observe(bad, t0.Add(WaitGrace+time.Second)); got != StateError {
		t.Fatalf("a tunnel that never came up is an error after the grace, got %s", got)
	}
}

func TestHealthUpSurvivesOneLostProbeButNotThree(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	h := newHealth(t0)
	h.observe(ProbeResult{InnerOK: true, OutOK: true}, t0)
	bad := ProbeResult{InnerOK: true, Detail: "out ping lost"}
	h.observe(bad, t0.Add(10*time.Second))
	if h.status.State != StateUp {
		t.Fatalf("one lost probe must not drop the tunnel, got %s", h.status.State)
	}
	h.observe(bad, t0.Add(20*time.Second))
	if got := h.observe(bad, t0.Add(30*time.Second)); got != StateError || h.status.Detail != "out ping lost" {
		t.Fatalf("three lost probes: got %s %q", got, h.status.Detail)
	}
	if got := h.observe(ProbeResult{InnerOK: true, OutOK: true}, t0.Add(40*time.Second)); got != StateUp {
		t.Fatalf("recovery: %s", got)
	}
}

func TestHealthApplyFailureIsImmediate(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	h := newHealth(t0)
	h.applyFailed(errors.New("RTNETLINK answers: Operation not supported"), t0)
	if h.status.State != StateError || !strings.Contains(h.status.Detail, "not supported") {
		t.Fatalf("%+v", h.status)
	}
}

func TestUpdateURLNeverLeaksTheSecret(t *testing.T) {
	tpl := "https://dyn.example/u?host=a&token={secret}&ip={ip}"
	if got := ExpandUpdateURL(tpl, "198.51.100.7", "s3cret"); got != "https://dyn.example/u?host=a&token=s3cret&ip=198.51.100.7" {
		t.Fatal(got)
	}
	if got := RedactUpdateURL(tpl, "198.51.100.7"); strings.Contains(got, "s3cret") || !strings.Contains(got, "token=***") {
		t.Fatal(got)
	}
}

func TestFingerprintIgnoresAddressesAndRoutes(t *testing.T) {
	a := Config{Type: "sit", Remote: "203.0.113.1", Mtu: 1480, Ttl: 255}
	b := a
	b.Table = 4601
	b.Name = "renamed"
	if a.Fingerprint() != b.Fingerprint() {
		t.Fatal("table and name changes must not recreate the link")
	}
	b.Remote = "203.0.113.2"
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatal("a new broker endpoint must recreate the link")
	}
}

func TestFingerprintChangesWithEveryWireguardOption(t *testing.T) {
	base := Config{Type: "wireguard", Remote: "vpn.example:51820", Mtu: 1420, WgPrivateKey: "a", WgPeerPublicKey: "b", WgKeepalive: 25}
	for name, mut := range map[string]func(*Config){
		"preshared key": func(c *Config) { c.WgPresharedKey = "psk" },
		"keepalive":     func(c *Config) { c.WgKeepalive = 0 },
		"listen port":   func(c *Config) { c.WgListenPort = 51821 },
	} {
		c := base
		mut(&c)
		if c.Fingerprint() == base.Fingerprint() {
			t.Errorf("changing the %s must change the fingerprint, or the interface is never reconfigured", name)
		}
	}
}
