// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/entity"
)

func poolTestDB(t *testing.T) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
}

func addTestInbound(t *testing.T, id int) {
	t.Helper()
	ib := &model.Inbound{Id: id, Enable: true, Port: 10000 + id, Protocol: model.AWG, Tag: "in-" + strings.Repeat("x", id)}
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatal(err)
	}
}

func TestIpv6TunnelSecretsAreWriteOnly(t *testing.T) {
	poolTestDB(t)
	s := &Ipv6TunnelService{}
	in := &model.Ipv6Tunnel{
		Name: "he", Type: "sit", Enable: true, Remote: "203.0.113.10",
		InnerLocal: "2001:db8:1::2/64", InnerRemote: "2001:db8:1::1",
		Prefixes:  []string{"2001:db8:2::/48"},
		UpdateUrl: "https://dyn.example/update?ip={ip}", UpdateSecret: "tok-123",
	}
	out, err := s.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	if out.UpdateSecret != "" || !out.UpdateSecretSet {
		t.Fatalf("add response leaks the secret: %+v", out)
	}
	list, err := s.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %d", err, len(list))
	}
	if list[0].UpdateSecret != "" || !list[0].UpdateSecretSet {
		t.Fatalf("list leaks the secret: %+v", list[0])
	}
	if got := s.loadSecret(out.Id); got != "tok-123" {
		t.Fatalf("stored secret = %q", got)
	}
	upd := *list[0]
	upd.Name = "he-renamed"
	if _, err := s.Update(&upd); err != nil {
		t.Fatal(err)
	}
	if got := s.loadSecret(out.Id); got != "tok-123" {
		t.Fatalf("an update with an empty secret must keep the stored one, got %q", got)
	}
}

