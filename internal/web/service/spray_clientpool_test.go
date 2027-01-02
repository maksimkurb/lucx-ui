// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func addSubClient(t *testing.T, inboundId int, subId string, pool []string) *model.ClientRecord {
	t.Helper()
	rec := &model.ClientRecord{Email: subId + "@example", SubID: subId, Enable: true, ClientPool: pool}
	if err := database.GetDB().Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ClientInbound{ClientId: rec.Id, InboundId: inboundId}).Error; err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestAnnounceClientPoolAcceptsOnlySourceInside(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addSubClient(t, 1, "sub1", nil)
	now := time.Now().Unix()

	doc, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56", "2001:db8:bb::/56"}, "2001:db8:aa::2", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Prefixes) != 1 || doc.Prefixes[0] != "2001:db8:aa::/56" {
		t.Fatalf("only the prefix that holds the source may be accepted: %+v", doc)
	}
	if doc.Origin != "announced" {
		t.Fatalf("origin = %q", doc.Origin)
	}

	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:cc::/56"}, "2001:db8:aa::2", now); err == nil {
		t.Fatal("a prefix that does not contain the source must be refused")
	}
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8::/8"}, "2001:db8:aa::2", now); err == nil {
		t.Fatal("a too wide prefix must be refused")
	}
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "not-an-ip", now); err == nil {
		t.Fatal("a bad source must be refused")
	}
	if _, err := AnnounceClientPool("unknown", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err == nil {
		t.Fatal("an unknown subscription must be refused")
	}
}

func TestAnnounceClientPoolExpires(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addSubClient(t, 1, "sub1", nil)
	now := time.Now().Unix()
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err != nil {
		t.Fatal(err)
	}
	if p := ClientPoolForSub("sub1", now+60); p == nil || p.Origin != "announced" {
		t.Fatalf("a fresh announcement must be effective: %+v", p)
	}
	late := now + int64(ClientPoolTTL/time.Second) + 1
	if p := ClientPoolForSub("sub1", late); p != nil {
		t.Fatalf("an expired announcement must stop applying: %+v", p)
	}
	if pools := ClientPoolsForInbound(1, late); len(pools) != 0 {
		t.Fatalf("the server must stop rewriting replies to an expired pool: %+v", pools)
	}
}

func TestExplicitClientPoolWinsOverAnnouncement(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addSubClient(t, 1, "sub1", []string{"2001:db8:dd::/56"})
	now := time.Now().Unix()
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err != nil {
		t.Fatal(err)
	}
	doc := ClientPoolForSub("sub1", now)
	if doc == nil || doc.Origin != "explicit" || strings.Join(doc.Prefixes, ",") != "2001:db8:dd::/56" {
		t.Fatalf("the explicit pool must win: %+v", doc)
	}
	pools := ClientPoolsForInbound(1, now)
	if len(pools) != 1 || pools[0].Prefixes[0].String() != "2001:db8:dd::/56" {
		t.Fatalf("the server must hold only the explicit pool: %+v", pools)
	}
}

func TestClientPoolsForInboundAddsAnnouncementOfItsClientsOnly(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addTestInbound(t, 2)
	addSubClient(t, 1, "sub1", nil)
	addSubClient(t, 2, "sub2", nil)
	now := time.Now().Unix()
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err != nil {
		t.Fatal(err)
	}
	if _, err := AnnounceClientPool("sub2", []string{"2001:db8:bb::/56"}, "2001:db8:bb::2", now); err != nil {
		t.Fatal(err)
	}
	if got := ClientPoolsForInbound(1, now); len(got) != 1 || got[0].Prefixes[0].String() != "2001:db8:aa::/56" {
		t.Fatalf("inbound 1 must see only its own client pool: %+v", got)
	}
}

