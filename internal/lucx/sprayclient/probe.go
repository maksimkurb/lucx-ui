// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sprayclient

import (
	"context"
	"net/netip"
	"os/exec"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

// A provider that keeps the server prefix on the link resolves each address with neighbor
// discovery and may leave some fresh addresses unresolved for a minute or more; an interval pick
// that lands on one is a dead path until the next rotation. So when the slot moves on, the next
// candidates are pinged first and a dead one is skipped, and the addresses after the chosen one
// are pinged in the background so the provider resolves them before they are picked.
const (
	probeCandidates = 4
	probeAhead      = 3
)

// prober answers whether addr replies to one ping.
type prober func(addr netip.Addr) bool

// pingProber is nil when the host has no ping: the interval pick then follows the time slot.
func pingProber() prober {
	bin, err := exec.LookPath("ping")
	if err != nil {
		return nil
	}
	return func(a netip.Addr) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		args := []string{"-q", "-c", "1", "-W", "2", a.String()}
		if a.Is6() && !a.Is4In6() {
			args = append([]string{"-6"}, args...)
		}
		return exec.CommandContext(ctx, bin, args...).Run() == nil
	}
}

// rotState follows the interval pick of one entry: raw is the time slot last seen, eff the slot
// whose address is loaded.
type rotState struct {
	raw, eff int
	probing  bool
}

// chooseSlot returns the first of the candidate slots raw.. whose address answers; when none does,
// the current slot if its address answers, else raw (a server that drops ICMP keeps the time slot pick).
func chooseSlot(p spraysnippet.Params, raw, cur int, alive prober) int {
	for i := 0; i < probeCandidates; i++ {
		a, ok := spraysnippet.IntervalAddr(p, raw+i)
		if !ok {
			return raw
		}
		if alive(a) {
			if i > 0 {
				logger.Infof("spray client: interval pick skipped %d unresolved address(es), using %s", i, a)
			}
			return raw + i
		}
	}
	if a, ok := spraysnippet.IntervalAddr(p, cur); ok && alive(a) {
		logger.Infof("spray client: no candidate address answers, keeping %s", a)
		return cur
	}
	return raw
}

// warm pings the addresses after slot so the provider resolves them before they are picked.
func warm(p spraysnippet.Params, slot int, alive prober) {
	for i := 1; i <= probeAhead; i++ {
		if a, ok := spraysnippet.IntervalAddr(p, slot+i); ok {
			go alive(a)
		}
	}
}