func TestIpv6TunnelValidation(t *testing.T) {
	poolTestDB(t)
	s := &Ipv6TunnelService{}
	cases := []struct {
		name string
		t    model.Ipv6Tunnel
		want string
	}{
		{"sit needs an IPv4 broker", model.Ipv6Tunnel{Name: "a", Type: "sit", Remote: "2001:db8::1"}, "IPv4"},
		{"ip6gre needs an IPv6 broker", model.Ipv6Tunnel{Name: "b", Type: "ip6gre", Remote: "203.0.113.1"}, "IPv6"},
		{"prefix must be IPv6", model.Ipv6Tunnel{Name: "c", Type: "none", Prefixes: []string{"10.0.0.0/8"}}, "IPv6"},
		{"none needs a prefix", model.Ipv6Tunnel{Name: "d", Type: "none"}, "prefix"},
		{"wireguard needs keys", model.Ipv6Tunnel{Name: "e", Type: "wireguard", Remote: "vpn.example:51820", Prefixes: []string{"2001:db8::/48"}}, "key"},
		{"unknown type", model.Ipv6Tunnel{Name: "f", Type: "ipip"}, "type"},
		{"update url must be https", model.Ipv6Tunnel{Name: "g", Type: "sit", Remote: "203.0.113.1", UpdateUrl: "http://x/{ip}"}, "https"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tn := c.t
			_, err := s.Add(&tn)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

func wgTunnel(name string) model.Ipv6Tunnel {
	return model.Ipv6Tunnel{
		Name: name, Type: "wireguard", Remote: "vpn.example:51820", Prefixes: []string{"2001:db8::/48"},
		WgPrivateKey: "priv", WgPeerPublicKey: "peer", WgPresharedKey: "psk-1",
	}
}

func TestIpv6TunnelPresharedKeyIsWriteOnly(t *testing.T) {
	poolTestDB(t)
	s := &Ipv6TunnelService{}
	in := wgTunnel("wg")
	out, err := s.Add(&in)
	if err != nil {
		t.Fatal(err)
	}
	if out.WgPresharedKey != "" || !out.WgPskSet {
		t.Fatalf("add response leaks the preshared key: %+v", out)
	}
	list, _ := s.List()
	if list[0].WgPresharedKey != "" || !list[0].WgPskSet {
		t.Fatalf("list leaks the preshared key: %+v", list[0])
	}
	upd := *list[0]
	upd.Name = "wg-renamed"
	if _, err := s.Update(&upd); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load(out.Id); got.WgPresharedKey != "psk-1" {
		t.Fatalf("an update with an empty preshared key must keep the stored one, got %q", got.WgPresharedKey)
	}
	upd.WgPresharedKey = "psk-2"
	if _, err := s.Update(&upd); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load(out.Id); got.WgPresharedKey != "psk-2" {
		t.Fatalf("a new preshared key must replace the stored one, got %q", got.WgPresharedKey)
	}
}

func TestIpv6TunnelWireguardNumbersAreRangeChecked(t *testing.T) {
	poolTestDB(t)
	s := &Ipv6TunnelService{}
	cases := map[string]func(*model.Ipv6Tunnel){
		"keepalive negative":  func(x *model.Ipv6Tunnel) { x.WgKeepalive = -1 },
		"keepalive too large": func(x *model.Ipv6Tunnel) { x.WgKeepalive = 65536 },
		"port negative":       func(x *model.Ipv6Tunnel) { x.WgListenPort = -1 },
		"port too large":      func(x *model.Ipv6Tunnel) { x.WgListenPort = 65536 },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			tn := wgTunnel("r-" + strings.ReplaceAll(name, " ", "-"))
			mut(&tn)
			_, err := s.Add(&tn)
			if err == nil || !strings.Contains(err.Error(), "0..65535") {
				t.Fatalf("want a 0..65535 range error, got %v", err)
			}
		})
	}
	ok := wgTunnel("edge")
	ok.WgKeepalive, ok.WgListenPort = 0, 65535
	if _, err := s.Add(&ok); err != nil {
		t.Fatalf("keepalive 0 (off) and port 65535 are valid: %v", err)
	}
}

func TestIpv6TunnelInnerRemoteDropsAPastedPrefixLength(t *testing.T) {
	poolTestDB(t)
	s := &Ipv6TunnelService{}
	out, err := s.Add(&model.Ipv6Tunnel{
		Name: "paste", Type: "sit", Remote: "203.0.113.1", Prefixes: []string{"2001:db8:a::/48"},
		InnerLocal: "2001:db8:1::2/64", InnerRemote: "2001:db8:1::1/64",
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.InnerRemote != "2001:db8:1::1" {
		t.Fatalf("inner remote = %q, want the bare address", out.InnerRemote)
	}
}

func TestAddressPoolResolveAndEpochBump(t *testing.T) {
	poolTestDB(t)
	tun, err := (&Ipv6TunnelService{}).Add(&model.Ipv6Tunnel{
		Name: "t", Type: "none", Prefixes: []string{"2001:db8:a::/48"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ps := &AddressPoolService{}
	pool, err := ps.Add(&model.AddressPool{
		Name: "p",
		Items: []model.PoolItem{
			{Source: "tunnel", TunnelId: tun.Id},
			{Source: "static", Prefix: "2001:db8:b::5/56"},
			{Source: "static", Prefix: "198.51.100.0/24"},
		},
		Canonical6: "2001:db8:a::1", Canonical4: "198.51.100.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if pool.Ban6 != 64 || pool.Ban4 != 32 {
		t.Fatalf("defaults: %d %d", pool.Ban6, pool.Ban4)
	}
	spec, err := ps.Resolve(pool.Id)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range spec.Prefixes {
		got = append(got, p.String())
	}
	if strings.Join(got, ",") != "2001:db8:a::/48,2001:db8:b::/56,198.51.100.0/24" {
		t.Fatalf("resolved prefixes: %v", got)
	}
	if spec.Canonical6.String() != "2001:db8:a::1" {
		t.Fatalf("canonical6 default = %v", spec.Canonical6)
	}

	addTestInbound(t, 1)
	ls := &InboundLaneService{}
	lane, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "canonical", PoolId: pool.Id, PortStart: 40000, PortEnd: 40999, Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	before := lane.Epoch
	pool.Ban6 = 56
	if _, err := ps.Update(pool); err != nil {
		t.Fatal(err)
	}
	after, _ := ls.Get(lane.Id)
	if after.Epoch != before+1 {
		t.Fatalf("a pool change must start a new epoch: %d -> %d", before, after.Epoch)
	}
	if _, err := ps.Update(pool); err != nil {
		t.Fatal(err)
	}
	same, _ := ls.Get(lane.Id)
	if same.Epoch != after.Epoch {
		t.Fatal("saving an unchanged pool must not start a new epoch")
	}
}

func TestAddressPoolRejectsBadItems(t *testing.T) {
	poolTestDB(t)
	ps := &AddressPoolService{}
	for name, p := range map[string]model.AddressPool{
		"missing tunnel":         {Name: "a", Items: []model.PoolItem{{Source: "tunnel", TunnelId: 99}}},
		"bad prefix":             {Name: "b", Items: []model.PoolItem{{Source: "static", Prefix: "nope"}}},
		"bad ban":                {Name: "c", Ban6: 129, Canonical6: "2001:db8::5", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}},
		"canonical outside":      {Name: "d", Canonical6: "2001:db9::1", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}},
		"empty":                  {Name: "e"},
		"canonical wrong family": {Name: "f", Canonical4: "2001:db8::1", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}},
	} {
		pp := p
		if _, err := ps.Add(&pp); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestAddressPoolAcceptsAnyBanLength(t *testing.T) {
	poolTestDB(t)
	ps := &AddressPoolService{}
	for i, c := range []struct{ ban6, ban4 int }{{60, 29}, {62, 30}, {127, 31}, {128, 32}, {1, 1}} {
		out, err := ps.Add(&model.AddressPool{
			Name: fmt.Sprintf("ban-%d", i), Ban6: c.ban6, Ban4: c.ban4, Canonical6: "2001:db8::5", Canonical4: "198.51.100.5",
			Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}, {Source: "static", Prefix: "198.51.100.0/24"}},
		})
		if err != nil || out.Ban6 != c.ban6 || out.Ban4 != c.ban4 {
			t.Fatalf("ban /%d and /%d: %+v %v", c.ban6, c.ban4, out, err)
		}
	}
	if _, err := ps.Add(&model.AddressPool{Name: "bad4", Ban4: 33, Canonical6: "2001:db8::5", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}}); err == nil {
		t.Fatal("an IPv4 ban of /33 must be refused")
	}
}

func TestInboundLanePortRules(t *testing.T) {
	poolTestDB(t)
	ps := &AddressPoolService{}
	pool, err := ps.Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		addTestInbound(t, i)
	}
	ls := &InboundLaneService{}
	mk := func(ib int, lane string, a, b int) *model.InboundLane {
		return &model.InboundLane{
			InboundId: ib, Lane: lane, PoolId: pool.Id, PortStart: a, PortEnd: b, Enable: true,
			ClientPortStart: 20000, ClientPortEnd: 29999,
		}
	}
	if _, err := ls.Add(mk(1, "hop", 40000, 40999)); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		lane *model.InboundLane
		want string
	}{
		"other inbound overlaps":     {mk(2, "hop", 40500, 41500), "overlap lane hop of inbound 1"},
		"same inbound overlaps":      {mk(1, "spray", 40999, 41100), "cannot share inbound 1 with lane hop"},
		"reversed range":             {mk(3, "hop", 50000, 49000), "is invalid"},
		"mirror without clients":     {&model.InboundLane{InboundId: 4, Lane: "mirror", PoolId: pool.Id, PortStart: 42000, PortEnd: 42999, Enable: true}, "client source-port range of at least 2"},
		"mirror range overlaps lane": {&model.InboundLane{InboundId: 4, Lane: "mirror", PoolId: pool.Id, PortStart: 20500, PortEnd: 20900, Enable: true, ClientPortStart: 20000, ClientPortEnd: 29999}, "overlaps the server port range"},
		"unknown pool":               {&model.InboundLane{InboundId: 5, Lane: "hop", PoolId: 999, PortStart: 43000, PortEnd: 43010, Enable: true}, "pool 999"},
	} {
		if _, err := ls.Add(c.lane); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error containing %q, got %v", name, c.want, err)
		}
	}
	if _, err := ls.Add(mk(2, "mirror", 41000, 41999)); err != nil {
		t.Fatalf("a disjoint range on another inbound must be accepted: %v", err)
	}
}

