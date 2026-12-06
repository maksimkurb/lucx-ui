// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// Client pool limits: a client announces its own prefixes, so both the count and the
// width are bounded.
const (
	MaxClientPoolPrefixes = 16
	MaxClientPoolAddrs    = 256
	MinClientPoolAddrs    = 16
	// clientAddrsEach multiplies the ban units so a /64 still gets a random-looking set.
	clientAddrsEach = 4
)

// ClientPoolSpec is the shared client pool view: prefixes only, default ban units, no
// canonical address. Both the server and the client derive the same addresses from it.
func ClientPoolSpec(prefixes []netip.Prefix) Spec {
	s := Spec{Ban6: 64, Ban4: 32}
	for _, p := range prefixes {
		s.Prefixes = append(s.Prefixes, p.Masked())
	}
	slices.SortFunc(s.Prefixes, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
	return s
}

// unsafeClientPrefix rejects ranges that are not a public or private unicast range.
func unsafeClientPrefix(p netip.Prefix) error {
	a := p.Addr()
	if a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() {
		return fmt.Errorf("prefix %s is not a routable address range", p)
	}
	if (a.Is4() && p.Bits() < 8) || (a.Is6() && p.Bits() < 16) {
		return fmt.Errorf("prefix %s is too wide, use /%d or longer", p, map[bool]int{true: 16, false: 8}[a.Is6()])
	}
	return nil
}

// ParseClientPool parses and validates an announced or explicitly set client pool.
func ParseClientPool(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := ParsePrefix(s)
		if err != nil {
			return nil, err
		}
		if err := unsafeClientPrefix(p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the client address pool has no prefixes")
	}
	if len(out) > MaxClientPoolPrefixes {
		return nil, fmt.Errorf("the client address pool has %d prefixes, at most %d are allowed", len(out), MaxClientPoolPrefixes)
	}
	return out, nil
}

// ClientPoolVersion fingerprints the client pool: a changed pool yields a new address list.
func ClientPoolVersion(spec Spec) string {
	h := sha256.New()
	for _, p := range spec.Prefixes {
		fmt.Fprintf(h, "%s;", p)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// ClientPoolSize is how many addresses of one family a client pool yields.
func ClientPoolSize(spec Spec) int {
	n := int(min(spec.Units(), MaxClientPoolAddrs/clientAddrsEach)) * clientAddrsEach
	return max(n, MinClientPoolAddrs)
}

// ClientPoolAddrs derives the addresses a client sends from and the server answers to.
// The inputs are the normalized pool, the family, the lane epoch and the pool version.
func ClientPoolAddrs(spec Spec, v6 bool, epoch int) []netip.Addr {
	fs := spec.Family(v6)
	if len(fs.Prefixes) == 0 {
		return nil
	}
	seed := seedOf(ClientPoolVersion(spec), epoch, map[bool]string{true: "cp6", false: "cp4"}[v6])
	picked := Pick(fs, ClientPoolSize(fs), seed)
	out := make([]netip.Addr, 0, len(picked))
	seen := make(map[netip.Addr]struct{}, len(picked))
	for _, a := range picked {
		if _, dup := seen[a]; dup {
			continue
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	return out
}
