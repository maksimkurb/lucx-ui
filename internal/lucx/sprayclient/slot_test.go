package sprayclient

import (
	"testing"
	"time"
)

func TestSlotAtFixedMatchesDivision(t *testing.T) {
	now := time.Unix(1796587000, 0)
	if got, want := SlotAt(now, 54, 0), int(now.Unix()/54); got != want {
		t.Fatalf("fixed interval: got %d, want %d", got, want)
	}
	if got, want := SlotAt(now, 54, 54), int(now.Unix()/54); got != want {
		t.Fatalf("degenerate range: got %d, want %d", got, want)
	}
}

func TestSlotAtRangeStaysInBounds(t *testing.T) {
	start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	prev, runStart := SlotAt(start, 40, 90), 0
	lengths := map[int]bool{}
	for s := 1; s < slotDay; s++ {
		cur := SlotAt(start.Add(time.Duration(s)*time.Second), 40, 90)
		if cur == prev {
			continue
		}
		if cur != prev+1 {
			t.Fatalf("slot jumped from %d to %d at %ds", prev, cur, s)
		}
		if n := s - runStart; runStart > 0 {
			if n < 40 || n > 90 {
				t.Fatalf("interval of %ds outside 40-90", n)
			}
			lengths[n] = true
		}
		prev, runStart = cur, s
	}
	if len(lengths) < 10 {
		t.Fatalf("lengths barely vary: %v", lengths)
	}
}

func TestSlotAtIsStableAcrossCalls(t *testing.T) {
	a := SlotAt(time.Unix(1796587123, 0), 40, 90)
	b := SlotAt(time.Unix(1796587123, 0).Add(0), 40, 90)
	if a != b || a == 0 {
		t.Fatalf("the schedule must be deterministic: %d, %d", a, b)
	}
}
