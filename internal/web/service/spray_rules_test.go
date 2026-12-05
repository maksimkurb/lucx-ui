// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

func sprayRulesFixture(t *testing.T) (laneId int) {
	t.Helper()
	poolTestDB(t)
	addTestInbound(t, 1)
	pool, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	if err != nil {
		t.Fatal(err)
	}
	l, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "canonical", PoolId: pool.Id, PortStart: 41000, PortEnd: 41999, Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	c := &model.ClientRecord{Email: "a@x", SubID: "sub1"}
	if err := database.GetDB().Create(c).Error; err != nil {
		t.Fatal(err)
	}
	database.GetDB().Create(&model.ClientInbound{ClientId: c.Id, InboundId: 1})
	return l.Id
}

func TestSprayRulesUseTheServersTables(t *testing.T) {
	id := sprayRulesFixture(t)
	b, err := (&SprayRulesService{}).Build(SprayRulesRequest{LaneId: id, Format: "nft", V6: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var l model.InboundLane
	database.GetDB().First(&l, id)
	spec, _ := (&AddressPoolService{}).Resolve(l.PoolId)
	want := addrpool.Derive(spec, laneConfig(&l), lanePlan(&l, spec), l.Epoch).V6
	for _, a := range want.Addrs {
		if !strings.Contains(b.Nft, a.String()) {
			t.Fatalf("client rules miss server address %s", a)
		}
	}
}

func TestSprayRulesForSubId(t *testing.T) {
	id := sprayRulesFixture(t)
	s := &SprayRulesService{}
	b, err := s.ForSubId("sub1", 0, SprayRulesRequest{Format: "openwrt", V6: true})
	if err != nil || b.Nft == "" {
		t.Fatalf("known subscription: %v", err)
	}
	if _, err := s.ForSubId("nope", 0, SprayRulesRequest{Format: "nft", V6: true}); err == nil {
		t.Fatal("unknown subscription must fail")
	}
	if _, err := s.ForSubId("sub1", id+99, SprayRulesRequest{Format: "nft", V6: true}); err == nil {
		t.Fatal("a lane of another inbound must not be served")
	}
}

func TestSprayRulesBuildsTheFetchURLFromTheSubscription(t *testing.T) {
	id := sprayRulesFixture(t)
	b, err := (&SprayRulesService{}).Build(SprayRulesRequest{
		SubId: "sub1", Format: "nft", V6: true, Pick: "packet", IntervalSec: 30, WanDev: "wan", ClientListen: 51821, S4: 2, Host: "panel.example.com",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var refresh string
	for _, f := range b.Files {
		if strings.HasSuffix(f.Path, "refresh.sh") {
			refresh = f.Content
		}
	}
	for _, want := range []string{"/sub1/spray.nft?", "format=nft", "lane=" + strconv.Itoa(id), "listen=51821", "wan=wan", "s4=2", "pick=packet"} {
		if !strings.Contains(refresh, want) {
			t.Fatalf("fetch URL misses %q in\n%s", want, refresh)
		}
	}
	if _, err := (&SprayRulesService{}).Build(SprayRulesRequest{SubId: "nope", Format: "nft", V6: true}, 0); err == nil {
		t.Fatal("an unknown subscription must be refused")
	}
}
