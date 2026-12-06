// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
)

func staticPool(t *testing.T, name string) *model.AddressPool {
	t.Helper()
	p, err := (&AddressPoolService{}).Add(&model.AddressPool{
		Name: name, Canonical6: "2001:db8:9::1",
		Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8:9::/48"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSprayIntervalBelowFiveSecondsIsRefused(t *testing.T) {
	poolTestDB(t)
	_, err := (&SprayProfileService{}).Add(&model.SprayProfile{Name: "x", Lane: "canonical", Pick: "interval", IntervalSec: "3"})
	if err == nil || !strings.Contains(err.Error(), "5") {
		t.Fatalf("Xray refuses intervals below 5 seconds: %v", err)
	}
	if _, err := (&SprayProfileService{}).Add(&model.SprayProfile{Name: "y", Lane: "canonical", Pick: "interval", IntervalSec: "5-9"}); err != nil {
		t.Fatal(err)
	}
}

func TestProfileUsedByAHostStaysHop(t *testing.T) {
	poolTestDB(t)
	ps := &SprayProfileService{}
	p, err := ps.Add(&model.SprayProfile{Name: "h", Lane: "hop", Pick: "session"})
	if err != nil {
		t.Fatal(err)
	}
	addTestInbound(t, 1)
	database.GetDB().Create(&model.Host{InboundId: 1, Remark: "r", SprayProfileId: p.Id})
	p.Lane, p.Pick = "canonical", "packet"
	if _, err := ps.Update(p); err == nil || !strings.Contains(err.Error(), "host") {
		t.Fatalf("a profile of a host must stay a hop profile: %v", err)
	}
}

func TestLaneEpochPeriodAndMultiEgress(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool := staticPool(t, "p")
	ls := &InboundLaneService{}
	if _, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "canonical", PoolId: pool.Id, PortStart: 41000, PortEnd: 41999, EpochPeriod: 600}); err == nil || !strings.Contains(err.Error(), "1200") {
		t.Fatalf("an epoch period below twice the router refetch interval must be refused: %v", err)
	}
	if _, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "canonical", PoolId: pool.Id, PortStart: 41000, PortEnd: 41999, EpochPeriod: 1200}); err != nil {
		t.Fatal(err)
	}
	tun, _ := (&Ipv6TunnelService{}).Add(&model.Ipv6Tunnel{Name: "t", Type: "none", Prefixes: []string{"2001:db8:a::/48"}})
	multi, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "multi", Canonical6: "2001:db8:a::1", Items: []model.PoolItem{
		{Source: "tunnel", TunnelId: tun.Id}, {Source: "static", Prefix: "2001:db8:9::/48"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	addTestInbound(t, 2)
	for _, lane := range []string{"hop", "mirror", "spray"} {
		l := &model.InboundLane{InboundId: 2, Lane: lane, PoolId: multi.Id, PortStart: 42000, PortEnd: 42100, ClientPortStart: 20000, ClientPortEnd: 20999}
		if _, err := ls.Add(l); err == nil || !strings.Contains(err.Error(), "egress") {
			t.Errorf("lane %s on a pool with two egresses must be refused naming the egress: %v", lane, err)
		}
	}
	if _, err := ls.Add(&model.InboundLane{InboundId: 2, Lane: "canonical", PoolId: multi.Id, PortStart: 42000, PortEnd: 42100}); err != nil {
		t.Fatalf("canonical replies keep the canonical source, so it is fine: %v", err)
	}
}

func TestClientCountChangeStartsANewEpoch(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool := staticPool(t, "p")
	ls := &InboundLaneService{}
	l, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "mirror", PoolId: pool.Id, PortStart: 40000, PortEnd: 40999, ClientPortStart: 20000, ClientPortEnd: 29999, Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ls.NftTables(time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	same, _ := ls.Get(l.Id)
	if same.Epoch != l.Epoch {
		t.Fatal("nothing changed, so the epoch must stay")
	}
	for i := 0; i < 40; i++ {
		c := &model.ClientRecord{Email: fmt.Sprintf("c%d@x", i), SubID: fmt.Sprintf("s%d", i)}
		database.GetDB().Create(c)
		database.GetDB().Create(&model.ClientInbound{ClientId: c.Id, InboundId: 1})
	}
	if _, err := ls.NftTables(time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	after, _ := ls.Get(l.Id)
	if after.Epoch != l.Epoch+1 {
		t.Fatalf("a changed effective plan must start a new epoch (%d -> %d), or clients and server derive different tables", l.Epoch, after.Epoch)
	}
}

func TestSprayRulesRefuseDisabledAndExpiredClients(t *testing.T) {
	_ = sprayRulesFixture(t)
	s := &SprayRulesService{}
	req := SprayRulesRequest{Format: "nft", V6: true, ClientListen: 51821}
	if _, err := s.ForSubId("sub1", 0, req); err != nil {
		t.Fatal(err)
	}
	database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", "sub1").Update("enable", false)
	if _, err := s.ForSubId("sub1", 0, req); err == nil {
		t.Fatal("a disabled client must not get rules")
	}
	database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", "sub1").Updates(map[string]any{"enable": true, "expiry_time": time.Now().Add(-time.Hour).UnixMilli()})
	if _, err := s.ForSubId("sub1", 0, req); err == nil {
		t.Fatal("an expired client must not get rules")
	}
}

func TestOutboundWithProfileGetsFixedListenPort(t *testing.T) {
	poolTestDB(t)
	prof := &model.SprayProfile{Name: "p", Lane: "mirror", Pick: "mirror"}
	if err := database.GetDB().Create(prof).Error; err != nil {
		t.Fatal(err)
	}
	o := &model.AwgOutbound{Tag: "awgo-x", Enable: true, SprayProfileId: prof.Id, Settings: `{"endpoint":"[2001:db8::1]:51820"}`}
	if err := checkOutboundSprayProfile(o); err != nil {
		t.Fatal(err)
	}
	var st struct {
		ListenPort int `json:"listenPort"`
	}
	if err := json.Unmarshal([]byte(o.Settings), &st); err != nil || st.ListenPort < 1024 {
		t.Fatalf("want a fixed port, got %d (%v) in %s", st.ListenPort, err, o.Settings)
	}
	first := st.ListenPort
	if err := checkOutboundSprayProfile(o); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(o.Settings), &st)
	if st.ListenPort != first {
		t.Fatal("an existing port must be kept")
	}
}

func TestHostPlansListHopLanesOfLocalInbounds(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool := staticPool(t, "hp")
	if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40999}); err != nil {
		t.Fatal(err)
	}
	// The hop lane already seeded the default "hop" profile: replace it with a fixed one.
	if err := (&SprayProfileService{}).Del(1); err != nil {
		t.Fatal(err)
	}
	prof, err := (&SprayProfileService{}).Add(&model.SprayProfile{Name: "h", Lane: "hop", Pick: "session", N: 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&SprayProfileService{}).Add(&model.SprayProfile{Name: "c", Lane: "canonical", Pick: "session"}); err != nil {
		t.Fatal(err)
	}
	plans, err := (&SprayProfileService{}).HostPlans()
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].ProfileId != prof.Id || plans[0].InboundId != 1 || plans[0].PortStart != 40000 || plans[0].N != 4 {
		t.Fatalf("unexpected plans %+v", plans)
	}
	if len(plans[0].Prefixes) != 1 || plans[0].Prefixes[0] != "2001:db8:9::/48" || plans[0].Canonical6 != "2001:db8:9::1" {
		t.Fatalf("pool not resolved: %+v", plans[0])
	}
}

