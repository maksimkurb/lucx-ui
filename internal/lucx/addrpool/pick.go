// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"math"
	"math/bits"
	"net/netip"
	"sort"
)

const maxUnitBits = 62

// unitCount is how many ban units p holds; a prefix longer than the ban length is one unit.
func (s Spec) unitLen(p netip.Prefix) int {
	ban := s.Ban4
	if p.Addr().Is6() {
		ban = s.Ban6
	}
	return max(p.Bits(), ban)
}

func (s Spec) unitCount(p netip.Prefix) uint64 {
	shift := s.unitLen(p) - p.Bits()
	if shift > maxUnitBits {
		shift = maxUnitBits
	}
	n := uint64(1) << shift
	if s.skipsEnds(p) {
		n -= uint64(len(s.reservedOffsets(p)))
		if c := s.canonicalSlot(p); c >= 0 && !s.isReserved(p, uint32(c)) {
			n--
		}
	}
	return n
}

// reservedOffsets are the offsets inside an IPv4 prefix split into single addresses that are never
// handed out: the network and broadcast addresses, and the first host, which providers use as gateway
// (not for a prefix smaller than a /29, where it would leave too few hosts).
func (s Spec) reservedOffsets(p netip.Prefix) []uint32 {
	size := uint32(1) << (32 - p.Bits())
	if size >= 8 {
		return []uint32{0, 1, size - 1}
	}
	return []uint32{0, size - 1}
}

func (s Spec) isReserved(p netip.Prefix, off uint32) bool {
	for _, r := range s.reservedOffsets(p) {
		if r == off {
			return true
		}
	}
	return false
}

// skipsEnds is true for an IPv4 prefix split into single addresses: its network and broadcast addresses are not hosts.
func (s Spec) skipsEnds(p netip.Prefix) bool {
	return p.Addr().Is4() && s.unitLen(p) == 32 && p.Bits() < 31
}

// canonicalSlot is the offset of the canonical address inside p, or -1.
func (s Spec) canonicalSlot(p netip.Prefix) int {
	if !s.Canonical4.IsValid() || !p.Contains(s.Canonical4) {
		return -1
	}
	c, b := s.Canonical4.As4(), p.Masked().Addr().As4()
	return int((uint32(c[0])<<24 | uint32(c[1])<<16 | uint32(c[2])<<8 | uint32(c[3])) - (uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])))
}

// Units is the number of distinct ban units in the pool, saturating.
func (s Spec) Units() uint64 {
	var total uint64
	for _, p := range s.Prefixes {
		c := s.unitCount(p)
		if total > math.MaxUint64-c {
			return math.MaxUint64
		}
		total += c
	}
	return total
}

// Family returns the pool restricted to one address family.
func (s Spec) Family(v6 bool) Spec {
	out := s
	out.Prefixes = nil
	for _, p := range s.Prefixes {
		if p.Addr().Is6() == v6 {
			out.Prefixes = append(out.Prefixes, p)
		}
	}
	return out
}

