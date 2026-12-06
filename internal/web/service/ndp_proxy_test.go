// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"net/netip"
	"strconv"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/sprayclient"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

func TestPoolNdpIfaceIsValidated(t *testing.T) {
	poolTestDB(t)
	_, err := (&AddressPoolService{}).Add(&model.AddressPool{
		Name: "bad", Canonical6: "2001:db8:9::1", NdpProxy: true, NdpIface: "eth0; rm",
		Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8:9::/48"}},
	})
	if err == nil {
		t.Fatal("an interface name with spaces or ';' must be refused")
	}
	p, err := (&AddressPoolService{}).Add(&model.AddressPool{
		Name: "good", Canonical6: "2001:db8:9::1", NdpProxy: true, NdpIface: " eth0 ",
		Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8:9::/48"}},
	})
	if err != nil || p.NdpIface != "eth0" || !p.NdpProxy {
		t.Fatalf("pool %+v %v", p, err)
	}
}

func TestNdpProxyWants(t *testing.T) {
	poolTestDB(t)
	spec := addrpool.Spec{Ban6: 64, Canonical6: netip.MustParseAddr("2001:db8:9::1"), Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:9::/48")}}
	lane := spraynft.LaneTable{Cfg: addrpool.LaneConfig{Lane: addrpool.LaneSpray, PortStart: 42000, PortEnd: 42003}, Plan: addrpool.Sizing{Addrs: 4, Ports: 2}, Epoch: 2}
	tables := []spraynft.Table{
		{InboundID: 1, Listen: 51820, Spec: spec, Lanes: []spraynft.LaneTable{lane}, NdpProxy: true, NdpIface: "eth0"},
		{InboundID: 2, Listen: 51821, Spec: spec, Lanes: []spraynft.LaneTable{lane}},
	}

	// An outbound that sends from a pool with the option.
	pool := staticPool(t, "client")
	pool.NdpProxy = true
	if _, err := (&AddressPoolService{}).Update(pool); err != nil {
		t.Fatal(err)
	}
	o := &model.AwgOutbound{SourcePoolId: pool.Id}
	if err := database.GetDB().Create(o).Error; err != nil {
		t.Fatal(err)
	}
	cp := &spraysnippet.ClientPool{Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:9::/48")}, Main: netip.MustParseAddr("2001:db8:9::1")}
	entries := []sprayclient.Entry{{Key: "awgo-" + strconv.Itoa(o.Id), Params: spraysnippet.Params{Epoch: 3, V6: true, ClientPool: cp}}}

	wants := NdpProxyWants(tables, entries)
	if len(wants) != 2 {
		t.Fatalf("one want for the inbound with the option and one for the outbound, got %d", len(wants))
	}
	if wants[0].Iface != "eth0" || len(wants[0].Addrs) == 0 {
		t.Fatalf("inbound want %+v", wants[0])
	}
	cur := addrpool.ClientPoolAddrs(addrpool.ClientPoolSpec(cp.Prefixes), true, 3)
	have := map[netip.Addr]bool{}
	for _, a := range wants[1].Addrs {
		have[a] = true
	}
	for _, a := range cur {
		if !have[a] {
			t.Fatalf("source address %s of the outbound is missing", a)
		}
	}
}
