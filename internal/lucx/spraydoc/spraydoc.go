// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package spraydoc is the spray.json document a subscription server publishes for a client panel:
// everything an AWG outbound needs to build its own rules for the lanes of that subscription.
package spraydoc

import (
	"encoding/json"
	"fmt"
	"net/netip"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
)

const (
	// Version is the schema version of the document.
	Version = 1
	// MaxBytes bounds what a client panel reads.
	MaxBytes = 256 << 10
	maxLanes = 32
	maxPfx   = 64
	maxS4    = 1024
)

// Doc is the document: a version and the lanes reachable by one subscription.
type Doc struct {
	V           int    `json:"v" example:"1"`
	GeneratedAt int64  `json:"generatedAt" example:"1760000000"`
	Lanes       []Lane `json:"lanes"`
}

// Lane is one lane: the hello lane (Port is the inbound's server port) plus the pool, the
// S4 pad of the AWG inbound and the listen port of the client.
type Lane struct {
	nodetype.HelloLane
	Pool       nodetype.HelloPool `json:"pool"`
	S4         int                `json:"s4" example:"0"`
	ListenPort int                `json:"listenPort" example:"51821"`
	// ClientPool is the effective client address pool of this subscription: the explicit
	// server setting wins over the last accepted announcement, and neither means no pool.
	ClientPool *ClientPool `json:"clientPool,omitempty"`
}

// ClientPool is what the client may send from and what the server answers to.
type ClientPool struct {
	Prefixes []string `json:"prefixes"`
	// Origin is "explicit" (set in the client form on the server) or "announced".
	Origin string `json:"origin" example:"explicit"`
	// SeenAt is when the accepted announcement was last refreshed, unix seconds.
	SeenAt int64  `json:"seenAt,omitempty" example:"1760000000"`
	Digest string `json:"digest,omitempty" example:"0123456789abcdef"`
}

// Spec resolves the announced or explicit client pool.
func (c *ClientPool) Spec() (addrpool.Spec, error) {
	prefixes, err := addrpool.ParseClientPool(c.Prefixes)
	if err != nil {
		return addrpool.Spec{}, err
	}
	return addrpool.ClientPoolSpec(prefixes), nil
}

// Spec resolves the pool prefixes and canonical addresses.
func (l Lane) Spec() (addrpool.Spec, error) {
	spec := addrpool.Spec{Ban6: l.Pool.Ban6, Ban4: l.Pool.Ban4}
	for _, x := range l.Pool.Prefixes {
		p, err := addrpool.ParsePrefix(x)
		if err != nil {
			return spec, err
		}
		spec.Prefixes = append(spec.Prefixes, p)
	}
	spec.Canonical6, _ = netip.ParseAddr(l.Pool.Canonical6)
	spec.Canonical4, _ = netip.ParseAddr(l.Pool.Canonical4)
	return spec, nil
}

// Config is the lane config both sides derive their tables from.
func (l Lane) Config() addrpool.LaneConfig {
	return addrpool.LaneConfig{
		Lane: addrpool.Lane(l.Lane), PortStart: l.PortStart, PortEnd: l.PortEnd,
		ClientPortStart: l.ClientPortStart, ClientPortEnd: l.ClientPortEnd,
		Addrs: l.Addrs, Ports: l.Ports, ClientPorts: l.ClientPorts, Clients: l.Clients,
	}
}

// Plan is the effective sizing.
func (l Lane) Plan() addrpool.Sizing {
	return addrpool.Sizing{Addrs: l.PlanAddrs, Ports: l.PlanPorts, ClientPorts: l.PlanClientPorts}
}

// ComputeDigest derives the tables of the stored epoch and fingerprints them, the client pool
// included; "" when the pool does not parse.
func (l Lane) ComputeDigest() string {
	spec, err := l.Spec()
	if err != nil {
		return ""
	}
	d := addrpool.Digest(spec, l.Config(), l.Plan(), l.Epoch)
	if l.ClientPool != nil {
		cs, err := l.ClientPool.Spec()
		if err != nil {
			return ""
		}
		d += "." + addrpool.ClientPoolVersion(cs)
	}
	return d
}

func portOK(p int) bool { return p >= 1 && p <= 65535 }

func unsafePrefix(p netip.Prefix) error {
	a := p.Addr()
	if a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() {
		return fmt.Errorf("pool prefix %s is not a routable address range", p)
	}
	if (a.Is4() && p.Bits() < 8) || (a.Is6() && p.Bits() < 16) {
		return fmt.Errorf("pool prefix %s is too wide", p)
	}
	return nil
}

