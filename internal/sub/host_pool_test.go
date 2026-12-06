// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

const kcpStream = `{"network":"kcp","security":"none","kcpSettings":{}}`

// seedPoolHost wires a pool with an IPv6 and an IPv4 prefix, a hop lane on the inbound
// and a profile, then attaches the profile to a host of the inbound.
func seedPoolHost(t *testing.T, ib *model.Inbound, pick, interval string) *model.Host {
	t.Helper()
	pool, err := (&service.AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{
		{Source: "static", Prefix: "2001:db8:5::/48"}, {Source: "static", Prefix: "198.51.100.0/24"},
	}, Canonical6: "2001:db8:5::1", Canonical4: "198.51.100.1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&service.InboundLaneService{}).Add(&model.InboundLane{InboundId: ib.Id, Lane: "hop", PoolId: pool.Id, PortStart: 40000, PortEnd: 40999, Enable: true}); err != nil {
		t.Fatal(err)
	}
	prof, err := (&service.SprayProfileService{}).Add(&model.SprayProfile{Name: "test-hop", PoolId: pool.Id, Lane: "hop", Pick: pick, IntervalSec: interval, N: 3})
	if err != nil {
		t.Fatal(err)
	}
	return seedHost(t, &model.Host{InboundId: ib.Id, SortOrder: 1, Remark: "pool", SprayProfileId: prof.Id})
}

func linksOf(t *testing.T, requestHost string) []string {
	t.Helper()
	links, _, _, _, err := NewSubService("").GetSubs("s1", requestHost)
	if err != nil {
		t.Fatalf("GetSubs: %v", err)
	}
	return strings.Split(strings.Join(links, "\n"), "\n")
}

func linkAddr(t *testing.T, link string) (netip.Addr, int) {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	a, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]"))
	if err != nil {
		t.Fatalf("link host %q: %v", u.Hostname(), err)
	}
	port, _ := netip.ParseAddrPort("[::]:" + u.Port())
	return a, int(port.Port())
}

func TestPoolHostGivesIPv6FirstThenIPv4AndHopsOverTheLanePorts(t *testing.T) {
	seedSubDB(t)
	ib := seedSubInbound(t, "s1", "udp", 4440, 1, kcpStream)
	seedPoolHost(t, ib, "session", "")
	links := linksOf(t, "req.example.com")
	if len(links) != 5 {
		t.Fatalf("3 IPv6 plus 2 IPv4 fallback links, got %d: %v", len(links), links)
	}
	for i, l := range links {
		a, port := linkAddr(t, l)
		wantV6 := i < 3
		if a.Is6() != wantV6 {
			t.Fatalf("link %d must be IPv%d: %s", i, map[bool]int{true: 6, false: 4}[wantV6], l)
		}
		if port < 40000 || port > 40999 {
			t.Fatalf("link %d connects to port %d outside the lane", i, port)
		}
		u, _ := url.Parse(l)
		var fm struct {
			UDP []struct {
				Type     string `json:"type"`
				Settings struct {
					Mode        string   `json:"mode"`
					RemoteIPs   []string `json:"remoteIPs"`
					RemotePorts string   `json:"remotePorts"`
				} `json:"settings"`
			} `json:"udp"`
		}
		if err := json.Unmarshal([]byte(u.Query().Get("fm")), &fm); err != nil || len(fm.UDP) != 1 {
			t.Fatalf("link %d carries no finalmask: %s", i, l)
		}
		hop := fm.UDP[0]
		if hop.Type != "udphop" || hop.Settings.Mode != "perconnremote" || hop.Settings.RemotePorts != "40000-40999" || len(hop.Settings.RemoteIPs) == 0 {
			t.Fatalf("udphop mask: %+v", hop)
		}
		for _, r := range hop.Settings.RemoteIPs {
			p, err := netip.ParsePrefix(r)
			if err != nil {
				t.Fatalf("remote IP %q: %v", r, err)
			}
			if in := netip.MustParsePrefix("2001:db8:5::/48").Contains(p.Addr()) || netip.MustParsePrefix("198.51.100.0/24").Contains(p.Addr()); !in {
				t.Fatalf("remote IP %q is outside the pool", r)
			}
		}
	}
}

