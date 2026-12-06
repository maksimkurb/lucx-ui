// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

//go:build linux

package service

import (
	"fmt"
	"net/netip"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// hostAddrConflict refuses an address that is a next hop of any routing table. An address already
// assigned to an interface is fine: it answers there and is not copied to lo.
func hostAddrConflict(a netip.Addr) error {
	for _, fam := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		routes, err := netlink.RouteListFiltered(fam, &netlink.Route{Table: unix.RT_TABLE_UNSPEC}, netlink.RT_FILTER_TABLE)
		if err != nil {
			continue
		}
		for _, r := range routes {
			if gw, ok := netip.AddrFromSlice(r.Gw); ok && gw.Unmap() == a {
				return fmt.Errorf("canonical address %s is a next hop of this host (the provider's gateway); choose another address of the prefix", a)
			}
		}
	}
	return nil
}
