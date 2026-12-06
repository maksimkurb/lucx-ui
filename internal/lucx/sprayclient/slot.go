// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sprayclient

import (
	"fmt"
	"hash/fnv"
	"time"
)

const slotDay = 86400

// SlotAt is the index of the path interval running at now. With hi > lo the interval lengths vary between
// lo and hi seconds along a fixed schedule that restarts every UTC day, so a restart of the panel lands in the same slot.
func SlotAt(now time.Time, lo, hi int) int {
	if lo <= 0 {
		return 0
	}
	t := now.Unix()
	if hi <= lo {
		return int(t / int64(lo))
	}
	day := t / slotDay
	cur := day * slotDay
	for i := int64(0); ; i++ {
		h := fnv.New64a()
		_, _ = fmt.Fprintf(h, "%d:%d", day, i)
		cur += int64(lo) + int64(h.Sum64()%uint64(hi-lo+1))
		if t < cur || cur >= (day+1)*slotDay {
			return int(day*(slotDay/5+1) + i)
		}
	}
}