func TestSprayProfileRejectsImpossibleCombos(t *testing.T) {
	poolTestDB(t)
	s := &SprayProfileService{}
	if _, err := s.Add(&model.SprayProfile{Name: "a", Lane: "hop", Pick: "packet"}); err == nil || !strings.Contains(err.Error(), "conntrack") {
		t.Fatalf("hop+packet must be rejected, got %v", err)
	}
	if _, err := s.Add(&model.SprayProfile{Name: "b", Lane: "mirror", Pick: "mirror"}); err != nil {
		t.Fatalf("mirror+mirror: %v", err)
	}
}

func TestManagerConfigsPlaceCanonicalOnTheOwningTunnel(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	ts := &Ipv6TunnelService{}
	owning, err := ts.Add(&model.Ipv6Tunnel{Name: "own", Type: "sit", Remote: "203.0.113.1", Enable: true, Prefixes: []string{"2001:db8:a::/48"}, InnerLocal: "2001:db8:1::2/64", InnerRemote: "2001:db8:1::1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Add(&model.Ipv6Tunnel{Name: "off", Type: "none", Prefixes: []string{"2001:db8:c::/48"}, Enable: false}); err != nil {
		t.Fatal(err)
	}
	pool, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{
		{Source: "tunnel", TunnelId: owning.Id}, {Source: "static", Prefix: "198.51.100.0/24"},
	}, Canonical4: "198.51.100.9"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, PortStart: 40000, PortEnd: 40100, Enable: true}); err != nil {
		t.Fatal(err)
	}
	cfgs, local, err := ts.ManagerConfigs()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfgs) != 1 || cfgs[0].ID != owning.Id {
		t.Fatalf("only the enabled tunnel is managed: %+v", cfgs)
	}
	if len(cfgs[0].Canonicals) != 1 || cfgs[0].Canonicals[0].String() != "2001:db8:a::1" {
		t.Fatalf("canonical on tunnel: %v", cfgs[0].Canonicals)
	}
	if len(local) != 1 || local[0].String() != "198.51.100.9" {
		t.Fatalf("the IPv4 canonical belongs on lo: %v", local)
	}
}

