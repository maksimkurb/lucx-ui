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
	"slices"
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
		n -= uint64(len(s.skippedOffsets(p)))
	}
	return n
}

// prefixHostBits is the number of address bits below the prefix.
func prefixHostBits(p netip.Prefix) int { return p.Addr().BitLen() - p.Bits() }

// skipsEnds is true for a prefix split into single addresses (/32 or /128 units) that is small
// enough to count offsets in: its network address and gateway are not handed out.
func (s Spec) skipsEnds(p netip.Prefix) bool {
	hb := prefixHostBits(p)
	return s.unitLen(p) == p.Addr().BitLen() && hb >= 2 && hb <= maxUnitBits
}

// reservedOffsets are the offsets inside a prefix of single addresses that are never handed out:
// the network address, the first host (providers use it as gateway, unless the prefix is below
// 8 addresses) and, for IPv4 only, the broadcast address.
func (s Spec) reservedOffsets(p netip.Prefix) []uint64 {
	size := uint64(1) << prefixHostBits(p)
	out := []uint64{0}
	if size >= 8 {
		out = append(out, 1)
	}
	if p.Addr().Is4() {
		out = append(out, size-1)
	}
	return out
}

// skippedOffsets is reservedOffsets plus the canonical slot, ascending.
func (s Spec) skippedOffsets(p netip.Prefix) []uint64 {
	out := s.reservedOffsets(p)
	if c := s.canonicalSlot(p); c >= 0 && !slices.Contains(out, uint64(c)) {
		out = append(out, uint64(c))
	}
	slices.Sort(out)
	return out
}

// canonicalSlot is the offset of the canonical address inside p, or -1.
func (s Spec) canonicalSlot(p netip.Prefix) int {
	c := s.Canonical6
	if p.Addr().Is4() {
		c = s.Canonical4
	}
	if !c.IsValid() || !p.Contains(c) || prefixHostBits(p) > maxUnitBits {
		return -1
	}
	return int(toU128(c).lo - toU128(p.Masked().Addr()).lo)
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

func (u u128) shl(n int) u128 {
	switch {
	case n == 0:
		return u
	case n >= 128:
		return u128{}
	case n >= 64:
		return u128{hi: u.lo << (n - 64)}
	}
	return u128{hi: u.hi<<n | u.lo>>(64-n), lo: u.lo << n}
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

// skipOffset maps the idx-th usable single address to its offset in the prefix.
func skipOffset(idx uint64, skipped []uint64) uint64 {
	off := idx
	for _, r := range skipped {
		if r <= off {
			off++
		}
	}
	return off
}

// randBits draws n random bits (0..128).
func randBits(r *drng, n int) u128 {
	switch {
	case n <= 0:
		return u128{}
	case n <= 64:
		return u128{lo: r.Uint64() >> (64 - n)}
	}
	return u128{hi: r.Uint64() >> (128 - n), lo: r.Uint64()}
}

// addrIn builds the address of unit idx inside p with a random host part.
func (s Spec) addrIn(r *drng, p netip.Prefix, idx uint64) netip.Addr {
	unitLen := s.unitLen(p)
	if p.Addr().Is4() {
		return s.addrIn4(r, p, unitLen, idx)
	}
	hostBits := 128 - unitLen
	// Past maxUnitBits units idx only names a block; the bits below it are drawn so the whole prefix is used.
	extra := max(unitLen-p.Bits()-maxUnitBits, 0)
	if s.skipsEnds(p) {
		off := skipOffset(idx, s.skippedOffsets(p))
		return toU128(p.Masked().Addr()).add(u128{lo: off}).addr()
	}
	base := toU128(p.Masked().Addr()).add(shl(idx, hostBits+extra))
	if extra > 0 {
		base = base.add(randBits(r, extra).shl(hostBits))
	}
	if hostBits == 0 {
		return base.addr()
	}
	for {
		// The draw order is part of the wire format: clients derive the same tables from it.
		var host u128
		if hostBits >= 64 {
			host = u128{hi: r.Uint64() & (math.MaxUint64 >> (128 - hostBits)), lo: r.Uint64()}
			if hostBits == 64 {
				host.hi = 0
			}
		} else {
			host = u128{lo: r.Uint64() & (1<<hostBits - 1)}
		}
		cand := base.add(host).addr()
		if cand == s.Canonical6 || (hostBits >= 3 && extra == 0 && (host == u128{} || host == u128{lo: 1})) {
			continue
		}
		return cand
	}
}

func (s Spec) addrIn4(r *drng, p netip.Prefix, unitLen int, idx uint64) netip.Addr {
	b := p.Masked().Addr().As4()
	pbase := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	hostBits := 32 - unitLen
	if s.skipsEnds(p) {
		return v4(pbase + uint32(skipOffset(idx, s.skippedOffsets(p))))
	}
	base := pbase + uint32(idx<<hostBits)
	if hostBits == 0 {
		return v4(base)
	}
	for {
		host := uint32(r.Uint64() & (1<<hostBits - 1))
		cand := v4(base + host)
		if cand == s.Canonical4 || (hostBits >= 2 && (host == 0 || (host == 1 && hostBits >= 3) || host == 1<<hostBits-1)) {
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
