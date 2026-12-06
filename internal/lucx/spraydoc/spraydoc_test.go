// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraydoc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
)

func goodLane(t *testing.T) Lane {
	t.Helper()
	l := Lane{
		HelloLane: nodetype.HelloLane{
			InboundId: 3, Port: 51820, Lane: "spray", PoolId: 1, PortStart: 41000, PortEnd: 41999,
			PlanAddrs: 16, PlanPorts: 64, PlanClientPorts: 16, Epoch: 2, EpochStart: 100, EpochPeriod: 0,
		},
		Pool:       nodetype.HelloPool{Id: 1, Prefixes: []string{"2001:db8::/48"}, Ban6: 64, Ban4: 32, Canonical6: "2001:db8::1"},
		S4:         7,
		ListenPort: 51821,
	}
	l.Digest = l.ComputeDigest()
	if l.Digest == "" {
		t.Fatal("digest is empty")
	}
	return l
}

func TestValidateAcceptsAGoodLane(t *testing.T) {
	if err := goodLane(t).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRefusesUnsafeValues(t *testing.T) {
	cases := map[string]func(*Lane){
		"hop lane":            func(l *Lane) { l.Lane = "hop" },
		"unknown lane":        func(l *Lane) { l.Lane = "x" },
		"server port":         func(l *Lane) { l.Port = 0 },
		"port range":          func(l *Lane) { l.PortEnd = 70000 },
		"loopback prefix":     func(l *Lane) { l.Pool.Prefixes = []string{"::1/128"}; l.Pool.Canonical6 = "::1" },
		"too wide v6":         func(l *Lane) { l.Pool.Prefixes = []string{"2000::/3"} },
		"v4 link local":       func(l *Lane) { l.Pool.Prefixes = []string{"169.254.0.0/16"}; l.Pool.Canonical4 = "169.254.0.1" },
		"canonical outside":   func(l *Lane) { l.Pool.Canonical6 = "2001:db9::1" },
		"no prefix":           func(l *Lane) { l.Pool.Prefixes = nil },
		"too many prefixes":   func(l *Lane) { l.Pool.Prefixes = make([]string, 100) },
		"addrs too big":       func(l *Lane) { l.PlanAddrs = 1 << 20 },
		"ports too big":       func(l *Lane) { l.PlanPorts = 1 << 20 },
		"client ports big":    func(l *Lane) { l.PlanClientPorts = 1 << 20 },
		"zero plan":           func(l *Lane) { l.PlanAddrs = 0 },
		"epoch zero":          func(l *Lane) { l.Epoch = 0 },
		"short period":        func(l *Lane) { l.EpochPeriod = 5 },
		"negative s4":         func(l *Lane) { l.S4 = -1 },
		"huge s4":             func(l *Lane) { l.S4 = 5000 },
		"listen port":         func(l *Lane) { l.ListenPort = 70000 },
		"mirror no range":     func(l *Lane) { l.Lane = "mirror" },
		"digest mismatch":     func(l *Lane) { l.Digest = "deadbeefdeadbeef" },
		"bad prefix text":     func(l *Lane) { l.Pool.Prefixes = []string{"nope"} },
		"ban out of range":    func(l *Lane) { l.Pool.Ban6 = 200 },
		"client range invert": func(l *Lane) { l.Lane = "mirror"; l.ClientPortStart, l.ClientPortEnd = 500, 100 },
	}
	for name, mut := range cases {
		l := goodLane(t)
		mut(&l)
		if name != "digest mismatch" && name != "mirror no range" && name != "client range invert" {
			l.Digest = ""
		}
		if err := l.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseChecksVersionAndSize(t *testing.T) {
	good := Doc{V: 1, Lanes: []Lane{goodLane(t)}}
	raw, _ := json.Marshal(good)
	if _, err := Parse(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]byte(`{"v":2,"lanes":[]}`)); err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("a newer version must be refused with a hint, got %v", err)
	}
	if _, err := Parse([]byte(`not json`)); err == nil {
		t.Fatal("garbage accepted")
	}
	if _, err := Parse([]byte(`{"v":1,"lanes":[]}`)); err == nil {
		t.Fatal("a document with no lane must be refused")
	}
	if _, err := Parse(make([]byte, MaxBytes+1)); err == nil {
		t.Fatal("an oversized document must be refused")
	}
}

func TestClientPoolIsPartOfTheDigest(t *testing.T) {
	l := goodLane(t)
	plain := l.ComputeDigest()
	l.ClientPool = &ClientPool{Prefixes: []string{"2001:db8:aa::/56"}, Origin: "explicit"}
	l.Digest = l.ComputeDigest()
	if l.Digest == plain {
		t.Fatal("the client pool must change the digest")
	}
	if err := l.Validate(); err != nil {
		t.Fatal(err)
	}
	l.ClientPool.Prefixes = []string{"2001:db8::/8"}
	if err := l.Validate(); err == nil {
		t.Fatal("a too wide client prefix must be refused")
	}
	l.ClientPool = &ClientPool{Prefixes: []string{"2001:db8:aa::/56"}, Origin: "weird"}
	if err := l.Validate(); err == nil {
		t.Fatal("an unknown origin must be refused")
	}
	raw, _ := json.Marshal(l)
	if !strings.Contains(string(raw), `"clientPool"`) {
		t.Fatalf("the document must carry the client pool: %s", raw)
	}
}