func TestNftTablesFollowEnabledLocalLanesAndTheirEpoch(t *testing.T) {
	poolTestDB(t)
	for i := 1; i <= 3; i++ {
		addTestInbound(t, i)
	}
	database.GetDB().Model(&model.Inbound{}).Where("id = ?", 3).Update("enable", false)
	pool, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	if err != nil {
		t.Fatal(err)
	}
	ls := &InboundLaneService{}
	for _, l := range []*model.InboundLane{
		{InboundId: 1, Lane: "hop", PoolId: pool.Id, PortStart: 40000, PortEnd: 40999, Enable: true},
		{InboundId: 1, Lane: "canonical", PoolId: pool.Id, PortStart: 41000, PortEnd: 41999, Enable: true, EpochPeriod: 1200},
		{InboundId: 2, Lane: "spray", PoolId: pool.Id, PortStart: 42000, PortEnd: 42100, Enable: false},
		{InboundId: 3, Lane: "hop", PoolId: pool.Id, PortStart: 43000, PortEnd: 43100, Enable: true},
	} {
		if _, err := ls.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	var canonical model.InboundLane
	database.GetDB().Where("lane = ?", "canonical").First(&canonical)
	tables, err := ls.NftTables(canonical.EpochStart + 1250)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 1 || tables[0].InboundID != 1 || tables[0].Listen != 10001 || len(tables[0].Lanes) != 2 {
		t.Fatalf("only the enabled lanes of enabled local inbounds: %+v", tables)
	}
	for _, lt := range tables[0].Lanes {
		want := 1
		if lt.Cfg.Lane == "canonical" {
			want = 2
		}
		if lt.Epoch != want {
			t.Errorf("lane %s effective epoch %d, want %d", lt.Cfg.Lane, lt.Epoch, want)
		}
	}
}

func TestLaneSprayCannotShareAnInbound(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool, _ := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	ls := &InboundLaneService{}
	if _, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, PortStart: 40000, PortEnd: 40100, Enable: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "spray", PoolId: pool.Id, PortStart: 41000, PortEnd: 41100, Enable: true}); err == nil || !strings.Contains(err.Error(), "sprays every reply") {
		t.Fatalf("got %v", err)
	}
}