func TestOutboundClientPool(t *testing.T) {
	poolTestDB(t)
	pool := staticPool(t, "client")
	o := &model.AwgOutbound{SourcePoolId: pool.Id}
	server := netip.MustParseAddr("2001:db8:5::10")
	route := netip.Addr{}
	prev := routeSourceAddr
	routeSourceAddr = func(netip.Addr, int) netip.Addr { return route }
	t.Cleanup(func() { routeSourceAddr = prev })

	// No route: the tunnel Address is the fallback.
	cp, err := outboundClientPool(o, "spray", nil, true, "fd00::5/128", server, 51820)
	if err != nil {
		t.Fatal(err)
	}
	if cp == nil || cp.Main.String() != "fd00::5" || len(cp.Prefixes) != 1 {
		t.Fatalf("unexpected client pool %+v", cp)
	}
	// The source address towards the server wins over the tunnel Address: the kernel does not
	// deliver a reply folded to the address of the tunnel itself.
	route = netip.MustParseAddr("2001:db8:77::1")
	cp, err = outboundClientPool(o, "spray", nil, true, "10.0.0.2/32, fd00::5/128", server, 51820)
	if err != nil || cp == nil || cp.Main.String() != "2001:db8:77::1" {
		t.Fatalf("replies must fold to the route source address: %+v %v", cp, err)
	}
	// A route source of the other family is ignored.
	route = netip.MustParseAddr("192.0.2.1")
	if cp, err = outboundClientPool(o, "spray", nil, true, "fd00::5/128", server, 51820); err != nil || cp.Main.String() != "fd00::5" {
		t.Fatalf("a route source of the other family must be ignored: %+v %v", cp, err)
	}
	route = netip.Addr{}
	if cp, err := outboundClientPool(o, "canonical", nil, true, "fd00::5/128", server, 51820); err != nil || cp != nil {
		t.Fatalf("a non-spray lane must get no client pool: %+v %v", cp, err)
	}
	if _, err := outboundClientPool(o, "spray", nil, false, "fd00::5/128", netip.MustParseAddr("192.0.2.10"), 51820); err == nil {
		t.Fatal("an explicit pool without a local address of the family must be refused")
	}
}

func TestRouteSourceAddrLoopback(t *testing.T) {
	if got := routeSourceAddr(netip.MustParseAddr("127.0.0.1"), 9); got.String() != "127.0.0.1" {
		t.Fatalf("the source towards loopback is loopback, got %v", got)
	}
	if got := routeSourceAddr(netip.Addr{}, 9); got.IsValid() {
		t.Fatalf("no server, no address: %v", got)
	}
}

func TestLiveConfigNamesTheClientsOfTheLane(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addTestInbound(t, 2)
	addSubClient(t, 1, "sub1", nil)
	addSubClient(t, 1, "sub3", []string{"2001:db8:dd::/56"})
	addSubClient(t, 2, "sub2", nil)
	now := time.Now().Unix()
	for sub, net := range map[string]string{"sub1": "2001:db8:aa::", "sub2": "2001:db8:bb::"} {
		if _, err := AnnounceClientPool(sub, []string{net + "/56"}, net+"2", now); err != nil {
			t.Fatal(err)
		}
	}
	lanes := &InboundLaneService{}
	l, err := lanes.Add(&model.InboundLane{
		InboundId: 1, PoolId: staticPool(t, "live").Id, Lane: "spray", Enable: true,
		PortStart: 24000, PortEnd: 25023, ClientPortStart: 50000, ClientPortEnd: 50063,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := lanes.LiveConfig(l.Id, now)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cfg.Clients {
		var rec model.ClientRecord
		if err := database.GetDB().Where("email = ?", c.Name).First(&rec).Error; err != nil {
			t.Fatalf("client %q is not in the panel: %v", c.Name, err)
		}
		got = append(got, rec.SubID+"="+c.Prefixes[0].String())
	}
	if want := "sub3=2001:db8:dd::/56 sub1=2001:db8:aa::/56"; strings.Join(got, " ") != want {
		t.Fatalf("clients %v, want %s", got, want)
	}
	if cfg.PortStart != 24000 || cfg.PortEnd != 25023 || len(cfg.Prefixes) == 0 {
		t.Fatalf("lane %+v", cfg)
	}
	l.Enable = false
	if _, err := lanes.Update(l); err != nil {
		t.Fatal(err)
	}
	if _, err := lanes.LiveConfig(l.Id, now); err == nil {
		t.Fatal("a lane that is off has no rules and nothing to capture")
	}
}
