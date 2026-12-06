// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import (
	"crypto/sha256"
	"encoding/binary"
)

// drng is a deterministic generator whose stream is fixed by this code alone: tables derived from
// it must match across Go releases and machines, which math/rand/v2 does not promise.
type drng struct {
	seed uint64
	ctr  uint64
	buf  [4]uint64
	n    int
}

func newRand(seed uint64) *drng { return &drng{seed: seed} }

// Uint64 returns the next 64 bits: blocks of SHA-256(seed || counter), read as four words.
func (r *drng) Uint64() uint64 {
	if r.n == 0 {
		var in [16]byte
		binary.BigEndian.PutUint64(in[:8], r.seed)
		binary.BigEndian.PutUint64(in[8:], r.ctr)
		r.ctr++
		sum := sha256.Sum256(in[:])
		for i := range r.buf {
			r.buf[i] = binary.BigEndian.Uint64(sum[i*8:])
		}
		r.n = len(r.buf)
	}
	r.n--
	return r.buf[len(r.buf)-1-r.n]
}

// Uint64N returns a uniform value in [0, n) by rejection sampling.
func (r *drng) Uint64N(n uint64) uint64 {
	if n == 0 {
		return 0
	}
	limit := ^uint64(0) - (^uint64(0))%n
	for {
		if v := r.Uint64(); v < limit {
			return v % n
		}
	}
}

// IntN returns a uniform value in [0, n).
func (r *drng) IntN(n int) int { return int(r.Uint64N(uint64(n))) }

// Shuffle is Fisher-Yates over n elements.
func (r *drng) Shuffle(n int, swap func(i, j int)) {
	for i := n - 1; i > 0; i-- {
		swap(i, int(r.Uint64N(uint64(i+1))))
	}
}