func TestHostGroupCarriesAHopSprayProfileOnly(t *testing.T) {
	setupBulkDB(t)
	svc := &HostService{}
	ib := mkInbound(t, 46891, model.VLESS, `{"clients":[]}`)
	pool, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	if err != nil {
		t.Fatal(err)
	}
	ps := &SprayProfileService{}
	hop, _ := ps.Add(&model.SprayProfile{Name: "hop", PoolId: pool.Id, Lane: "hop", Pick: "session"})
	mirror, _ := ps.Add(&model.SprayProfile{Name: "mirror", PoolId: pool.Id, Lane: "mirror", Pick: "mirror"})

	rows, err := svc.AddHostGroup(&entity.HostGroup{InboundIds: []int{ib.Id}, Remark: "pool", Hosts: []string{""}, SprayProfileId: hop.Id})
	if err != nil || len(rows) != 1 || rows[0].SprayProfileId != hop.Id {
		t.Fatalf("hop profile: %v %+v", err, rows)
	}
	groups, _ := svc.GetHosts()
	if groups[0].SprayProfileId != hop.Id {
		t.Fatalf("the group must report its profile: %+v", groups[0])
	}
	if _, err := svc.AddHostGroup(&entity.HostGroup{InboundIds: []int{ib.Id}, Remark: "bad", Hosts: []string{""}, SprayProfileId: mirror.Id}); err == nil || !strings.Contains(err.Error(), "class A") {
		t.Fatalf("a mirror profile cannot serve a host: %v", err)
	}
	if _, err := svc.AddHostGroup(&entity.HostGroup{InboundIds: []int{ib.Id}, Remark: "ghost", Hosts: []string{""}, SprayProfileId: 999}); err == nil {
		t.Fatal("an unknown profile must be rejected")
	}
}

