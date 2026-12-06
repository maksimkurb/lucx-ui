// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"net/netip"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/ndproxy"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/sprayclient"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
)

// NdpProxyWants lists the proxy neighbor entries the pools with NdpProxy need: the addresses the
// inbound lanes put on the wire, and the source addresses of AWG outbounds that send from such a pool.
func NdpProxyWants(tables []spraynft.Table, entries []sprayclient.Entry) []ndproxy.Want {
	var wants []ndproxy.Want
	for _, t := range tables {
		if !t.NdpProxy {
			continue
		}
		wants = append(wants, ndproxy.Want{Iface: t.NdpIface, Prefixes: t.Spec.Family(true).Prefixes, Addrs: spraynft.WireAddrs6(t)})
	}
	for _, e := range entries {
		id, ok := strings.CutPrefix(e.Key, "awgo-")
		if !ok || e.Params.ClientPool == nil {
			continue
		}
		oid, err := strconv.Atoi(id)
		if err != nil {
			continue
		}
		var o model.AwgOutbound
		if database.GetDB().Select("id", "source_pool_id").First(&o, oid).Error != nil || o.SourcePoolId <= 0 {
			continue
		}
		var pool model.AddressPool
		if database.GetDB().First(&pool, o.SourcePoolId).Error != nil || !pool.NdpProxy {
			continue
		}
		if w, ok := outboundNdpWant(e, pool.NdpIface); ok {
			wants = append(wants, w)
		}
	}
	return wants
}

// outboundNdpWant is the source addresses of one AWG outbound in the current and the previous epoch.
func outboundNdpWant(e sprayclient.Entry, iface string) (ndproxy.Want, bool) {
	spec := addrpool.ClientPoolSpec(e.Params.ClientPool.Prefixes)
	prefixes := spec.Family(true).Prefixes
	if len(prefixes) == 0 {
		return ndproxy.Want{}, false
	}
	var addrs []netip.Addr
	for _, ep := range []int{e.Params.Epoch, e.Params.Epoch - 1} {
		if ep >= 0 {
			addrs = append(addrs, addrpool.ClientPoolAddrs(spec, true, ep)...)
		}
	}
	return ndproxy.Want{Iface: iface, Prefixes: prefixes, Addrs: addrs}, true
}
