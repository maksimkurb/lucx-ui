// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/sprayclient"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

// HelloSpray lists the pools and enabled lanes of this panel for the multi-node hello.
func HelloSpray() ([]nodetype.HelloPool, []nodetype.HelloLane) {
	var lanes []*model.InboundLane
	if err := database.GetDB().Where("enable = ?", true).Order("inbound_id, port_start").Find(&lanes).Error; err != nil {
		return nil, nil
	}
	var pools []nodetype.HelloPool
	var out []nodetype.HelloLane
	seen := map[int]bool{}
	for _, l := range lanes {
		var ib model.Inbound
		if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil || !ib.Enable || ib.NodeID != nil {
			continue
		}
		spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
		if err != nil {
			continue
		}
		if !seen[l.PoolId] {
			seen[l.PoolId] = true
			pools = append(pools, helloPool(l.PoolId, spec))
		}
		out = append(out, helloLane(l, &ib, spec))
	}
	return pools, out
}

// helloLane is the hello form of lane l of inbound ib.
func helloLane(l *model.InboundLane, ib *model.Inbound, spec addrpool.Spec) nodetype.HelloLane {
	plan := lanePlan(l, spec)
	return nodetype.HelloLane{
		InboundId: l.InboundId, Port: ib.Port, Lane: l.Lane, PoolId: l.PoolId,
		PortStart: l.PortStart, PortEnd: l.PortEnd, ClientPortStart: l.ClientPortStart, ClientPortEnd: l.ClientPortEnd,
		Addrs: l.Addrs, Ports: l.Ports, ClientPorts: l.ClientPorts, Clients: l.Clients,
		PlanAddrs: plan.Addrs, PlanPorts: plan.Ports, PlanClientPorts: plan.ClientPorts,
		Epoch: l.Epoch, EpochStart: l.EpochStart, EpochPeriod: l.EpochPeriod,
		Digest: addrpool.Digest(spec, laneConfig(l), plan, l.Epoch),
	}
}

func helloPool(id int, spec addrpool.Spec) nodetype.HelloPool {
	p := nodetype.HelloPool{Id: id, Ban6: spec.Ban6, Ban4: spec.Ban4}
	var row model.AddressPool
	if database.GetDB().First(&row, id).Error == nil {
		p.Name = row.Name
	}
	for _, x := range spec.Prefixes {
		p.Prefixes = append(p.Prefixes, x.String())
	}
	if spec.Canonical6.IsValid() {
		p.Canonical6 = spec.Canonical6.String()
	}
	if spec.Canonical4.IsValid() {
		p.Canonical4 = spec.Canonical4.String()
	}
	return p
}

func specFromHello(p nodetype.HelloPool) (addrpool.Spec, error) {
	spec := addrpool.Spec{Ban6: p.Ban6, Ban4: p.Ban4}
	for _, x := range p.Prefixes {
		pp, err := addrpool.ParsePrefix(x)
		if err != nil {
			return spec, err
		}
		spec.Prefixes = append(spec.Prefixes, pp)
	}
	spec.Canonical6, _ = netip.ParseAddr(p.Canonical6)
	spec.Canonical4, _ = netip.ParseAddr(p.Canonical4)
	return spec, nil
}

// RemoteLane is a lane of a node, resolved from the node's hello.
type RemoteLane struct {
	Lane *model.InboundLane
	Spec addrpool.Spec
	Plan addrpool.Sizing
	Port int
}

// remoteLane is the lane a hello or a spray.json carries, as the resolver of a profile returns it.
func remoteLane(spec addrpool.Spec, l nodetype.HelloLane) *RemoteLane {
	return &RemoteLane{
		Spec: spec, Port: l.Port,
		Plan: addrpool.Sizing{Addrs: l.PlanAddrs, Ports: l.PlanPorts, ClientPorts: l.PlanClientPorts},
		Lane: &model.InboundLane{
			InboundId: l.InboundId, Lane: l.Lane, PoolId: l.PoolId, Enable: true, PortStart: l.PortStart, PortEnd: l.PortEnd,
			ClientPortStart: l.ClientPortStart, ClientPortEnd: l.ClientPortEnd,
			Addrs: l.Addrs, Ports: l.Ports, ClientPorts: l.ClientPorts, Clients: l.Clients,
			Epoch: l.Epoch, EpochStart: l.EpochStart, EpochPeriod: l.EpochPeriod,
		},
	}
}