func TestLaneStatsShowStateCountersAndConntrackEstimate(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool := staticPool(t, "st")
	l, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40999, Clients: 50})
	if err != nil {
		t.Fatal(err)
	}
	counters := func(int) (map[string]spraynft.Counter, bool) {
		return map[string]spraynft.Counter{"hop": {Packets: 12, Bytes: 3400}}, true
	}
	st, err := (&InboundLaneService{}).Stats(nil, counters, nil, time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	got := st[l.Id]
	if got.State != "up" || got.Packets != 12 || got.Bytes != 3400 || got.Epoch < 1 || got.ConntrackEstimate != 200 {
		t.Fatalf("stat: %+v", got)
	}
	st, _ = (&InboundLaneService{}).Stats(map[int]string{1: "boom"}, counters, nil, time.Now().Unix())
	if st[l.Id].State != "error" || st[l.Id].Error != "boom" {
		t.Fatalf("error not shown: %+v", st[l.Id])
	}
	none := func(int) (map[string]spraynft.Counter, bool) { return nil, false }
	st, _ = (&InboundLaneService{}).Stats(nil, none, nil, time.Now().Unix())
	if st[l.Id].State != "off" {
		t.Fatalf("a lane with no loaded table is off, got %+v", st[l.Id])
	}
}

func TestPrevEpochIsTheConfigBeforeTheChange(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool := staticPool(t, "pe")
	ls := &InboundLaneService{}
	l, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "mirror", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40999, ClientPortStart: 20000, ClientPortEnd: 29999})
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := (&AddressPoolService{}).Resolve(pool.Id)
	oldPlan := lanePlan(l, spec)
	oldCfg := laneConfig(l)
	l.Ports = 50
	if _, err := ls.Update(l); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	tabs, err := ls.NftTables(now)
	if err != nil || len(tabs) != 1 {
		t.Fatalf("tables: %v %d", err, len(tabs))
	}
	lt := tabs[0].Lanes[0]
	if lt.Epoch != 2 || lt.Prev == nil || lt.Prev.Epoch != 1 {
		t.Fatalf("want epoch 2 with a stored epoch 1, got %d %+v", lt.Epoch, lt.Prev)
	}
	if lt.Prev.Plan != oldPlan || lt.Prev.Cfg != oldCfg {
		t.Fatalf("prev must carry the old plan and config: %+v vs %+v", lt.Prev, oldPlan)
	}
}