func TestTunnelRefusesHostRoutingTablesAndBareInnerAddress(t *testing.T) {
	poolTestDB(t)
	file := t.TempDir() + "/rt_tables"
	if err := os.WriteFile(file, []byte("255 local\n254 main\n4700 corp # custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := rtTablesFile
	rtTablesFile = file
	defer func() { rtTablesFile = old }()
	base := func() *model.Ipv6Tunnel {
		return &model.Ipv6Tunnel{Name: fmt.Sprintf("t%d", time.Now().UnixNano()), Type: "sit", Remote: "203.0.113.9", Prefixes: []string{"2001:db8:1::/48"}, Enable: true}
	}
	svc := &Ipv6TunnelService{}
	for name, mut := range map[string]func(*model.Ipv6Tunnel){
		"main table":  func(x *model.Ipv6Tunnel) { x.RouteTable = 254 },
		"default":     func(x *model.Ipv6Tunnel) { x.RouteTable = 253 },
		"named table": func(x *model.Ipv6Tunnel) { x.RouteTable = 4700 },
		"priority 0":  func(x *model.Ipv6Tunnel) { x.RouteTable = 4650; x.RulePrio = 40000 },
		"bare inner":  func(x *model.Ipv6Tunnel) { x.InnerLocal = "2001:db8:1::2" },
		"negative":    func(x *model.Ipv6Tunnel) { x.RouteTable = -5 },
	} {
		x := base()
		mut(x)
		if _, err := svc.Add(x); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	if _, err := svc.Add(base()); err != nil {
		t.Fatalf("a default tunnel must still work: %v", err)
	}
}

func TestCanonicalIsNeverGuessedForStaticPrefixes(t *testing.T) {
	poolTestDB(t)
	ps := &AddressPoolService{}
	for name, items := range map[string][]model.PoolItem{
		"static v6": {{Source: "static", Prefix: "2001:db8:1::/48"}},
		"static v4": {{Source: "static", Prefix: "198.51.100.0/29"}},
	} {
		if _, err := ps.Add(&model.AddressPool{Name: name, Items: items}); err == nil || !strings.Contains(err.Error(), "canonical") {
			t.Errorf("%s without a canonical address must be refused naming the canonical address: %v", name, err)
		}
	}
	tun, _ := (&Ipv6TunnelService{}).Add(&model.Ipv6Tunnel{Name: "t", Type: "sit", Remote: "203.0.113.1", InnerLocal: "2001:db8:1::2/64", InnerRemote: "2001:db8:1::1", Prefixes: []string{"2001:db8:a::/48"}})
	p, err := ps.Add(&model.AddressPool{Name: "tp", Items: []model.PoolItem{{Source: "tunnel", TunnelId: tun.Id}}})
	if err != nil {
		t.Fatalf("a tunnel prefix is routed here, so its ::1 is a safe default: %v", err)
	}
	if spec, _ := ps.Resolve(p.Id); spec.Canonical6.String() != "2001:db8:a::1" {
		t.Fatalf("tunnel default: %v", spec.Canonical6)
	}
}

func TestCanonicalRefusesAGatewayOrAUsedAddress(t *testing.T) {
	poolTestDB(t)
	old := addrConflict
	addrConflict = func(a netip.Addr) error {
		if a.String() == "198.51.100.1" {
			return fmt.Errorf("canonical address %s is a next hop of this host", a)
		}
		return nil
	}
	defer func() { addrConflict = old }()
	ps := &AddressPoolService{}
	_, err := ps.Add(&model.AddressPool{Name: "gw", Items: []model.PoolItem{{Source: "static", Prefix: "198.51.100.0/29"}}, Canonical4: "198.51.100.1"})
	if err == nil || !strings.Contains(err.Error(), "next hop") {
		t.Fatalf("a gateway canonical must be refused: %v", err)
	}
	if _, err := ps.Add(&model.AddressPool{Name: "ok", Items: []model.PoolItem{{Source: "static", Prefix: "198.51.100.0/29"}}, Canonical4: "198.51.100.3"}); err != nil {
		t.Fatal(err)
	}
}

func TestInboundLaneIsUniquePerInboundAndLane(t *testing.T) {
	poolTestDB(t)
	db := database.GetDB()
	if err := db.Create(&model.InboundLane{InboundId: 5, Lane: "hop", PoolId: 1, PortStart: 40000, PortEnd: 40100}).Error; err != nil {
		t.Fatal(err)
	}
	err := db.Create(&model.InboundLane{InboundId: 5, Lane: "hop", PoolId: 1, PortStart: 41000, PortEnd: 41100}).Error
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("a second hop lane on the same inbound must hit the unique index, got %v", err)
	}
	if err := db.Create(&model.InboundLane{InboundId: 5, Lane: "mirror", PoolId: 1, PortStart: 42000, PortEnd: 42100}).Error; err != nil {
		t.Fatalf("a different lane on the same inbound must be allowed: %v", err)
	}
}

func TestHopLaneCreatesDefaultHopProfile(t *testing.T) {
	poolTestDB(t)
	pool, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	if err != nil {
		t.Fatal(err)
	}
	addTestInbound(t, 1)
	addTestInbound(t, 2)
	ls, ps := &InboundLaneService{}, &SprayProfileService{}
	if _, err := ls.Add(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40100}); err != nil {
		t.Fatal(err)
	}
	rows, _ := ps.List()
	if len(rows) != 1 || rows[0].Name != "hop" || rows[0].Lane != "hop" || rows[0].Pick != "interval" || rows[0].IntervalSec != "20-40" || rows[0].N != 8 || rows[0].NodeId != nil || rows[0].InboundId != 0 {
		t.Fatalf("default hop profile: %+v", rows)
	}
	if _, err := ls.Add(&model.InboundLane{InboundId: 2, Lane: "hop", PoolId: pool.Id, Enable: true, PortStart: 41000, PortEnd: 41100}); err != nil {
		t.Fatal(err)
	}
	if rows, _ = ps.List(); len(rows) != 1 {
		t.Fatalf("a second hop lane must not add another profile: %d", len(rows))
	}
}

func TestDefaultHopProfileAvoidsTakenName(t *testing.T) {
	poolTestDB(t)
	pool, _ := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	addTestInbound(t, 1)
	ps := &SprayProfileService{}
	if _, err := ps.Add(&model.SprayProfile{Name: "hop", Lane: "mirror", Pick: "mirror"}); err != nil {
		t.Fatal(err)
	}
	if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "hop", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40100}); err != nil {
		t.Fatal(err)
	}
	rows, _ := ps.List()
	if len(rows) != 2 || rows[1].Name != "hop-default" {
		t.Fatalf("expected hop-default, got %+v", rows)
	}
}

