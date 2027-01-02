// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0
package spraylive

import (
	"cmp"
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
	windowSec   = 60
	rateSec     = 5
	ringSize    = 2 * maxSamples
	maxReturned = 120
	// maxTracked bounds the address maps: anybody can send to the pool from any source address.
	maxTracked = 4096
	maxPeers   = 16
	// Cells is how many parts of the pool the map draws.
	Cells = 256
)

// LanePacket is one sampled packet. Server is the pool address, Peer the client side.
type LanePacket struct {
	Seq        uint64 `json:"seq" example:"41"`
	At         int64  `json:"at" example:"1767225600000"` // unix milliseconds
	Reply      bool   `json:"reply" example:"true"`
	Client     string `json:"client" example:"a1"`
	Server     string `json:"server" example:"2001:db8:1:2ff::5"`
	ServerPort int    `json:"serverPort" example:"24001"`
	Peer       string `json:"peer" example:"2001:db8:aa::2"`
	PeerPort   int    `json:"peerPort" example:"50008"`
	Cell       int    `json:"cell" example:"255"`
	Size       int    `json:"size" example:"1324"`
}

// LaneClientLive is the last minute of one client; key "" collects peers outside every client pool.
type LaneClientLive struct {
	Key      string  `json:"key" example:"a1"`
	Name     string  `json:"name" example:"router"`
	ReqRate  float64 `json:"reqRate" example:"550"` // packets per second
	RepRate  float64 `json:"repRate" example:"950"`
	ReqAddrs int     `json:"reqAddrs" example:"1024"` // distinct server addresses requests came to
	RepAddrs int     `json:"repAddrs" example:"1024"` // distinct server addresses replies left from
	Peers    int     `json:"peers" example:"16"`
	// PeerList is the client addresses seen, sorted, at most 16.
	PeerList []string `json:"peerList" example:"[\"2001:db8:aa::2\"]"`
	// Requests, Moves, Replies and Same count samples: a move is a request to another address than
	// the one before, same is a reply from the address the last request came to.
	Requests   int   `json:"requests" example:"3300"`
	Moves      int   `json:"moves" example:"3290"`
	Replies    int   `json:"replies" example:"5700"`
	Same       int   `json:"same" example:"6"`
	LastMoveAt int64 `json:"lastMoveAt" example:"1767225600000"` // unix milliseconds, 0 before the first move
}

// LaneLive is the answer to one poll. Seq goes back as since with the next one.
type LaneLive struct {
	Seq       uint64           `json:"seq" example:"41"`
	Now       int64            `json:"now" example:"1767225600500"`
	Divisor   int              `json:"divisor" example:"8"` // one packet of this many is sampled
	WindowSec int              `json:"windowSec" example:"60"`
	Cells     int              `json:"cells" example:"256"`
	Prefixes  []string         `json:"prefixes" example:"[\"2001:db8:1:200::/56\"]"`
	Clients   []LaneClientLive `json:"clients"`
	Packets   []LanePacket     `json:"packets"`
}

type bucket struct {
	sec                            int64
	reqWeight, repWeight           int
	requests, moves, replies, same int
}

type clientState struct {
	req, rep, peers map[netip.Addr]int64
	buckets         [windowSec]bucket
	last            netip.Addr
	lastMove        int64
}

func (s *clientState) at(sec int64) *bucket {
	b := &s.buckets[sec%windowSec]
	if b.sec != sec {
		*b = bucket{sec: sec}
	}
	return b
}

// collector turns sampled headers into the numbers of the last minute.
type collector struct {
	mu      sync.Mutex
	cfg     Config
	divisor int
	started int64
	seq     uint64
	ring    []LanePacket
	states  map[string]*clientState
}

func newCollector(cfg Config, now time.Time) *collector {
	return &collector{cfg: cfg, divisor: 1, started: now.Unix(), states: map[string]*clientState{}}
}

func (c *collector) setConfig(cfg Config) {
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
}

func (c *collector) setDivisor(d int) {
	c.mu.Lock()
	c.divisor = d
	c.mu.Unlock()
}

func containing(ps []netip.Prefix, a netip.Addr) int {
	return slices.IndexFunc(ps, func(p netip.Prefix) bool { return p.Contains(a) })
}

// cellOf places a pool address on the map: the prefixes share the cells evenly, and inside a
// prefix the eight bits after it choose the cell.
func cellOf(ps []netip.Prefix, i int, a netip.Addr) int {
	raw, bits := a.AsSlice(), ps[i].Bits()
	v := 0
	for n := range 8 {
		v <<= 1
		if at := bits + n; at < len(raw)*8 {
			v |= int(raw[at/8]>>(7-at%8)) & 1
		}
	}
	return (i*Cells + v) / len(ps)
}

func remember(m map[netip.Addr]int64, a netip.Addr, sec int64) {
	if _, known := m[a]; known || len(m) < maxTracked {
		m[a] = sec
	}
}