func TestClientChurnDoesNotStartAnEpoch(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool := staticPool(t, "ch")
	ls := &InboundLaneService{}
	l, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40999})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		c := &model.ClientRecord{Email: fmt.Sprintf("c%d@x", i), SubID: fmt.Sprintf("s%d", i)}
		database.GetDB().Create(c)
		database.GetDB().Create(&model.ClientInbound{ClientId: c.Id, InboundId: 1})
		if _, err := ls.NftTables(time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := ls.Get(l.Id)
	if got.Epoch != 1 {
		t.Fatalf("five sign-ups started epoch %d", got.Epoch)
	}
}

func TestAutoListenPortAvoidsLanesAndInbounds(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool := staticPool(t, "lp")
	// A lane covers all of 20000-31990 and the inbound listens on 31995.
	if err := database.GetDB().Create(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, PortStart: 20000, PortEnd: 31990, Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	database.GetDB().Model(&model.Inbound{}).Where("id = 1").Update("port", 31995)
	prof, _ := (&SprayProfileService{}).Add(&model.SprayProfile{Name: "lp", Lane: "mirror", Pick: "mirror"})
	o := &model.AwgOutbound{Tag: "awgo-p", Enable: true, SprayProfileId: prof.Id, Settings: `{}`}
	if err := checkOutboundSprayProfile(o); err != nil {
		t.Fatal(err)
	}
	var st struct {
		ListenPort int `json:"listenPort"`
	}
	_ = json.Unmarshal([]byte(o.Settings), &st)
	if st.ListenPort < 31991 || st.ListenPort > 31999 || st.ListenPort == 31995 {
		t.Fatalf("port %d collides with a lane or an inbound", st.ListenPort)
	}
	o2 := &model.AwgOutbound{Id: 9, Tag: "awgo-q", Enable: true, SprayProfileId: prof.Id, Settings: `{"endpoint":"[2001:db8::1]:10001","listenPort":31995}`}
	if _, err := awgSprayEntry(o2, 0); err == nil || !strings.Contains(err.Error(), "listen port") {
		t.Fatalf("a configured port that collides must be refused, got %v", err)
	}
}

func TestNoneTunnelPoolNeedsAnExplicitCanonical(t *testing.T) {
	poolTestDB(t)
	ts := &Ipv6TunnelService{}
	none, err := ts.Add(&model.Ipv6Tunnel{Name: "native", Type: "none", Enable: true, Prefixes: []string{"2001:db8:a::/48"}})
	if err != nil {
		t.Fatal(err)
	}
	sit, err := ts.Add(&model.Ipv6Tunnel{Name: "he", Type: "sit", Remote: "203.0.113.1", Enable: true, Prefixes: []string{"2001:db8:b::/48"}, InnerLocal: "2001:db8:1::2/64", InnerRemote: "2001:db8:1::1"})
	if err != nil {
		t.Fatal(err)
	}
	ps := &AddressPoolService{}
	if _, err := ps.Add(&model.AddressPool{Name: "n", Items: []model.PoolItem{{Source: "tunnel", TunnelId: none.Id}}}); err == nil || !strings.Contains(err.Error(), "canonical") {
		t.Fatalf("a native prefix may hold the gateway: want a canonical error, got %v", err)
	}
	if _, err := ps.Add(&model.AddressPool{Name: "s", Items: []model.PoolItem{{Source: "tunnel", TunnelId: sit.Id}}}); err != nil {
		t.Fatalf("a routed tunnel prefix defaults safely: %v", err)
	}
}

func TestPoolUpdateCannotAddAnEgressUnderALane(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	ts := &Ipv6TunnelService{}
	mk := func(name, pfx, in string) *model.Ipv6Tunnel {
		tn, err := ts.Add(&model.Ipv6Tunnel{Name: name, Type: "sit", Remote: "203.0.113.1", Enable: true, Prefixes: []string{pfx}, InnerLocal: in + "2/64", InnerRemote: in + "1"})
		if err != nil {
			t.Fatal(err)
		}
		return tn
	}
	a, b := mk("a", "2001:db8:a::/48", "2001:db8:1::"), mk("b", "2001:db8:b::/48", "2001:db8:2::")
	ps := &AddressPoolService{}
	pool, err := ps.Add(&model.AddressPool{Name: "one", Items: []model.PoolItem{{Source: "tunnel", TunnelId: a.Id}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "mirror", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40999, ClientPortStart: 20000, ClientPortEnd: 29999}); err != nil {
		t.Fatal(err)
	}
	pool.Items = append(pool.Items, model.PoolItem{Source: "tunnel", TunnelId: b.Id})
	if _, err := ps.Update(pool); err == nil || !strings.Contains(err.Error(), "egresses") {
		t.Fatalf("a second tunnel under a mirror lane must be refused, got %v", err)
	}
}
