// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package addrpool

import "testing"

func TestValidatePickLane(t *testing.T) {
	cases := []struct {
		lane Lane
		pick Mode
		ok   bool
	}{
		{LaneHop, PickInterval, true},
		{LaneHop, PickSession, true},
		{LaneHop, PickPacket, false},
		{LaneMirror, PickMirror, true},
		{LaneMirror, PickPacket, false},
		{LaneSpray, PickMirror, false},
		{LaneSpray, PickPacket, true},
		{LaneCanonical, PickSession, true},
		{Lane("x"), PickPacket, false},
		{LaneSpray, Mode("x"), false},
	}
	for _, c := range cases {
		err := ValidatePickLane(c.lane, c.pick)
		if (err == nil) != c.ok {
			t.Errorf("%s/%s: ok=%v err=%v", c.lane, c.pick, c.ok, err)
		}
	}
}

func TestNormalizeBan(t *testing.T) {
	if b, err := NormalizeBan(0, true); err != nil || b != 64 {
		t.Fatalf("v6 default: %d %v", b, err)
	}
	if b, err := NormalizeBan(0, false); err != nil || b != 32 {
		t.Fatalf("v4 default: %d %v", b, err)
	}
	for _, c := range []struct {
		bits int
		v6   bool
		ok   bool
	}{
		{60, true, true},
		{1, true, true},
		{128, true, true},
		{0, true, true},
		{129, true, false},
		{-1, true, false},
		{29, false, true},
		{1, false, true},
		{32, false, true},
		{33, false, false},
		{64, false, false},
	} {
		b, err := NormalizeBan(c.bits, c.v6)
		if (err == nil) != c.ok {
			t.Fatalf("NormalizeBan(%d, v6=%v): %d %v, want ok=%v", c.bits, c.v6, b, err, c.ok)
		}
		if c.ok && c.bits != 0 && b != c.bits {
			t.Fatalf("NormalizeBan(%d) = %d", c.bits, b)
		}
	}
}

func TestParsePrefixMasks(t *testing.T) {
	p, err := ParsePrefix(" 2001:db8:1:2::5/48 ")
	if err != nil || p.String() != "2001:db8:1::/48" {
		t.Fatalf("got %v %v", p, err)
	}
}
