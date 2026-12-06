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

func sessionPickJhashOffset(nft string) string {
	i := strings.Index(nft, "jhash @th,")
	if i < 0 {
		return ""
	}
	rest := nft[i+len("jhash @th,"):]
	j := strings.Index(rest, ",")
	return rest[:j]
}

func TestSprayRulesTakeS4FromTheInbound(t *testing.T) {
	id := sprayRulesFixture(t)
	if err := database.GetDB().Model(&model.Inbound{}).Where("id = 1").Update("settings", `{"s4":7}`).Error; err != nil {
		t.Fatal(err)
	}
	s := &SprayRulesService{}
	b, err := s.Build(SprayRulesRequest{LaneId: id, Format: "nft", V6: true, Pick: "session"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sessionPickJhashOffset(b.Nft), strconv.Itoa(64+(4+7)*8); got != want {
		t.Fatalf("offset %q, want %q (S4 of the inbound)", got, want)
	}
	b, err = s.Build(SprayRulesRequest{LaneId: id, Format: "nft", V6: true, Pick: "session", S4: 3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sessionPickJhashOffset(b.Nft), strconv.Itoa(64+(4+3)*8); got != want {
		t.Fatalf("override: offset %q, want %q", got, want)
	}
}

func TestSprayRulesFetchURLOmitsAutoS4(t *testing.T) {
	sprayRulesFixture(t)
	b, err := (&SprayRulesService{}).Build(SprayRulesRequest{SubId: "sub1", Format: "nft", V6: true, Pick: "packet", Host: "p.example.com"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range b.Files {
		if strings.HasSuffix(f.Path, "refresh.sh") && strings.Contains(f.Content, "s4=") {
			t.Fatalf("the refresh URL must follow the inbound S4, got\n%s", f.Content)
		}
	}
}

func TestSprayRulesTakeTheClientListenPortFromTheSubscription(t *testing.T) {
	sprayRulesFixture(t)
	database.GetDB().Model(&model.InboundLane{}).Where("inbound_id = 1").Update("lane", "mirror")
	database.GetDB().Model(&model.InboundLane{}).Where("inbound_id = 1").Updates(map[string]any{"client_port_start": 50000, "client_port_end": 50999})
	database.GetDB().Model(&model.ClientRecord{}).Where("email = ?", "a@x").Update("awg_listen_port", 51777)
	b, err := (&SprayRulesService{}).Build(SprayRulesRequest{SubId: "sub1", Format: "nft", V6: true, Host: "p.example.com"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.Nft, "udp sport 51777") {
		t.Fatalf("rules ignore the client listen port:\n%s", b.Nft)
	}
	for _, f := range b.Files {
		if strings.HasSuffix(f.Path, "refresh.sh") && strings.Contains(f.Content, "listen=") {
			t.Fatalf("the refresh URL must follow the panel, not pin the port:\n%s", f.Content)
		}
	}
	b, err = (&SprayRulesService{}).Build(SprayRulesRequest{SubId: "sub1", Format: "nft", V6: true, ClientListen: 51888, Host: "p.example.com"}, 0)
	if err != nil || !strings.Contains(b.Nft, "udp sport 51888") {
		t.Fatalf("an explicit port overrides: %v", err)
	}
}

func TestSprayRulesOfferTheOneLineInstaller(t *testing.T) {
	id := sprayRulesFixture(t)
	database.GetDB().Model(&model.InboundLane{}).Where("inbound_id = 1").Update("lane", "spray")
	database.GetDB().Model(&model.ClientRecord{}).Where("email = ?", "a@x").Update("awg_listen_port", 51777)
	b, err := (&SprayRulesService{}).Build(SprayRulesRequest{SubId: "sub1", Format: "openwrt", V6: true, Pick: "packet", Host: "p.example.com"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"curl -fsSL '", "/sub1/spray.sh?", "lane=" + strconv.Itoa(id), "| sh"} {
		if !strings.Contains(b.Install, want) {
			t.Fatalf("install command misses %q: %s", want, b.Install)
		}
	}
	if !strings.HasPrefix(b.InstallWget, "wget -qO- '") || !strings.HasSuffix(b.InstallWget, "| sh") {
		t.Fatalf("wget variant: %s", b.InstallWget)
	}
	if strings.Contains(b.Install, "listen=") {
		t.Fatalf("the command must follow the panel port: %s", b.Install)
	}
	sh, err := (&SprayRulesService{}).BuildInstaller(SprayRulesRequest{SubId: "sub1", Format: "nft", V6: true, Pick: "packet", Host: "p.example.com"}, 0)
	if err != nil || !strings.Contains(sh, "PORT='51777'") || !strings.Contains(sh, "spray.nft?") {
		t.Fatalf("installer: %v\n%s", err, sh)
	}
	b, err = (&SprayRulesService{}).Build(SprayRulesRequest{LaneId: id, Format: "nft", V6: true, Pick: "packet", ClientListen: 51000}, 0)
	if err != nil || b.Install != "" {
		t.Fatalf("a request without a subscription has no one-liner: %v %q", err, b.Install)
	}
}
