// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"fmt"
	"net/netip"
)

// EgressMetric is above a native RA default (1024), so a native route always wins.
const EgressMetric = 2048

// mainDefault is an IPv6 default route found in the main table.
type mainDefault struct {
	Proto  int
	Metric int
}

// planEgress says whether our default route may be installed; a foreign default is never replaced.
func planEgress(existing []mainDefault) (install bool, note string) {
	for _, r := range existing {
		if r.Proto != RouteProto {
			return false, fmt.Sprintf("an IPv6 default route already exists in the main table (proto %d, metric %d); the tunnel is not used for this server's outgoing IPv6", r.Proto, r.Metric)
		}
	}
	return true, ""
}

// EgressSource picks the source address of the default route: a pool canonical inside
// the tunnel prefixes, else the first prefix address, else the tunnel's inner address.
func EgressSource(canon []netip.Addr, prefixes []netip.Prefix, inner netip.Prefix) netip.Addr {
	for _, a := range canon {
		for _, p := range prefixes {
			if p.Contains(a) {
				return a
			}
		}
	}
	for _, p := range prefixes {
		if p.Addr().Is6() {
			return p.Masked().Addr().Next()
		}
	}
	if inner.IsValid() {
		return inner.Addr()
	}
	return netip.Addr{}
}
