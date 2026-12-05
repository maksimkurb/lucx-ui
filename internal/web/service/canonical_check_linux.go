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
)

// hostAddrConflict refuses an address that is a current gateway or already belongs to a real interface.
func hostAddrConflict(a netip.Addr) error {
	for _, fam := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		routes, err := netlink.RouteList(nil, fam)
		if err != nil {
			continue
		}
		for _, r := range routes {
			if gw, ok := netip.AddrFromSlice(r.Gw); ok && gw.Unmap() == a {
				return fmt.Errorf("canonical address %s is a next hop of this host (the provider's gateway); choose another address of the prefix", a)
			}
		}
	}
	addrs, err := netlink.AddrList(nil, netlink.FAMILY_ALL)
	if err != nil {
		return nil
	}
	for _, ad := range addrs {
		link, lerr := netlink.LinkByIndex(ad.LinkIndex)
		if lerr != nil || link.Attrs().Name == "lo" || len(link.Attrs().Name) > 4 && link.Attrs().Name[:4] == "lx6t" {
			continue
		}
		if ip, ok := netip.AddrFromSlice(ad.IP); ok && ip.Unmap() == a {
			return fmt.Errorf("canonical address %s is already assigned to interface %s", a, link.Attrs().Name)
		}
	}
	return nil
}
