// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type fakeBackend struct {
	ensureErr error
	v4        netip.Addr
	probe_    ProbeResult
	removed   []int
	local     []netip.Addr
}

func (f *fakeBackend) ensure(Config) (netip.Addr, error) { return f.v4, f.ensureErr }
func (f *fakeBackend) remove(id int)                     { f.removed = append(f.removed, id) }
func (f *fakeBackend) probe(Config) ProbeResult          { return f.probe_ }
func (f *fakeBackend) sweep(_, _ map[int]bool)           {}
func (f *fakeBackend) ensureLocal(a []netip.Addr) error  { f.local = a; return nil }

func TestManagerReportsTransitionsOnce(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	fb := &fakeBackend{probe_: ProbeResult{Detail: "no reply"}}
	m := newManager(fb, func() time.Time { return now })
	var got []Change
	m.OnChange = func(c Change) { got = append(got, c) }
	cfg := Config{ID: 3, Name: "he", Type: "sit"}

	m.Reconcile([]Config{cfg}, nil)
	if len(got) != 0 {
		t.Fatalf("waiting is the initial state, no event expected: %+v", got)
	}
	fb.probe_ = ProbeResult{InnerOK: true, OutOK: true}
	now = now.Add(time.Minute)
	m.Reconcile([]Config{cfg}, nil)
	m.Reconcile([]Config{cfg}, nil)
	if len(got) != 1 || got[0].From != StateWaiting || got[0].To != StateUp || got[0].ID != 3 {
		t.Fatalf("events: %+v", got)
	}
	fb.ensureErr = errors.New("operation not supported")
	m.Reconcile([]Config{cfg}, nil)
	if len(got) != 2 || got[1].To != StateError {
		t.Fatalf("apply failure must raise an error event: %+v", got)
	}
}

func TestManagerRemovesDroppedTunnelsAndKeepsOthers(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	fb := &fakeBackend{}
	m := newManager(fb, func() time.Time { return now })
	m.Reconcile([]Config{{ID: 1}, {ID: 2}}, nil)
	m.Reconcile([]Config{{ID: 2}}, nil)
	if len(fb.removed) != 1 || fb.removed[0] != 1 {
		t.Fatalf("removed: %v", fb.removed)
	}
	if _, ok := m.Status(1); ok {
		t.Fatal("status of a removed tunnel must be gone")
	}
	if _, ok := m.Status(2); !ok {
		t.Fatal("tunnel 2 must stay")
	}
}

func TestManagerPushesIPv4OnChangeOnly(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	fb := &fakeBackend{v4: netip.MustParseAddr("198.51.100.7")}
	m := newManager(fb, func() time.Time { return now })
	var urls []string
	fail := true
	m.httpGet = func(u string) error {
		urls = append(urls, u)
		if fail {
			return errRedacted{}
		}
		return nil
	}
	cfg := Config{ID: 1, Name: "he", UpdateURL: "https://dyn.example/u?k={secret}&ip={ip}", UpdateSecret: "s3cret"}
	m.Reconcile([]Config{cfg}, nil)
	m.Reconcile([]Config{cfg}, nil) // within the retry delay
	if len(urls) != 1 || urls[0] != "https://dyn.example/u?k=s3cret&ip=198.51.100.7" {
		t.Fatalf("first attempt: %v", urls)
	}
	fail = false
	now = now.Add(2 * time.Minute)
	m.Reconcile([]Config{cfg}, nil)
	m.Reconcile([]Config{cfg}, nil)
	if len(urls) != 2 {
		t.Fatalf("retry then no more requests while the address is unchanged: %v", urls)
	}
	fb.v4 = netip.MustParseAddr("198.51.100.8")
	m.Reconcile([]Config{cfg}, nil)
	if len(urls) != 3 || !strings.HasSuffix(urls[2], "ip=198.51.100.8") {
		t.Fatalf("a new address must be reported: %v", urls)
	}
}