// ResolveNodeLane finds the lane of node nodeId that match accepts, from the pools and lanes its last hello carried.
func ResolveNodeLane(nodeId int, match func(nodetype.HelloLane) bool) (*RemoteLane, error) {
	var n model.Node
	if err := database.GetDB().First(&n, nodeId).Error; err != nil {
		return nil, fmt.Errorf("node %d does not exist", nodeId)
	}
	info := nodetype.FromJSON(n.Features)
	for _, l := range info.Lanes {
		if !match(l) {
			continue
		}
		for _, p := range info.Pools {
			if p.Id != l.PoolId {
				continue
			}
			spec, err := specFromHello(p)
			if err != nil {
				return nil, err
			}
			rl := remoteLane(spec, l)
			if l.Digest != "" {
				if got := addrpool.Digest(rl.Spec, laneConfig(rl.Lane), rl.Plan, l.Epoch); got != l.Digest {
					logger.Warningf("node %d lane %s of inbound %d derives other tables here (digest %s, node %s): the two builds differ, paths may not match", nodeId, l.Lane, l.InboundId, got, l.Digest)
				}
			}
			return rl, nil
		}
	}
	return nil, fmt.Errorf("node %d publishes no matching lane", nodeId)
}

// profileLane resolves the lane a spray profile points at, local or on a node.
func profileLane(p *model.SprayProfile) (*RemoteLane, error) {
	if p.NodeId != nil {
		return ResolveNodeLane(*p.NodeId, func(l nodetype.HelloLane) bool { return l.InboundId == p.InboundId && l.Lane == p.Lane })
	}
	lanes, err := (&InboundLaneService{}).List(p.InboundId)
	if err != nil {
		return nil, err
	}
	for _, l := range lanes {
		if !l.Enable || l.Lane != p.Lane {
			continue
		}
		spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
		if err != nil {
			return nil, err
		}
		var ib model.Inbound
		if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil {
			return nil, err
		}
		return &RemoteLane{Lane: l, Spec: spec, Plan: lanePlan(l, spec), Port: ib.Port}, nil
	}
	return nil, fmt.Errorf("inbound %d has no enabled %s lane", p.InboundId, p.Lane)
}

// SprayClientEntries builds the rules the AWG outbounds of this machine apply themselves.
func SprayClientEntries(now int64) []sprayclient.Entry {
	var outs []*model.AwgOutbound
	if err := database.GetDB().Where("enable = ? AND (spray_profile_id > 0 OR spray_lane_url <> '')", true).Find(&outs).Error; err != nil {
		return nil
	}
	var entries []sprayclient.Entry
	for _, o := range outs {
		e, err := awgSprayEntry(o, now)
		if err != nil {
			if !errors.Is(err, errLaneNotFetched) {
				logger.Warningf("spray: awg outbound %d: %v", o.Id, err)
			}
			continue
		}
		entries = append(entries, e)
	}
	return entries
}

func awgSprayEntry(o *model.AwgOutbound, now int64) (sprayclient.Entry, error) {
	if o.SprayLaneUrl != "" {
		return laneURLEntry(o, now)
	}
	var lp struct {
		ListenPort int `json:"listenPort"`
	}
	if json.Unmarshal([]byte(o.Settings), &lp) == nil && lp.ListenPort > 0 && takenPorts(o.Id)(lp.ListenPort) {
		return sprayclient.Entry{}, fmt.Errorf("listen port %d is also used by an inbound or a lane range: edit the outbound to pick another", lp.ListenPort)
	}
	prof, err := (&SprayProfileService{}).Get(o.SprayProfileId)
	if err != nil {
		return sprayclient.Entry{}, err
	}
	rl, err := profileLane(prof)
	if err != nil {
		return sprayclient.Entry{}, err
	}
	interval := 30
	if v, _, _ := strings.Cut(strings.TrimSpace(prof.IntervalSec), "-"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			interval = n
		}
	}
	return outboundEntry(o, rl, addrpool.Lane(prof.Lane), addrpool.Mode(prof.Pick), interval, -1, lp.ListenPort, nil, now)
}

// outboundEntry checks the endpoint of o against the lane and builds its rules. s4 < 0 and listen 0 take the outbound's own values.
func outboundEntry(o *model.AwgOutbound, rl *RemoteLane, lane addrpool.Lane, pick addrpool.Mode, interval, s4, listen int, docPool *spraydoc.ClientPool, now int64) (sprayclient.Entry, error) {
	var st struct {
		Endpoint   string `json:"endpoint"`
		S4         int    `json:"s4"`
		ListenPort int    `json:"listenPort"`
		Address    string `json:"address"`
	}
	if err := json.Unmarshal([]byte(o.Settings), &st); err != nil {
		return sprayclient.Entry{}, err
	}
	if s4 >= 0 && st.S4 != s4 {
		return sprayclient.Entry{}, fmt.Errorf("S4 %d of this outbound differs from S4 %d of the server inbound: both ends must use the same S4", st.S4, s4)
	}
	if listen > 0 {
		st.ListenPort = listen
	}
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(st.Endpoint))
	if err != nil {
		return sprayclient.Entry{}, fmt.Errorf("endpoint %q: %w", st.Endpoint, err)
	}
	port, _ := strconv.Atoi(portStr)
	if rl.Port != 0 && port != rl.Port {
		return sprayclient.Entry{}, fmt.Errorf("endpoint port %d is not the port %d of the lane inbound", port, rl.Port)
	}
	v6 := rl.Spec.Canonical6.IsValid()
	if a, err := netip.ParseAddr(host); err == nil {
		v6 = a.Is6()
		if a != rl.Spec.Canonical6 && a != rl.Spec.Canonical4 {
			return sprayclient.Entry{}, fmt.Errorf("endpoint %s is not the canonical address of the pool", a)
		}
	}
	server := rl.Spec.Canonical4
	if v6 {
		server = rl.Spec.Canonical6
	}
	cp, err := outboundClientPool(o, lane, docPool, v6, st.Address, server, port)
	if err != nil {
		return sprayclient.Entry{}, err
	}
	return sprayclient.Entry{Key: fmt.Sprintf("awgo-%d", o.Id), Params: spraysnippet.Params{
		Lane: lane, Pick: pick, V6: v6, Spec: rl.Spec, Cfg: laneConfig(rl.Lane), Plan: rl.Plan,
		Epoch:      addrpool.EffectiveEpoch(rl.Lane.Epoch, rl.Lane.EpochStart, rl.Lane.EpochPeriod, now),
		ServerPort: port, ClientListen: st.ListenPort, IntervalSec: interval, S4: st.S4, ClientPool: cp,
	}}, nil
}

