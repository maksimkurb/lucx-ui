// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0
package spraylive

import (
	"encoding/binary"
	"net/netip"
	"reflect"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/bpf"
)

func testConfig() Config {
	return Config{
		Prefixes:  []netip.Prefix{netip.MustParsePrefix("2001:db8:1:200::/56"), netip.MustParsePrefix("203.0.113.0/24")},
		PortStart: 24000, PortEnd: 25023,
		Clients: []Client{{Key: "a1", Name: "router", Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:aa::/64")}}},
	}
}

// packet builds an IP+UDP header with a payload of size bytes announced, not carried.
func packet(src, dst string, size int) []byte {
	s, d := netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst)
	var b []byte
	if s.Addr().Is4() {
		b = make([]byte, 24)
		b[0], b[9] = 0x46, protoUDP // one word of IP options
		copy(b[12:], s.Addr().AsSlice())
		copy(b[16:], d.Addr().AsSlice())
	} else {
		b = make([]byte, 40)
		b[0], b[6] = 0x60, protoUDP
		copy(b[8:], s.Addr().AsSlice())
		copy(b[24:], d.Addr().AsSlice())
	}
	b = binary.BigEndian.AppendUint16(b, s.Port())
	b = binary.BigEndian.AppendUint16(b, d.Port())
	b = binary.BigEndian.AppendUint16(b, uint16(size+8))
	return append(b, make([]byte, 30)...)
}

func TestFilterPicksOnlyLanePackets(t *testing.T) {
	prog, err := filterProgram(testConfig(), 1)
	if err != nil {
		t.Fatal(err)
	}
	vm, err := bpf.NewVM(prog)
	if err != nil {
		t.Fatal(err)
	}
	tcp := packet("[2001:db8:aa::1]:5000", "[2001:db8:1:2ff::9]:24000", 1)
	tcp[6] = 6
	fragment := packet("198.51.100.7:5000", "203.0.113.9:24000", 1)
	fragment[7] = 1
	for name, tc := range map[string]struct {
		pkt  []byte
		want bool
	}{
		"request":                 {packet("[2001:db8:aa::1]:5000", "[2001:db8:1:2ff::9]:24000", 1), true},
		"reply":                   {packet("[2001:db8:1:200::9]:25023", "[2001:db8:aa::1]:5000", 1), true},
		"request over IPv4":       {packet("198.51.100.7:5000", "203.0.113.9:24500", 1), true},
		"reply over IPv4":         {packet("203.0.113.9:24500", "198.51.100.7:5000", 1), true},
		"port below the lane":     {packet("[2001:db8:aa::1]:5000", "[2001:db8:1:200::9]:23999", 1), false},
		"port above the lane":     {packet("[2001:db8:1:200::9]:25024", "[2001:db8:aa::1]:5000", 1), false},
		"neighbour of the prefix": {packet("[2001:db8:aa::1]:5000", "[2001:db8:1:300::9]:24000", 1), false},
		"lane port at the peer":   {packet("[2001:db8:aa::1]:24000", "[2001:db8:1:200::9]:443", 1), false},
		"not UDP":                 {tcp, false},
		"later IPv4 fragment":     {fragment, false},
	} {
		t.Run(name, func(t *testing.T) {
			n, err := vm.Run(tc.pkt)
			if err != nil {
				t.Fatal(err)
			}
			if (n > 0) != tc.want {
				t.Fatalf("filter returned %d, want accepted %v", n, tc.want)
			}
		})
	}
}

func TestSnapshotOfARouterThatMovesBetweenAddresses(t *testing.T) {
	start := time.Unix(1000, 0)
	c := newCollector(testConfig(), start)
	c.setDivisor(4)
	home := "[2001:db8:aa::1]:5000"
	for sec := range 5 {
		now := start.Add(time.Duration(sec) * time.Second)
		server := "[2001:db8:1:210::9]:24000"
		if sec >= 3 {
			server = "[2001:db8:1:211::9]:24000"
		}
		c.add(packet(home, server, 100), now)
		c.add(packet("[2001:db8:1:2ff::"+strconv.Itoa(sec+1)+"]:24001", "[2001:db8:aa::2]:5001", 1200), now)
	}
	c.add(packet("[2001:db8:1:211::9]:24000", home, 50), start.Add(4*time.Second))
	got := c.snapshot(9, start.Add(5*time.Second))
	want := LaneClientLive{
		Key: "a1", Name: "router", ReqRate: 4, RepRate: 4.8, ReqAddrs: 2, RepAddrs: 6, Peers: 2,
		PeerList: []string{"2001:db8:aa::1", "2001:db8:aa::2"},
		Requests: 5, Moves: 1, Replies: 6, Same: 1, LastMoveAt: 1003000,
	}
	if len(got.Clients) != 1 || !reflect.DeepEqual(got.Clients[0], want) {
		t.Fatalf("clients: %+v\nwant %+v", got.Clients, want)
	}
	wantPackets := []LanePacket{
		{Seq: 10, At: 1004000, Reply: true, Client: "a1", Server: "2001:db8:1:2ff::5", ServerPort: 24001, Peer: "2001:db8:aa::2", PeerPort: 5001, Cell: 127, Size: 1200},
		{Seq: 11, At: 1004000, Reply: true, Client: "a1", Server: "2001:db8:1:211::9", ServerPort: 24000, Peer: "2001:db8:aa::1", PeerPort: 5000, Cell: 8, Size: 50},
	}
	if got.Seq != 11 || !reflect.DeepEqual(got.Packets, wantPackets) {
		t.Fatalf("seq %d packets %+v", got.Seq, got.Packets)
	}
	late := c.snapshot(0, start.Add(70*time.Second)).Clients[0]
	if late.Requests != 0 || late.ReqAddrs != 0 || len(late.PeerList) != 0 {
		t.Fatalf("a minute later the client still shows %+v", late)
	}
}

func TestPeerOutsideEveryPoolIsNotCreditedToAClient(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newCollector(testConfig(), now)
	c.add(packet("198.51.100.7:5000", "203.0.113.128:24000", 10), now)
	got := c.snapshot(0, now)
	if len(got.Clients) != 2 || got.Clients[0].Requests != 0 || got.Clients[1].Key != "" || got.Clients[1].Requests != 1 {
		t.Fatalf("clients: %+v", got.Clients)
	}
	if got.Packets[0].Cell != 192 || got.Packets[0].Peer != "198.51.100.7" {
		t.Fatalf("packet: %+v", got.Packets[0])
	}
}

func TestSnapshotAfterACaptureRestartReturnsNewPackets(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newCollector(testConfig(), now)
	c.add(packet("198.51.100.7:5000", "203.0.113.1:24000", 10), now)
	if got := c.snapshot(5000, now); len(got.Packets) != 1 {
		t.Fatalf("a page that kept seq 5000 of the old capture got %d packets", len(got.Packets))
	}
}

func TestBusySecondIsShownWholeNotItsEnd(t *testing.T) {
	start := time.Unix(1000, 0)
	c := newCollector(testConfig(), start)
	for i := range maxSamples {
		c.add(packet("198.51.100.7:5000", "203.0.113.1:24000", 10), start.Add(time.Duration(i)*time.Second/maxSamples))
	}
	got := c.snapshot(0, start.Add(time.Second)).Packets
	if len(got) != maxReturned || got[0].At > 1000010 || got[len(got)-1].At < 1000980 {
		t.Fatalf("%d packets from %d to %d ms: the dots of a second must not fly in one bunch", len(got), got[0].At, got[len(got)-1].At)
	}
}

// fakeSource feeds packets at a fixed rate of its own clock.
type fakeSource struct {
	mu      sync.Mutex
	now     time.Time
	perSec  int
	filters int
	closed  chan struct{}
}

func (f *fakeSource) clock() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }

func (f *fakeSource) read(b []byte) (int, error) {
	runtime.Gosched()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(time.Second / time.Duration(f.perSec))
	return copy(b, packet("198.51.100.7:5000", "203.0.113.1:24000", 10)), nil
}

func (f *fakeSource) setFilter([]bpf.RawInstruction) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filters++
	return nil
}

func (f *fakeSource) close() { close(f.closed) }

func TestCaptureOfABusyLaneThinsOutAndEndsWithThePage(t *testing.T) {
	src := &fakeSource{now: time.Unix(1000, 0), perSec: 4000, closed: make(chan struct{})}
	opened := 0
	m := newManager(func([]bpf.RawInstruction) (source, error) { opened++; return src, nil }, src.clock)
	if _, err := m.Snapshot(7, testConfig(), 0); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	divisor := 1
	for divisor < 4 && time.Now().Before(deadline) {
		s, err := m.Snapshot(7, testConfig(), 0)
		if err != nil {
			t.Fatal(err)
		}
		divisor = s.Divisor
		time.Sleep(time.Millisecond)
	}
	if divisor < 4 || opened != 1 {
		t.Fatalf("4000 packets a second are sampled 1 of %d, captures opened %d", divisor, opened)
	}
	select {
	case <-src.closed:
	case <-time.After(20 * time.Second):
		t.Fatal("the capture goes on though nobody polls")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sessions) != 0 {
		t.Fatal("the ended capture is still registered")
	}
}

func TestPoolWithTooManyPrefixesIsRefused(t *testing.T) {
	cfg := testConfig()
	for i := range maxPrefixes {
		cfg.Prefixes = append(cfg.Prefixes, netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i), 0, 0}), 24))
	}
	if _, err := newManager(nil, time.Now).Snapshot(1, cfg, 0); err == nil {
		t.Fatal("a filter over the kernel's instruction limit must be refused, not truncated")
	}
}