// Validate refuses a lane that is malformed, oversized or would point the rules at an unsafe address.
func (l Lane) Validate() error {
	lane := addrpool.Lane(l.Lane)
	if !addrpool.ValidLane(lane) || addrpool.ClassALane(lane) {
		return fmt.Errorf("lane %q cannot be applied by an outbound", l.Lane)
	}
	if !portOK(l.Port) || !portOK(l.PortStart) || !portOK(l.PortEnd) || l.PortStart > l.PortEnd {
		return fmt.Errorf("server port %d or range %d-%d is invalid", l.Port, l.PortStart, l.PortEnd)
	}
	if lane == addrpool.LaneMirror && (!portOK(l.ClientPortStart) || !portOK(l.ClientPortEnd) || l.ClientPortEnd-l.ClientPortStart < 1) {
		return fmt.Errorf("lane mirror needs a client source-port range of at least 2 ports")
	}
	if n := len(l.Pool.Prefixes); n == 0 || n > maxPfx {
		return fmt.Errorf("the pool has %d prefixes, want 1-%d", n, maxPfx)
	}
	if l.Pool.Ban6 < 0 || l.Pool.Ban6 > 128 || l.Pool.Ban4 < 0 || l.Pool.Ban4 > 32 {
		return fmt.Errorf("the pool ban unit is out of range")
	}
	spec, err := l.Spec()
	if err != nil {
		return err
	}
	for _, p := range spec.Prefixes {
		if err := unsafePrefix(p); err != nil {
			return err
		}
	}
	for _, c := range []netip.Addr{spec.Canonical6, spec.Canonical4} {
		if !c.IsValid() {
			continue
		}
		inside := false
		for _, p := range spec.Prefixes {
			inside = inside || p.Contains(c)
		}
		if !inside {
			return fmt.Errorf("canonical address %s is outside the pool", c)
		}
	}
	if l.PlanAddrs < 1 || l.PlanAddrs > 4*addrpool.MaxAddrs || l.PlanPorts < 1 || l.PlanPorts > addrpool.MaxPorts ||
		l.PlanClientPorts < 1 || l.PlanClientPorts > addrpool.MaxClientPorts {
		return fmt.Errorf("the lane sizing %d/%d/%d is out of range", l.PlanAddrs, l.PlanPorts, l.PlanClientPorts)
	}
	for _, v := range []int{l.Addrs, l.Ports, l.ClientPorts, l.Clients} {
		if v < 0 || v > 1<<20 {
			return fmt.Errorf("a sizing override is out of range")
		}
	}
	if l.Epoch < 1 || l.EpochStart < 0 || (l.EpochPeriod != 0 && l.EpochPeriod < addrpool.MinEpochPeriod) {
		return fmt.Errorf("the epoch %d, start %d or period %d is invalid", l.Epoch, l.EpochStart, l.EpochPeriod)
	}
	if l.S4 < 0 || l.S4 > maxS4 {
		return fmt.Errorf("S4 %d is out of range", l.S4)
	}
	if l.ListenPort < 0 || l.ListenPort > 65535 {
		return fmt.Errorf("listen port %d is out of range", l.ListenPort)
	}
	if l.ClientPool != nil {
		cs, err := l.ClientPool.Spec()
		if err != nil {
			return fmt.Errorf("client pool: %w", err)
		}
		if l.ClientPool.Origin != "explicit" && l.ClientPool.Origin != "announced" {
			return fmt.Errorf("client pool origin %q is unknown", l.ClientPool.Origin)
		}
		if l.ClientPool.Digest != "" && l.ClientPool.Digest != addrpool.ClientPoolVersion(cs) {
			return fmt.Errorf("the client pool digest %s differs from the prefixes (server %s)", l.ClientPool.Digest, addrpool.ClientPoolVersion(cs))
		}
	}
	if l.Digest != "" {
		if got := l.ComputeDigest(); got != l.Digest {
			return fmt.Errorf("this panel derives other tables than the server (digest %s, server %s): update both panels to the same version", got, l.Digest)
		}
	}
	return nil
}

// Parse decodes and validates a document.
func Parse(b []byte) (Doc, error) {
	var d Doc
	if len(b) > MaxBytes {
		return d, fmt.Errorf("the lane document is larger than %d bytes", MaxBytes)
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return d, fmt.Errorf("the lane document is not valid JSON: %w", err)
	}
	if d.V != Version {
		return d, fmt.Errorf("the lane document has version %d, this panel reads version %d: update the panel", d.V, Version)
	}
	if len(d.Lanes) == 0 || len(d.Lanes) > maxLanes {
		return d, fmt.Errorf("the lane document has %d lanes", len(d.Lanes))
	}
	for i := range d.Lanes {
		if err := d.Lanes[i].Validate(); err != nil {
			return d, fmt.Errorf("lane %d: %w", i+1, err)
		}
	}
	return d, nil
}