// outboundClientPool chooses the pool the outbound sends from: the explicit panel pool wins over
// the one of spray.json. Main is the local address replies are folded to: the source address the
// kernel picks towards the server, so a folded reply reaches the AWG socket like an unsprayed one.
func outboundClientPool(o *model.AwgOutbound, lane addrpool.Lane, docPool *spraydoc.ClientPool, v6 bool, address string, server netip.Addr, port int) (*spraysnippet.ClientPool, error) {
	if lane != addrpool.LaneSpray {
		return nil, nil
	}
	var prefixes []netip.Prefix
	switch {
	case o.SourcePoolId > 0:
		p, err := SourcePoolPrefixes(o.SourcePoolId)
		if err != nil {
			return nil, err
		}
		prefixes = p
	case docPool != nil:
		spec, err := docPool.Spec()
		if err != nil {
			return nil, err
		}
		prefixes = spec.Prefixes
	}
	if len(prefixes) == 0 {
		return nil, nil
	}
	main := routeSourceAddr(server, port)
	if !main.IsValid() || main.Is6() != v6 {
		// The tunnel Address is a last resort: a reply folded to it reaches the socket only when
		// the kernel accepts it there, which it does not for an address of the tunnel itself.
		main = clientMainAddr(address, v6)
	}
	if !main.IsValid() {
		if o.SourcePoolId > 0 {
			return nil, fmt.Errorf("no local %s address routes to the server: a client address pool needs one to fold replies to", map[bool]string{true: "IPv6", false: "IPv4"}[v6])
		}
		// A pool announced for the lane cannot be used without a local address: keep the lane working.
		return nil, nil
	}
	return &spraysnippet.ClientPool{Prefixes: prefixes, Main: main}, nil
}

// LaneTarget is a lane a profile can point an AWG outbound at, local (NodeId nil) or on a node.
type LaneTarget struct {
	NodeId    *int   `json:"nodeId"`
	NodeName  string `json:"nodeName"`
	InboundId int    `json:"inboundId"`
	Port      int    `json:"port"`
	Remark    string `json:"remark"`
	Lane      string `json:"lane"`
	PoolId    int    `json:"poolId"`
	PoolName  string `json:"poolName"`
}

// Targets lists the enabled lanes of this panel and those its nodes published in their hello.
func (s *InboundLaneService) Targets() ([]LaneTarget, error) {
	db := database.GetDB()
	lanes, err := s.List(0)
	if err != nil {
		return nil, err
	}
	poolNames := map[int]string{}
	var pools []model.AddressPool
	if err := db.Find(&pools).Error; err != nil {
		return nil, err
	}
	for _, p := range pools {
		poolNames[p.Id] = p.Name
	}
	out := []LaneTarget{}
	for _, l := range lanes {
		var ib model.Inbound
		if !l.Enable || db.First(&ib, l.InboundId).Error != nil || ib.NodeID != nil {
			continue
		}
		out = append(out, LaneTarget{InboundId: l.InboundId, Port: ib.Port, Remark: ib.Remark, Lane: l.Lane, PoolId: l.PoolId, PoolName: poolNames[l.PoolId]})
	}
	var nodes []model.Node
	if err := db.Order("id").Find(&nodes).Error; err != nil {
		return nil, err
	}
	for _, n := range nodes {
		info := nodetype.FromJSON(n.Features)
		names := map[int]string{}
		for _, p := range info.Pools {
			names[p.Id] = p.Name
		}
		for _, l := range info.Lanes {
			id := n.Id
			out = append(out, LaneTarget{NodeId: &id, NodeName: n.Name, InboundId: l.InboundId, Port: l.Port, Lane: l.Lane, PoolId: l.PoolId, PoolName: names[l.PoolId]})
		}
	}
	return out, nil
}