// quotas splits k units over the prefixes: every prefix once, the rest by size, capped at its units.
func quotas(counts []uint64, k int) []int {
	q := make([]int, len(counts))
	if k <= 0 {
		return q
	}
	if k < len(counts) {
		return q
	}
	rest := k - len(counts)
	for i := range q {
		q[i] = 1
	}
	var capTotal float64
	for _, c := range counts {
		capTotal += float64(c - 1)
	}
	if capTotal == 0 || rest == 0 {
		return q
	}
	type frac struct {
		i int
		f float64
	}
	var fr []frac
	given := 0
	for i, c := range counts {
		share := float64(rest) * float64(c-1) / capTotal
		add := int(math.Min(math.Floor(share), float64(c-1)))
		q[i] += add
		given += add
		fr = append(fr, frac{i, share - math.Floor(share)})
	}
	sort.SliceStable(fr, func(a, b int) bool { return fr[a].f > fr[b].f })
	for left := rest - given; left > 0; {
		progressed := false
		for _, f := range fr {
			if left == 0 {
				break
			}
			if uint64(q[f.i]) < counts[f.i] {
				q[f.i]++
				left--
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return q
}

// distinctIndexes draws q distinct values below count.
func distinctIndexes(r *drng, count uint64, q int) []uint64 {
	if uint64(q) >= count {
		out := make([]uint64, count)
		for i := range out {
			out[i] = uint64(i)
		}
		return out
	}
	if count <= uint64(q)*4 {
		perm := make([]uint64, count)
		for i := range perm {
			perm[i] = uint64(i)
		}
		for i := 0; i < q; i++ {
			j := i + int(r.Uint64N(count-uint64(i)))
			perm[i], perm[j] = perm[j], perm[i]
		}
		return perm[:q]
	}
	seen := make(map[uint64]struct{}, q)
	out := make([]uint64, 0, q)
	for len(out) < q {
		v := r.Uint64N(count)
		if _, dup := seen[v]; !dup {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

type u128 struct{ hi, lo uint64 }

func toU128(a netip.Addr) u128 {
	b := a.As16()
	var u u128
	for i := 0; i < 8; i++ {
		u.hi = u.hi<<8 | uint64(b[i])
		u.lo = u.lo<<8 | uint64(b[8+i])
	}
	return u
}

func (u u128) addr() netip.Addr {
	var b [16]byte
	for i := 0; i < 8; i++ {
		b[i] = byte(u.hi >> (56 - 8*i))
		b[8+i] = byte(u.lo >> (56 - 8*i))
	}
	return netip.AddrFrom16(b)
}

func (u u128) add(v u128) u128 {
	lo, carry := bits.Add64(u.lo, v.lo, 0)
	hi, _ := bits.Add64(u.hi, v.hi, carry)
	return u128{hi, lo}
}

func shl(v uint64, n int) u128 {
	switch {
	case n == 0:
		return u128{0, v}
	case n >= 128:
		return u128{}
	case n >= 64:
		return u128{v << (n - 64), 0}
	}
	return u128{v >> (64 - n), v << n}
}

// addrIn builds the address of unit idx inside p with a random host part.
func (s Spec) addrIn(r *drng, p netip.Prefix, idx uint64) netip.Addr {
	unitLen := s.unitLen(p)
	if p.Addr().Is4() {
		return s.addrIn4(r, p, unitLen, idx)
	}
	hostBits := 128 - unitLen
	base := toU128(p.Masked().Addr()).add(shl(idx, hostBits))
	for {
		var host u128
		switch {
		case hostBits >= 64:
			host = u128{hi: r.Uint64() & (math.MaxUint64 >> (128 - hostBits)), lo: r.Uint64()}
			if hostBits == 64 {
				host.hi = 0
			}
		default:
			host = u128{lo: r.Uint64() & (1<<hostBits - 1)}
		}
		if hostBits == 0 {
			return base.addr()
		}
		cand := base.add(host).addr()
		if (host == u128{}) || (host == u128{lo: 1}) || cand == s.Canonical6 {
			if hostBits < 3 {
				return cand
			}
			continue
		}
		return cand
	}
}

func (s Spec) addrIn4(r *drng, p netip.Prefix, unitLen int, idx uint64) netip.Addr {
	b := p.Masked().Addr().As4()
	base := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	hostBits := 32 - unitLen
	base += uint32(idx << hostBits)
	if hostBits == 0 {
		if s.skipsEnds(p) {
			// unit idx counts usable hosts: skip the reserved offsets and the canonical one
			res := s.reservedOffsets(p)
			off := idx + 1
			if len(res) == 3 {
				off++
			}
			if c := s.canonicalSlot(p); c >= 0 && !s.isReserved(p, uint32(c)) && off >= uint64(c) {
				off++
			}
			return v4(uint32(p.Masked().Addr().As4()[0])<<24 | uint32(p.Masked().Addr().As4()[1])<<16 | uint32(p.Masked().Addr().As4()[2])<<8 | uint32(p.Masked().Addr().As4()[3]) + uint32(off))
		}
		return v4(base)
	}
	for {
		host := uint32(r.Uint64() & (1<<hostBits - 1))
		cand := v4(base + host)
		if hostBits >= 2 && (host == 0 || (host == 1 && hostBits >= 3) || host == 1<<hostBits-1 || cand == s.Canonical4) {
			continue
		}
		return cand
	}
}

func v4(u uint32) netip.Addr {
	return netip.AddrFrom4([4]byte{byte(u >> 24), byte(u >> 16), byte(u >> 8), byte(u)})
}

// Pick returns n addresses from distinct ban units: every prefix at least once, the rest in
// proportion to prefix size. With n above the unit count units repeat but addresses differ.
func Pick(spec Spec, n int, seed uint64) []netip.Addr {
	if n <= 0 || len(spec.Prefixes) == 0 {
		return nil
	}
	r := newRand(seed)
	counts := make([]uint64, len(spec.Prefixes))
	var total uint64
	for i, p := range spec.Prefixes {
		counts[i] = spec.unitCount(p)
		total += counts[i]
	}
	k := n
	if uint64(k) > total {
		k = int(total)
	}
	order := make([]int, len(counts))
	for i := range order {
		order[i] = i
	}
	q := quotas(counts, k)
	if k < len(counts) {
		r.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		for _, i := range order[:k] {
			q[i] = 1
		}
	}
	type unit struct {
		pi  int
		idx uint64
	}
	perPrefix := make([][]unit, len(counts))
	for i, c := range counts {
		for _, idx := range distinctIndexes(r, c, q[i]) {
			perPrefix[i] = append(perPrefix[i], unit{i, idx})
		}
	}
	var units []unit
	for round := 0; len(units) < k; round++ {
		for i := range perPrefix {
			if round < len(perPrefix[i]) {
				units = append(units, perPrefix[i][round])
			}
		}
	}
	out := make([]netip.Addr, 0, n)
	seen := make(map[netip.Addr]struct{}, n)
	for i := 0; i < n; i++ {
		u := units[i%len(units)]
		var a netip.Addr
		for try := 0; try < 8; try++ {
			a = spec.addrIn(r, spec.Prefixes[u.pi], u.idx)
			if _, dup := seen[a]; !dup {
				break
			}
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	return out
}

// UnitPrefix is the ban unit that holds a: the subnet a client may hop inside.
func (s Spec) UnitPrefix(a netip.Addr) netip.Prefix {
	for _, p := range s.Prefixes {
		if p.Contains(a) {
			return netip.PrefixFrom(a, s.unitLen(p)).Masked()
		}
	}
	return netip.PrefixFrom(a, a.BitLen())
}