func TestMirrorLaneCreatesNoProfile(t *testing.T) {
	poolTestDB(t)
	pool, _ := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	addTestInbound(t, 1)
	if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "mirror", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40100, ClientPortStart: 20000, ClientPortEnd: 20100}); err != nil {
		t.Fatal(err)
	}
	if rows, _ := (&SprayProfileService{}).List(); len(rows) != 0 {
		t.Fatalf("only a hop lane seeds a profile: %+v", rows)
	}
}

func TestLaneTargetsListLocalLanes(t *testing.T) {
	poolTestDB(t)
	pool, _ := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	ib := &model.Inbound{Id: 1, Enable: true, Port: 51820, Protocol: model.AWG, Tag: "in-1", Remark: "awg-main"}
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "mirror", PoolId: pool.Id, Enable: true, PortStart: 40000, PortEnd: 40100, ClientPortStart: 20000, ClientPortEnd: 20100}); err != nil {
		t.Fatal(err)
	}
	got, err := (&InboundLaneService{}).Targets()
	if err != nil || len(got) != 1 {
		t.Fatalf("targets: %v %+v", err, got)
	}
	g := got[0]
	if g.NodeId != nil || g.InboundId != 1 || g.Port != 51820 || g.Remark != "awg-main" || g.Lane != "mirror" || g.PoolId != pool.Id || g.PoolName != "p" {
		t.Fatalf("target: %+v", g)
	}
}

