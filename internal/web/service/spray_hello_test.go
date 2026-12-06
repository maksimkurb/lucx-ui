// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/sprayclient"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

// helloNode publishes this panel's pools and lanes as a node would and stores them on a Node row.
func helloNode(t *testing.T) int {
	t.Helper()
	pools, lanes := HelloSpray()
	info := &nodetype.NodeInfo{NodeType: nodetype.TypeLucX, Features: []string{"awg"}, Pools: pools, Lanes: lanes}
	n := &model.Node{Name: fmt.Sprintf("peer-%d", time.Now().UnixNano()), Address: "peer.example.com", Port: 2053, Enable: true, Features: info.ToJSON()}
	if err := database.GetDB().Create(n).Error; err != nil {
		t.Fatal(err)
	}
	return n.Id
}

func TestNodeLaneDerivesTheSameTablesAsTheServer(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool, _ := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8:9::/48"}, {Source: "static", Prefix: "198.51.100.0/28"}}, Canonical6: "2001:db8:9::1", Canonical4: "198.51.100.1"})
	l, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "mirror", PoolId: pool.Id, PortStart: 40000, PortEnd: 40999, ClientPortStart: 20000, ClientPortEnd: 20999, Ports: 6, Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	rl, err := ResolveNodeLane(helloNode(t), func(h nodetype.HelloLane) bool { return h.InboundId == 1 && h.Lane == "mirror" })
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := (&AddressPoolService{}).Resolve(pool.Id)
	want := addrpool.Derive(spec, laneConfig(l), lanePlan(l, spec), l.Epoch)
	got := addrpool.Derive(rl.Spec, laneConfig(rl.Lane), rl.Plan, rl.Lane.Epoch)
	if want.Version != got.Version || fmt.Sprint(want.V6.Addrs) != fmt.Sprint(got.V6.Addrs) || fmt.Sprint(want.V4.S2P) != fmt.Sprint(got.V4.S2P) {
		t.Fatalf("a client must derive the server's tables:\nserver %v\nclient %v", want.V6.Addrs, got.V6.Addrs)
	}
	if _, err := ResolveNodeLane(helloNode(t), func(h nodetype.HelloLane) bool { return h.Lane == "spray" }); err == nil {
		t.Fatal("a lane the node does not publish must not resolve")
	}
}

func TestAwgOutboundAppliesTheNodesLane(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	pool, _ := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8:9::/48"}}, Canonical6: "2001:db8:9::1"})
	if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: 1, Lane: "canonical", PoolId: pool.Id, PortStart: 41000, PortEnd: 41999, Enable: true}); err != nil {
		t.Fatal(err)
	}
	nodeId := helloNode(t)
	prof, err := (&SprayProfileService{}).Add(&model.SprayProfile{Name: "c", NodeId: &nodeId, InboundId: 1, PoolId: pool.Id, Lane: "canonical", Pick: "packet"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(endpoint string) *model.AwgOutbound {
		return &model.AwgOutbound{Id: 3, Enable: true, SprayProfileId: prof.Id, Settings: fmt.Sprintf(`{"endpoint":%q,"s4":0}`, endpoint)}
	}
	e, err := awgSprayEntry(mk("[2001:db8:9::1]:10001"), 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := renderEntry(e)
	if err != nil || !strings.Contains(b, "2001:db8:9::1 udp dport 10001") || !strings.Contains(b, `"lucx canonical output"`) {
		t.Fatalf("rules must match the canonical endpoint: %v\n%s", err, b)
	}
	if _, err := awgSprayEntry(mk("[2001:db8:9::77]:10001"), 0); err == nil {
		t.Fatal("an endpoint that is not the pool's canonical address must be refused")
	}
	if _, err := awgSprayEntry(mk("[2001:db8:9::1]:12345"), 0); err == nil || !strings.Contains(err.Error(), "lane inbound") {
		t.Fatalf("an endpoint port other than the inbound's must be refused, got %v", err)
	}
	database.GetDB().Create(mk("[2001:db8:9::1]:10001"))
	if got := SprayClientEntries(0); len(got) != 1 || got[0].Key != "awgo-3" {
		t.Fatalf("one entry per outbound with a profile: %+v", got)
	}
}

func renderEntry(e sprayclient.Entry) (string, error) {
	e.Params.Format = spraysnippet.FormatNft
	b, err := spraysnippet.Render(e.Params)
	return b.Nft, err
}

func TestAwgOutboundRefusesAnUnknownSprayProfile(t *testing.T) {
	poolTestDB(t)
	o := &model.AwgOutbound{Tag: "awgo-x", Enable: true, SprayProfileId: 99}
	if err := checkOutboundSprayProfile(o); err == nil {
		t.Fatal("an unknown profile must be refused")
	}
	o.SprayProfileId = 0
	if err := checkOutboundSprayProfile(o); err != nil {
		t.Fatal(err)
	}
}

func TestFailedHelloKeepsTheLastKnownPoolsAndLanes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	prev := &nodetype.NodeInfo{
		NodeType: nodetype.TypeLucX, Features: []string{"awg"},
		Pools: []nodetype.HelloPool{{Id: 1, Name: "p"}}, Lanes: []nodetype.HelloLane{{InboundId: 3, Lane: "hop"}},
	}
	n := &model.Node{Port: port, Features: prev.ToJSON()}
	var patch HeartbeatPatch
	patch.PanelVersion = "3.6.0-lucx.1"
	(&NodeService{}).fillNodeCapability(context.Background(), srv.Client(), n, "http", u.Hostname(), &patch)
	got := nodetype.FromJSON(patch.Features)
	if len(got.Pools) != 1 || len(got.Lanes) != 1 {
		t.Fatalf("pools and lanes were lost on a failed hello: %+v", got)
	}
}
