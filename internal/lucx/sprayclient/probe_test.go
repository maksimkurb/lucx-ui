// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sprayclient

import (
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

func addrOf(t *testing.T, p spraysnippet.Params, slot int) netip.Addr {
	t.Helper()
	a, ok := spraysnippet.IntervalAddr(p, slot)
	if !ok {
		t.Fatal("no address")
	}
	return a
}

// loadedDst is the address in dst_addrs of a loaded table.
func loadedDst(text string) string {
	i := strings.Index(text, "map dst_addrs {")
	if i < 0 {
		return ""
	}
	rest := text[i:]
	j := strings.Index(rest, "0 : ")
	if j < 0 {
		return ""
	}
	rest = rest[j+4:]
	return strings.TrimSpace(rest[:strings.IndexAny(rest, ",\n")])
}

func TestChooseSlot(t *testing.T) {
	p := entry(addrpool.PickInterval).Params
	p.Plan.Addrs = 8
	dead := map[netip.Addr]bool{}
	alive := func(a netip.Addr) bool { return !dead[a] }
	if got := chooseSlot(p, 10, 9, alive); got != 10 {
		t.Fatalf("live candidate: %d", got)
	}
	dead[addrOf(t, p, 10)], dead[addrOf(t, p, 11)] = true, true
	if got := chooseSlot(p, 10, 9, alive); got != 12 {
		t.Fatalf("dead candidates are skipped: %d", got)
	}
	for i := 10; i < 10+probeCandidates; i++ {
		dead[addrOf(t, p, i)] = true
	}
	if got := chooseSlot(p, 10, 9, alive); got != 9 {
		t.Fatalf("a live current address is kept: %d", got)
	}
	dead[addrOf(t, p, 9)] = true
	if got := chooseSlot(p, 10, 9, alive); got != 10 {
		t.Fatalf("nothing answers: the time slot: %d", got)
	}
}

// TestTickProbesBeforeMoving loads the first live address of the new slot after the probe, and
// keeps the loaded table while the probe runs.
func TestTickProbesBeforeMoving(t *testing.T) {
	f := &fakeNft{}
	var mu sync.Mutex
	now := time.Unix(30*100, 0)
	m := newManager(f.run, func() time.Time { mu.Lock(); defer mu.Unlock(); return now })
	e := entry(addrpool.PickInterval)
	e.Params.Plan.Addrs = 8
	release := make(chan struct{})
	dead := addrOf(t, e.Params, 101)
	m.probe = func(a netip.Addr) bool {
		if a == dead {
			<-release
			return false
		}
		return true
	}
	m.Reconcile([]Entry{e})
	if len(f.loads) != 1 || loadedDst(f.loads[0]) != addrOf(t, e.Params, 100).String() {
		t.Fatalf("first load takes the time slot: %d", len(f.loads))
	}
	mu.Lock()
	now = now.Add(30 * time.Second)
	mu.Unlock()
	m.Tick(m.now())
	m.Tick(m.now())
	m.mu.Lock()
	n := len(f.loads)
	m.mu.Unlock()
	if n != 1 {
		t.Fatalf("the table stays while the probe runs: %d loads", n)
	}
	close(release)
	want := addrOf(t, e.Params, 102).String()
	for i := 0; i < 200; i++ {
		m.mu.Lock()
		n = len(f.loads)
		m.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n != 2 || loadedDst(f.loads[1]) != want {
		t.Fatalf("after the probe the next live address is loaded: %d loads", n)
	}

	// The next slot goes on after the address taken by the skip, not back to it.
	mu.Lock()
	now = now.Add(30 * time.Second)
	mu.Unlock()
	m.mu.Unlock()
	m.Tick(m.now())
	for i := 0; i < 200; i++ {
		m.mu.Lock()
		n = len(f.loads)
		m.mu.Unlock()
		if n == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.mu.Lock()
	if n != 3 || loadedDst(f.loads[2]) != addrOf(t, e.Params, 103).String() {
		t.Fatalf("the slot after a skip continues after it: %d loads", n)
	}
}