func TestPoolHostIntervalProfileUsesIntervalRemote(t *testing.T) {
	seedSubDB(t)
	ib := seedSubInbound(t, "s1", "udp", 4440, 1, kcpStream)
	seedPoolHost(t, ib, "interval", "30-60")
	u, _ := url.Parse(linksOf(t, "req.example.com")[0])
	fm := u.Query().Get("fm")
	if !strings.Contains(fm, `"mode":"intervalremote"`) || !strings.Contains(fm, `"interval":"30-60"`) {
		t.Fatalf("fm = %s", fm)
	}
}

func TestPoolHostOnATCPTransportOnlyRotatesAddresses(t *testing.T) {
	seedSubDB(t)
	ib := seedSubInbound(t, "s1", "tcp", 4441, 1, wsTLSStream)
	seedPoolHost(t, ib, "session", "")
	for _, l := range linksOf(t, "req.example.com") {
		if strings.Contains(l, "udphop") || strings.Contains(l, "fm=") {
			t.Fatalf("a TCP transport must not get a udphop mask: %s", l)
		}
		if _, port := linkAddr(t, l); port < 40000 || port > 40999 {
			t.Fatalf("port %d outside the lane", port)
		}
	}
}

func TestPoolHostPutsIPv4FirstForAnIPv4Requester(t *testing.T) {
	seedSubDB(t)
	ib := seedSubInbound(t, "s1", "udp", 4440, 1, kcpStream)
	seedPoolHost(t, ib, "session", "")
	svc := NewSubService("").ForRequest("req.example.com")
	svc.poolV4First = true
	links, _, _, _, err := svc.getSubs("s1")
	if err != nil {
		t.Fatal(err)
	}
	first, _ := linkAddr(t, strings.Split(strings.Join(links, "\n"), "\n")[0])
	if !first.Is4() {
		t.Fatalf("an IPv4 requester gets IPv4 first, got %s", first)
	}
}

func TestPoolHostFallsBackToTheHostAddressWithoutAnEnabledLane(t *testing.T) {
	seedSubDB(t)
	ib := seedSubInbound(t, "s1", "udp", 4440, 1, kcpStream)
	h := seedPoolHost(t, ib, "session", "")
	database.GetDB().Model(&model.InboundLane{}).Where("inbound_id = ?", ib.Id).Update("enable", false)
	database.GetDB().Model(h).Updates(map[string]any{"address": "plain.example.com", "port": 4443})
	links := linksOf(t, "req.example.com")
	if len(links) != 1 || !strings.Contains(links[0], "plain.example.com:4443") || strings.Contains(links[0], "udphop") {
		t.Fatalf("got %v", links)
	}
}

func TestSetRequesterOrdersByTheRequestingFamily(t *testing.T) {
	for addr, wantV4 := range map[string]bool{"203.0.113.9:1234": true, "[2001:db8::7]:1234": false, "[::ffff:203.0.113.9]:1234": true, "garbage": false} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/sub/x", nil)
		c.Request.RemoteAddr = addr
		s := &SubService{}
		s.setRequester(c)
		if s.poolV4First != wantV4 {
			t.Errorf("%s: poolV4First=%v, want %v", addr, s.poolV4First, wantV4)
		}
	}
}

// AWG share links and .conf files are built from these endpoints, so an AWG inbound gets one
// IPv6 and one IPv4 variant per pool address, each on its own lane port and with no finalmask.
func TestPoolHostEndpointsOfAnAwgInboundAreFamilyVariantsWithoutFinalMask(t *testing.T) {
	seedSubDB(t)
	ib := &model.Inbound{UserId: 1, Tag: "awg", Enable: true, Listen: "203.0.113.5", Port: 51820, Protocol: model.AWG, Settings: `{}`, StreamSettings: `{}`}
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	seedPoolHost(t, ib, "session", "")
	s := NewSubService("").ForRequest("req.example.com")
	eps, closed := s.hostEndpoints(ib, "raw")
	if closed || len(eps) != 5 {
		t.Fatalf("closed=%v endpoints=%d", closed, len(eps))
	}
	for i, ep := range eps {
		a, err := netip.ParseAddr(ep["dest"].(string))
		if err != nil || a.Is6() != (i < 3) {
			t.Fatalf("endpoint %d: %v %v", i, ep["dest"], err)
		}
		if port := int(ep["port"].(float64)); port < 40000 || port > 40999 {
			t.Fatalf("endpoint %d port %d", i, port)
		}
		if _, has := ep["finalMask"]; has {
			t.Fatalf("endpoint %d must carry no finalmask: %v", i, ep["finalMask"])
		}
	}
}

