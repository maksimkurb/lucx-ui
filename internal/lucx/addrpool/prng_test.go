// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import "testing"

// The stream is part of the wire contract between a server and its clients: these values were
// computed independently with SHA-256 and must never change.
func TestDrngStreamIsPinned(t *testing.T) {
	r := newRand(42)
	want := []uint64{0xbf5e93c443151c95, 0x541e8a3161ea3c06, 0xa1fc12195ef52dbc, 0x49fb653f073cc0a4, 0x0506397db2e2556c, 0x62c21dea7ad4c2f7}
	for i, w := range want {
		if got := r.Uint64(); got != w {
			t.Fatalf("word %d: %#x, want %#x", i, got, w)
		}
	}
	r = newRand(42)
	if a, b, c := r.Uint64N(1000), r.Uint64N(1000), r.Uint64N(1000); a != 573 || b != 638 || c != 708 {
		t.Fatalf("Uint64N: %d %d %d", a, b, c)
	}
}

func TestDrngShuffleIsAPermutation(t *testing.T) {
	r := newRand(7)
	s := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	r.Shuffle(len(s), func(i, j int) { s[i], s[j] = s[j], s[i] })
	seen := map[int]bool{}
	for _, v := range s {
		seen[v] = true
	}
	if len(seen) != 10 {
		t.Fatalf("not a permutation: %v", s)
	}
	r2 := newRand(7)
	s2 := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	r2.Shuffle(len(s2), func(i, j int) { s2[i], s2[j] = s2[j], s2[i] })
	for i := range s {
		if s[i] != s2[i] {
			t.Fatal("same seed must shuffle the same way")
		}
	}
}