func TestIpv6TunnelDefaultEgressAllowedOnOneTunnelOnly(t *testing.T) {
	poolTestDB(t)
	s := &Ipv6TunnelService{}
	mk := func(name string, on bool) *model.Ipv6Tunnel {
		return &model.Ipv6Tunnel{Name: name, Type: "sit", Remote: "203.0.113.1", Prefixes: []string{"2001:db8:a::/48"}, DefaultEgress: on}
	}
	first, err := s.Add(mk("a", true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(mk("b", true)); err == nil || !strings.Contains(err.Error(), `"a"`) {
		t.Fatalf("a second tunnel with the option must be refused naming the first: %v", err)
	}
	other, err := s.Add(mk("b", false))
	if err != nil {
		t.Fatal(err)
	}
	other.DefaultEgress = true
	if _, err := s.Update(other); err == nil {
		t.Fatal("update must refuse a second tunnel with the option too")
	}
	first.Name = "a2"
	if _, err := s.Update(first); err != nil {
		t.Fatalf("the tunnel that owns the option may be saved again: %v", err)
	}
}

func TestIpv6TunnelDefaultEgressIsClearedForTypeNone(t *testing.T) {
	poolTestDB(t)
	out, err := (&Ipv6TunnelService{}).Add(&model.Ipv6Tunnel{Name: "n", Type: "none", Prefixes: []string{"2001:db8:a::/48"}, DefaultEgress: true})
	if err != nil {
		t.Fatal(err)
	}
	if out.DefaultEgress {
		t.Fatal("type none has no interface, the option must not stick")
	}
}

func TestManagerConfigsEgressSourceChoice(t *testing.T) {
	poolTestDB(t)
	ts := &Ipv6TunnelService{}
	tun, err := ts.Add(&model.Ipv6Tunnel{
		Name: "he", Type: "sit", Remote: "203.0.113.1", Enable: true, DefaultEgress: true,
		Prefixes: []string{"2001:db8:a::/48"}, InnerLocal: "2001:db8:1::2/64", InnerRemote: "2001:db8:1::1",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfgs, _, err := ts.ManagerConfigs()
	if err != nil {
		t.Fatal(err)
	}
	if !cfgs[0].DefaultEgress || cfgs[0].EgressSrc.String() != "2001:db8:a::1" {
		t.Fatalf("without a pool the first prefix address is the source: %+v", cfgs[0])
	}
	if len(cfgs[0].Canonicals) != 1 || cfgs[0].Canonicals[0].String() != "2001:db8:a::1" {
		t.Fatalf("the source must be put on the tunnel: %v", cfgs[0].Canonicals)
	}

	if _, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Canonical6: "2001:db8:a::77", Items: []model.PoolItem{{Source: "tunnel", TunnelId: tun.Id}}}); err != nil {
		t.Fatal(err)
	}
	cfgs, _, _ = ts.ManagerConfigs()
	if cfgs[0].EgressSrc.String() != "2001:db8:a::77" {
		t.Fatalf("the canonical of a pool on the tunnel wins even without a lane: %v", cfgs[0].EgressSrc)
	}
	if len(cfgs[0].Canonicals) != 1 || cfgs[0].Canonicals[0].String() != "2001:db8:a::77" {
		t.Fatalf("canonicals: %v", cfgs[0].Canonicals)
	}
}

func TestManagerConfigsEgressSourceFallsBackToInnerAddress(t *testing.T) {
	poolTestDB(t)
	ts := &Ipv6TunnelService{}
	if _, err := ts.Add(&model.Ipv6Tunnel{
		Name: "wg", Type: "wireguard", Remote: "vpn.example:51820", Enable: true, DefaultEgress: true,
		WgPrivateKey: "k", WgPeerPublicKey: "p", InnerLocal: "2001:db8:1::2/64",
	}); err != nil {
		t.Fatal(err)
	}
	cfgs, _, _ := ts.ManagerConfigs()
	if cfgs[0].EgressSrc.String() != "2001:db8:1::2" || len(cfgs[0].Canonicals) != 0 {
		t.Fatalf("inner address is already on the link: %+v", cfgs[0])
	}
}