func TestPoolHostOnANodeInboundUsesTheNodesPool(t *testing.T) {
	seedSubDB(t)
	ib := seedSubInbound(t, "s1", "udp", 4440, 1, kcpStream)
	info := &nodetype.NodeInfo{
		NodeType: nodetype.TypeLucX, Features: []string{"awg"},
		Pools: []nodetype.HelloPool{{Id: 9, Name: "n", Prefixes: []string{"2001:db8:77::/48"}, Ban6: 64, Ban4: 32, Canonical6: "2001:db8:77::1"}},
		Lanes: []nodetype.HelloLane{{InboundId: 5, Port: 4440, Lane: "hop", PoolId: 9, PortStart: 45000, PortEnd: 45099, PlanAddrs: 8, PlanPorts: 8, Epoch: 1}},
	}
	node := &model.Node{Name: "n1", Address: "node.example.com", Port: 2053, Enable: true, Features: info.ToJSON()}
	if err := database.GetDB().Create(node).Error; err != nil {
		t.Fatal(err)
	}
	database.GetDB().Model(&model.Inbound{}).Where("id = ?", ib.Id).Update("node_id", node.Id)
	prof, err := (&service.SprayProfileService{}).Add(&model.SprayProfile{Name: "test-hop", Lane: "hop", Pick: "session", N: 3})
	if err != nil {
		t.Fatal(err)
	}
	seedHost(t, &model.Host{InboundId: ib.Id, SortOrder: 1, Remark: "pool", SprayProfileId: prof.Id})
	links := linksOf(t, "req.example.com")
	if len(links) != 3 {
		t.Fatalf("3 IPv6 entries from the node's v6-only pool, got %d: %v", len(links), links)
	}
	pfx := netip.MustParsePrefix("2001:db8:77::/48")
	for _, l := range links {
		a, port := linkAddr(t, l)
		if !pfx.Contains(a) || port < 45000 || port > 45099 {
			t.Fatalf("entry %s must sit in the node pool and lane: %s %d", l, a, port)
		}
	}
}

func TestTwoHostsOnOneInboundGiveNamedVariants(t *testing.T) {
	seedSubDB(t)
	ib := seedSubInbound(t, "s1", "udp", 4440, 1, kcpStream)
	first := seedPoolHost(t, ib, "session", "")
	prof, err := (&service.SprayProfileService{}).Add(&model.SprayProfile{Name: "iv", PoolId: 1, Lane: "hop", Pick: "interval", IntervalSec: "30-60", N: 2})
	if err != nil {
		t.Fatal(err)
	}
	seedHost(t, &model.Host{InboundId: ib.Id, SortOrder: 2, Remark: "pool interval", SprayProfileId: prof.Id})
	first.Remark = "pool session"
	if err := database.GetDB().Save(first).Error; err != nil {
		t.Fatal(err)
	}
	var sess, iv int
	for _, l := range linksOf(t, "req.example.com") {
		u, _ := url.Parse(l)
		switch {
		case strings.Contains(u.Fragment, "pool session"):
			sess++
		case strings.Contains(u.Fragment, "pool interval"):
			iv++
			if !strings.Contains(u.Query().Get("fm"), "intervalremote") {
				t.Fatalf("interval variant without an interval mask: %s", l)
			}
		}
	}
	if sess != 5 || iv != 4 {
		t.Fatalf("want 5 session and 4 interval entries, got %d and %d", sess, iv)
	}
}