func (c *collector) add(b []byte, now time.Time) {
	h, ok := parseHeader(b)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	server, peer, reply := h.dst, h.src, false
	i := containing(c.cfg.Prefixes, server.Addr())
	if i < 0 || !c.inRange(server) {
		server, peer, reply = h.src, h.dst, true
		i = containing(c.cfg.Prefixes, server.Addr())
		if i < 0 || !c.inRange(server) {
			return
		}
	}
	key := ""
	for _, cl := range c.cfg.Clients {
		if containing(cl.Prefixes, peer.Addr()) >= 0 {
			key = cl.Key
			break
		}
	}
	s := c.states[key]
	if s == nil {
		s = &clientState{req: map[netip.Addr]int64{}, rep: map[netip.Addr]int64{}, peers: map[netip.Addr]int64{}}
		c.states[key] = s
	}
	sec := now.Unix()
	k := s.at(sec)
	remember(s.peers, peer.Addr(), sec)
	if reply {
		remember(s.rep, server.Addr(), sec)
		k.repWeight += c.divisor
		k.replies++
		if server.Addr() == s.last {
			k.same++
		}
	} else {
		remember(s.req, server.Addr(), sec)
		k.reqWeight += c.divisor
		k.requests++
		if s.last.IsValid() && s.last != server.Addr() {
			k.moves++
			s.lastMove = now.UnixMilli()
		}
		s.last = server.Addr()
	}
	c.seq++
	if len(c.ring) == ringSize {
		c.ring = slices.Delete(c.ring, 0, ringSize/4)
	}
	c.ring = append(c.ring, LanePacket{
		Seq: c.seq, At: now.UnixMilli(), Reply: reply, Client: key,
		Server: server.Addr().String(), ServerPort: int(server.Port()),
		Peer: peer.Addr().String(), PeerPort: int(peer.Port()),
		Cell: cellOf(c.cfg.Prefixes, i, server.Addr()), Size: h.size,
	})
}

func (c *collector) inRange(a netip.AddrPort) bool {
	return int(a.Port()) >= c.cfg.PortStart && int(a.Port()) <= c.cfg.PortEnd
}

func (s *clientState) live(cl Client, sec, started int64) LaneClientLive {
	out := LaneClientLive{Key: cl.Key, Name: cl.Name, PeerList: []string{}}
	if s == nil {
		return out
	}
	for _, m := range []map[netip.Addr]int64{s.req, s.rep, s.peers} {
		for a, seen := range m {
			if seen <= sec-windowSec {
				delete(m, a)
			}
		}
	}
	full, reqWeight, repWeight := min(max(sec-started, 1), rateSec), 0, 0
	for _, b := range s.buckets {
		if b.sec <= sec-windowSec {
			continue
		}
		out.Requests += b.requests
		out.Moves += b.moves
		out.Replies += b.replies
		out.Same += b.same
		// The running second is not over yet, so the rate takes the ones before it.
		if b.sec < sec && b.sec >= sec-full {
			reqWeight += b.reqWeight
			repWeight += b.repWeight
		}
	}
	out.ReqRate, out.RepRate = float64(reqWeight)/float64(full), float64(repWeight)/float64(full)
	out.ReqAddrs, out.RepAddrs, out.Peers = len(s.req), len(s.rep), len(s.peers)
	peers := make([]netip.Addr, 0, len(s.peers))
	for a := range s.peers {
		peers = append(peers, a)
	}
	slices.SortFunc(peers, netip.Addr.Compare)
	for _, a := range peers[:min(len(peers), maxPeers)] {
		out.PeerList = append(out.PeerList, a.String())
	}
	out.LastMoveAt = s.lastMove
	return out
}

func (c *collector) snapshot(since uint64, now time.Time) LaneLive {
	c.mu.Lock()
	defer c.mu.Unlock()
	if since > c.seq {
		// The capture restarted since the last poll, and its numbers with it.
		since = 0
	}
	out := LaneLive{
		Seq: c.seq, Now: now.UnixMilli(), Divisor: c.divisor, WindowSec: windowSec, Cells: Cells,
		Prefixes: []string{}, Clients: []LaneClientLive{}, Packets: []LanePacket{},
	}
	for _, p := range c.cfg.Prefixes {
		out.Prefixes = append(out.Prefixes, p.String())
	}
	for _, cl := range c.cfg.Clients {
		out.Clients = append(out.Clients, c.states[cl.Key].live(cl, now.Unix(), c.started))
	}
	if other := c.states[""].live(Client{}, now.Unix(), c.started); other.Requests+other.Replies > 0 {
		out.Clients = append(out.Clients, other)
	}
	first, _ := slices.BinarySearchFunc(c.ring, since+1, func(p LanePacket, seq uint64) int { return cmp.Compare(p.Seq, seq) })
	fresh := c.ring[first:]
	if n := len(fresh); n > maxReturned {
		for i := range maxReturned {
			out.Packets = append(out.Packets, fresh[i*n/maxReturned])
		}
		return out
	}
	out.Packets = append(out.Packets, fresh...)
	return out
}
