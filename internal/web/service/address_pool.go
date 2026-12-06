// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
)

// addrConflict refuses a canonical address that is a gateway or already in use; tests replace it.
var addrConflict = hostAddrConflict

// AddressPoolService is CRUD for address pools; a change starts a new epoch on the lanes using it.
type AddressPoolService struct{}

// ndpIfaceRe is a Linux interface name.
var ndpIfaceRe = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,15}$`)

func validatePool(p *model.AddressPool) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return fmt.Errorf("pool name is required")
	}
	if len(p.Items) == 0 {
		return fmt.Errorf("a pool needs at least one item")
	}
	for i, it := range p.Items {
		switch it.Source {
		case addrpool.SourceStatic:
			pp, err := addrpool.ParsePrefix(it.Prefix)
			if err != nil {
				return err
			}
			p.Items[i].Prefix = pp.String()
			p.Items[i].TunnelId = 0
		case addrpool.SourceTunnel:
			var n int64
			database.GetDB().Model(&model.Ipv6Tunnel{}).Where("id = ?", it.TunnelId).Count(&n)
			if n == 0 {
				return fmt.Errorf("pool item %d: tunnel %d does not exist", i+1, it.TunnelId)
			}
			p.Items[i].Prefix = ""
		default:
			return fmt.Errorf("pool item %d: unknown source %q", i+1, it.Source)
		}
	}
	p.NdpIface = strings.TrimSpace(p.NdpIface)
	if p.NdpIface != "" && !ndpIfaceRe.MatchString(p.NdpIface) {
		return fmt.Errorf("interface name %q is invalid", p.NdpIface)
	}
	var err error
	if p.Ban6, err = addrpool.NormalizeBan(p.Ban6, true); err != nil {
		return err
	}
	if p.Ban4, err = addrpool.NormalizeBan(p.Ban4, false); err != nil {
		return err
	}
	spec, err := resolveItems(p)
	if err != nil {
		return err
	}
	static := explicitCanonicalFamilies(p)
	for _, c := range []struct {
		val string
		v6  bool
	}{{p.Canonical6, true}, {p.Canonical4, false}} {
		if c.val == "" {
			if static[c.v6] {
				return fmt.Errorf("set the canonical %s address: a guessed one may be your provider's gateway. Use an address routed to this server, not the gateway", map[bool]string{true: "IPv6", false: "IPv4"}[c.v6])
			}
			continue
		}
		a, perr := netip.ParseAddr(strings.TrimSpace(c.val))
		if perr != nil || a.Is6() != c.v6 {
			return fmt.Errorf("canonical address %q is not a valid %s address", c.val, map[bool]string{true: "IPv6", false: "IPv4"}[c.v6])
		}
		inside := false
		for _, pf := range spec.Prefixes {
			inside = inside || pf.Contains(a)
		}
		if !inside {
			return fmt.Errorf("canonical address %s is outside every pool prefix", a)
		}
		if err := addrConflict(a); err != nil {
			return err
		}
	}
	return nil
}

// explicitCanonicalFamilies are the families whose prefixes may hold the provider's gateway: static
// ones and those of a tunnel of type none (a native prefix, possibly on-link). Only a real tunnel's
// prefix is routed here, so its first address is safe as a default.
func explicitCanonicalFamilies(p *model.AddressPool) map[bool]bool {
	out := map[bool]bool{}
	for _, it := range p.Items {
		var raw []string
		switch it.Source {
		case addrpool.SourceStatic:
			raw = []string{it.Prefix}
		case addrpool.SourceTunnel:
			var t model.Ipv6Tunnel
			if database.GetDB().First(&t, it.TunnelId).Error == nil && t.Type == "none" {
				raw = t.Prefixes
			}
		}
		for _, r := range raw {
			if pp, err := netip.ParsePrefix(r); err == nil {
				out[pp.Addr().Is6()] = true
			}
		}
	}
	return out
}

func resolveItems(p *model.AddressPool) (addrpool.Spec, error) {
	spec := addrpool.Spec{Ban6: p.Ban6, Ban4: p.Ban4}
	var tunnelPrefixes []netip.Prefix
	for _, it := range p.Items {
		var raw []string
		noDefault := false
		switch it.Source {
		case addrpool.SourceTunnel:
			var t model.Ipv6Tunnel
			if err := database.GetDB().First(&t, it.TunnelId).Error; err != nil {
				return spec, fmt.Errorf("tunnel %d: %w", it.TunnelId, err)
			}
			raw = t.Prefixes
			noDefault = t.Type == "none"
		default:
			raw = []string{it.Prefix}
		}
		for _, r := range raw {
			pp, err := addrpool.ParsePrefix(r)
			if err != nil {
				return spec, err
			}
			spec.Prefixes = append(spec.Prefixes, pp)
			if it.Source == addrpool.SourceTunnel && !noDefault {
				tunnelPrefixes = append(tunnelPrefixes, pp)
			}
		}
	}
	spec.Canonical6, spec.Canonical4 = defaultCanonical(tunnelPrefixes)
	if a, err := netip.ParseAddr(strings.TrimSpace(p.Canonical6)); err == nil {
		spec.Canonical6 = a
	}
	if a, err := netip.ParseAddr(strings.TrimSpace(p.Canonical4)); err == nil {
		spec.Canonical4 = a
	}
	return spec, nil
}

// defaultCanonical is prefix::1 of the first tunnel prefix: a tunnel prefix is routed to this machine,
// so its first address is never the provider's gateway. Static prefixes get no guessed address.
func defaultCanonical(prefixes []netip.Prefix) (c6, c4 netip.Addr) {
	for _, p := range prefixes {
		switch {
		case p.Addr().Is6() && !c6.IsValid():
			c6 = p.Addr().Next()
		case p.Addr().Is4() && !c4.IsValid():
			c4 = p.Addr()
			if p.Bits() < 31 {
				c4 = c4.Next()
			}
		}
	}
	return c6, c4
}

// List returns every pool.
func (s *AddressPoolService) List() ([]*model.AddressPool, error) {
	var rows []*model.AddressPool
	err := database.GetDB().Order("id").Find(&rows).Error
	return rows, err
}

// Get returns one pool.
func (s *AddressPoolService) Get(id int) (*model.AddressPool, error) {
	var p model.AddressPool
	if err := database.GetDB().First(&p, id).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// Resolve expands a pool into concrete prefixes and canonical addresses.
func (s *AddressPoolService) Resolve(id int) (addrpool.Spec, error) {
	p, err := s.Get(id)
	if err != nil {
		return addrpool.Spec{}, err
	}
	return resolveItems(p)
}

// Add validates and stores a pool.
func (s *AddressPoolService) Add(p *model.AddressPool) (*model.AddressPool, error) {
	p.Id = 0
	if err := validatePool(p); err != nil {
		return nil, err
	}
	return p, database.GetDB().Create(p).Error
}

// Update overwrites a pool and starts a new epoch on its lanes whose config changed.
func (s *AddressPoolService) Update(p *model.AddressPool) (*model.AddressPool, error) {
	old, err := s.Get(p.Id)
	if err != nil {
		return nil, err
	}
	if err := validatePool(p); err != nil {
		return nil, err
	}
	p.CreatedAt = old.CreatedAt
	if n := egressOf(p); n > 1 {
		var lanes []model.InboundLane
		database.GetDB().Where("pool_id = ? AND lane <> ?", p.Id, string(addrpool.LaneCanonical)).Find(&lanes)
		if len(lanes) > 0 {
			return nil, fmt.Errorf("pool would span %d egresses, but lane %s of inbound %d rewrites the source of replies: a reply would leave through the wrong one. Keep one tunnel per pool", n, lanes[0].Lane, lanes[0].InboundId)
		}
	}
	if err := database.GetDB().Save(p).Error; err != nil {
		return nil, err
	}
	return p, (&InboundLaneService{}).refreshPool(p.Id)
}

// Del removes a pool that no lane or profile uses.
func (s *AddressPoolService) Del(id int) error {
	db := database.GetDB()
	var n int64
	db.Model(&model.InboundLane{}).Where("pool_id = ?", id).Count(&n)
	if n > 0 {
		return fmt.Errorf("pool is used by %d inbound lane(s)", n)
	}
	db.Model(&model.SprayProfile{}).Where("pool_id = ?", id).Count(&n)
	if n > 0 {
		return fmt.Errorf("pool is used by %d spray profile(s)", n)
	}
	return db.Delete(&model.AddressPool{}, id).Error
}

// InboundLaneService is CRUD for inbound lanes with port-range validation.
type InboundLaneService struct{}

// List returns lanes, optionally of one inbound (0 = all).
func (s *InboundLaneService) List(inboundId int) ([]*model.InboundLane, error) {
	var rows []*model.InboundLane
	q := database.GetDB().Order("id")
	if inboundId > 0 {
		q = q.Where("inbound_id = ?", inboundId)
	}
	return rows, q.Find(&rows).Error
}

// Get returns one lane.
func (s *InboundLaneService) Get(id int) (*model.InboundLane, error) {
	var l model.InboundLane
	if err := database.GetDB().First(&l, id).Error; err != nil {
		return nil, err
	}
	return &l, nil
}

func rangesOverlap(a1, a2, b1, b2 int) bool { return a1 <= b2 && b1 <= a2 }

func (s *InboundLaneService) validate(l *model.InboundLane) (addrpool.Spec, error) {
	var zero addrpool.Spec
	var ib model.Inbound
	if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil {
		return zero, fmt.Errorf("inbound %d does not exist", l.InboundId)
	}
	if ib.NodeID != nil {
		return zero, fmt.Errorf("inbound %d runs on a node; configure its lanes on that node", l.InboundId)
	}
	if !addrpool.ValidLane(addrpool.Lane(l.Lane)) {
		return zero, fmt.Errorf("unknown lane %q", l.Lane)
	}
	spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
	if err != nil {
		return zero, fmt.Errorf("pool %d: %w", l.PoolId, err)
	}
	if l.PortStart < 1 || l.PortEnd > 65535 || l.PortStart > l.PortEnd {
		return zero, fmt.Errorf("port range %d-%d is invalid", l.PortStart, l.PortEnd)
	}
	for _, v := range []int{l.Addrs, l.Ports, l.ClientPorts, l.Clients, l.EpochPeriod} {
		if v < 0 {
			return zero, fmt.Errorf("sizing overrides cannot be negative")
		}
	}
	if l.EpochPeriod != 0 && l.EpochPeriod < addrpool.MinEpochPeriod {
		return zero, fmt.Errorf("the epoch period must be at least %d seconds: routers refetch their rules every 10 minutes and the server keeps only two epochs", addrpool.MinEpochPeriod)
	}
	if l.Lane != string(addrpool.LaneCanonical) {
		if n, err := (&AddressPoolService{}).egressCount(l.PoolId); err == nil && n > 1 {
			return zero, fmt.Errorf("lane %s rewrites the source address of replies, but pool %d spans %d egresses (tunnels or native prefixes): a reply would leave through the wrong one. Use one tunnel per pool, or lane canonical", l.Lane, l.PoolId, n)
		}
	}
	if l.Lane == string(addrpool.LaneMirror) {
		if l.ClientPortStart < 1 || l.ClientPortEnd > 65535 || l.ClientPortEnd-l.ClientPortStart < 1 {
			return zero, fmt.Errorf("lane mirror needs a client source-port range of at least 2 ports")
		}
		if rangesOverlap(l.PortStart, l.PortEnd, l.ClientPortStart, l.ClientPortEnd) {
			return zero, fmt.Errorf("the client source-port range overlaps the server port range")
		}
	} else {
		l.ClientPortStart, l.ClientPortEnd = 0, 0
	}
	others, err := s.List(0)
	if err != nil {
		return zero, err
	}
	for _, o := range others {
		if o.Id == l.Id {
			continue
		}
		if o.InboundId == l.InboundId && (o.Lane == string(addrpool.LaneSpray) || l.Lane == string(addrpool.LaneSpray)) {
			return zero, fmt.Errorf("lane spray sprays every reply of the inbound, so it cannot share inbound %d with lane %s", l.InboundId, o.Lane)
		}
		if rangesOverlap(l.PortStart, l.PortEnd, o.PortStart, o.PortEnd) {
			return zero, fmt.Errorf("ports %d-%d overlap lane %s of inbound %d (%d-%d)", l.PortStart, l.PortEnd, o.Lane, o.InboundId, o.PortStart, o.PortEnd)
		}
		if l.ClientPortEnd > 0 && o.ClientPortEnd > 0 && rangesOverlap(l.ClientPortStart, l.ClientPortEnd, o.ClientPortStart, o.ClientPortEnd) {
			return zero, fmt.Errorf("the client source-port range overlaps the mirror lane of inbound %d", o.InboundId)
		}
	}
	return spec, nil
}

func laneHash(spec addrpool.Spec, l *model.InboundLane) string {
	return addrpool.ConfigVersion(spec, laneConfig(l), lanePlan(l, spec))
}

// Add validates and stores a lane at epoch 1.
func (s *InboundLaneService) Add(l *model.InboundLane) (*model.InboundLane, error) {
	l.Id = 0
	spec, err := s.validate(l)
	if err != nil {
		return nil, err
	}
	l.Epoch, l.EpochStart, l.ConfigHash = 1, time.Now().Unix(), laneHash(spec, l)
	l.CurSnapshot, l.PrevSnapshot = snapshotOf(spec, l), ""
	if err := database.GetDB().Create(l).Error; err != nil {
		return nil, err
	}
	s.seedHopProfile(l)
	ensureLaneListenPorts(l)
	return l, nil
}

// seedHopProfile gives the first hop lane a ready client profile; a failure only logs.
func (s *InboundLaneService) seedHopProfile(l *model.InboundLane) {
	if l.Lane != string(addrpool.LaneHop) {
		return
	}
	var n int64
	db := database.GetDB()
	if err := db.Model(&model.SprayProfile{}).Where("lane = ?", l.Lane).Count(&n).Error; err != nil || n > 0 {
		return
	}
	name := "hop"
	if err := db.Model(&model.SprayProfile{}).Where("name = ?", name).Count(&n).Error; err == nil && n > 0 {
		name = "hop-default"
	}
	p := &model.SprayProfile{Name: name, Lane: l.Lane, Pick: string(addrpool.PickInterval), IntervalSec: "20-40", N: 8}
	if _, err := (&SprayProfileService{}).Add(p); err != nil {
		logger.Warningf("default hop profile %q was not created: %v", name, err)
		return
	}
	logger.Infof("created the default hop profile %q for the first hop lane", name)
}

// Update overwrites a lane; a changed config starts a new epoch.
func (s *InboundLaneService) Update(l *model.InboundLane) (*model.InboundLane, error) {
	old, err := s.Get(l.Id)
	if err != nil {
		return nil, err
	}
	spec, err := s.validate(l)
	if err != nil {
		return nil, err
	}
	l.CreatedAt, l.Epoch, l.EpochStart, l.ConfigHash = old.CreatedAt, old.Epoch, old.EpochStart, old.ConfigHash
	l.CurSnapshot, l.PrevSnapshot = old.CurSnapshot, old.PrevSnapshot
	if h := laneHash(spec, l); h != old.ConfigHash {
		bumpEpoch(l, spec, h, time.Now().Unix())
	}
	if err := database.GetDB().Save(l).Error; err != nil {
		return l, err
	}
	ensureLaneListenPorts(l)
	return l, nil
}

// Rotate starts a new epoch without a config change.
func (s *InboundLaneService) Rotate(id int) (*model.InboundLane, error) {
	l, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	l.Epoch, l.EpochStart = addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now)+1, now
	// Nothing changed but the number: the previous epoch is this config one number back.
	l.CurSnapshot, l.PrevSnapshot = snapshotOf(spec, l), ""
	return l, database.GetDB().Save(l).Error
}

// Del removes a lane.
func (s *InboundLaneService) Del(id int) error {
	return database.GetDB().Delete(&model.InboundLane{}, id).Error
}

// refreshPool starts a new epoch on every lane of pool whose config digest changed.
func (s *InboundLaneService) refreshPool(poolId int) error {
	spec, err := (&AddressPoolService{}).Resolve(poolId)
	if err != nil {
		return err
	}
	var lanes []*model.InboundLane
	if err := database.GetDB().Where("pool_id = ?", poolId).Find(&lanes).Error; err != nil {
		return err
	}
	for _, l := range lanes {
		if h := laneHash(spec, l); h != l.ConfigHash {
			bumpEpoch(l, spec, h, time.Now().Unix())
			if err := database.GetDB().Save(l).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// SprayProfileService is CRUD for client path profiles.
type SprayProfileService struct{}

func parseIntervalSec(s string) error {
	lo, hi, found := strings.Cut(strings.TrimSpace(s), "-")
	a, err := strconv.Atoi(lo)
	if err != nil || a < 5 || a > 86400 {
		return fmt.Errorf("interval %q must be seconds (5..86400) or a-b: Xray rejects less than 5", s)
	}
	if found {
		b, err := strconv.Atoi(hi)
		if err != nil || b < a || b > 86400 {
			return fmt.Errorf("interval %q must be seconds (1..86400) or a-b", s)
		}
	}
	return nil
}

func (s *SprayProfileService) validate(p *model.SprayProfile) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return fmt.Errorf("profile name is required")
	}
	if err := addrpool.ValidatePickLane(addrpool.Lane(p.Lane), addrpool.Mode(p.Pick)); err != nil {
		return err
	}
	if p.Pick == string(addrpool.PickInterval) {
		if err := parseIntervalSec(p.IntervalSec); err != nil {
			return err
		}
	}
	if p.N < 0 || p.N > 64 || p.Addrs < 0 || p.Ports < 0 || p.ClientPorts < 0 {
		return fmt.Errorf("n must be 0..64 and overrides cannot be negative")
	}
	if p.PoolId != 0 {
		if _, err := (&AddressPoolService{}).Get(p.PoolId); err != nil {
			return fmt.Errorf("pool %d does not exist", p.PoolId)
		}
	}
	return nil
}

// List returns every profile.
func (s *SprayProfileService) List() ([]*model.SprayProfile, error) {
	var rows []*model.SprayProfile
	err := database.GetDB().Order("id").Find(&rows).Error
	return rows, err
}

// Get returns one profile.
func (s *SprayProfileService) Get(id int) (*model.SprayProfile, error) {
	var p model.SprayProfile
	if err := database.GetDB().First(&p, id).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// Add validates and stores a profile.
func (s *SprayProfileService) Add(p *model.SprayProfile) (*model.SprayProfile, error) {
	p.Id = 0
	if err := s.validate(p); err != nil {
		return nil, err
	}
	return p, database.GetDB().Create(p).Error
}

// Update overwrites a profile.
func (s *SprayProfileService) Update(p *model.SprayProfile) (*model.SprayProfile, error) {
	old, err := s.Get(p.Id)
	if err != nil {
		return nil, err
	}
	if err := s.validate(p); err != nil {
		return nil, err
	}
	if !addrpool.ClassALane(addrpool.Lane(p.Lane)) {
		var n int64
		database.GetDB().Model(&model.Host{}).Where("spray_profile_id = ?", p.Id).Count(&n)
		if n > 0 {
			return nil, fmt.Errorf("profile %q is used by %d host(s), which serve class A clients: it must stay a hop profile", p.Name, n)
		}
	}
	p.CreatedAt = old.CreatedAt
	return p, database.GetDB().Save(p).Error
}

// Del removes a profile that no host or outbound uses.
func (s *SprayProfileService) Del(id int) error {
	db := database.GetDB()
	var n int64
	db.Model(&model.Host{}).Where("spray_profile_id = ?", id).Count(&n)
	if n > 0 {
		return fmt.Errorf("profile is used by %d host(s)", n)
	}
	db.Model(&model.AwgOutbound{}).Where("spray_profile_id = ?", id).Count(&n)
	if n > 0 {
		return fmt.Errorf("profile is used by %d AWG outbound(s)", n)
	}
	return db.Delete(&model.SprayProfile{}, id).Error
}

// laneCanonicals lists the canonical addresses of every local pool that has an enabled lane.
func (s *AddressPoolService) laneCanonicals() ([]netip.Addr, error) {
	var lanes []*model.InboundLane
	if err := database.GetDB().Where("enable = ?", true).Find(&lanes).Error; err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	var out []netip.Addr
	for _, l := range lanes {
		if seen[l.PoolId] {
			continue
		}
		seen[l.PoolId] = true
		spec, err := s.Resolve(l.PoolId)
		if err != nil {
			continue
		}
		for _, a := range []netip.Addr{spec.Canonical6, spec.Canonical4} {
			if a.IsValid() {
				out = append(out, a)
			}
		}
	}
	return out, nil
}

// NftTables builds the server tables of every enabled lane on local, enabled inbounds, at time now (unix seconds).
func (s *InboundLaneService) NftTables(now int64) ([]spraynft.Table, error) {
	var lanes []*model.InboundLane
	if err := database.GetDB().Where("enable = ?", true).Order("inbound_id, port_start").Find(&lanes).Error; err != nil {
		return nil, err
	}
	byInbound := map[int]*spraynft.Table{}
	var order []int
	for _, l := range lanes {
		s.syncPlan(l, now)
		var ib model.Inbound
		if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil || !ib.Enable || ib.NodeID != nil {
			continue
		}
		spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
		if err != nil {
			continue
		}
		t := byInbound[l.InboundId]
		if t == nil {
			t = &spraynft.Table{InboundID: l.InboundId, Listen: ib.Port, Spec: spec, CtTimeout: true}
			var pool model.AddressPool
			if database.GetDB().Select("id", "ndp_proxy", "ndp_iface").First(&pool, l.PoolId).Error == nil {
				t.NdpProxy, t.NdpIface = pool.NdpProxy, pool.NdpIface
			}
			byInbound[l.InboundId] = t
			order = append(order, l.InboundId)
		}
		plan := lanePlan(l, spec)
		eff := addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now)
		t.Lanes = append(t.Lanes, spraynft.LaneTable{Cfg: laneConfig(l), Plan: plan, Epoch: eff, Prev: prevEpoch(l, eff)})
		if l.Lane == string(addrpool.LaneSpray) {
			t.ClientPools = ClientPoolsForInbound(l.InboundId, now)
		}
	}
	out := make([]spraynft.Table, 0, len(order))
	for _, id := range order {
		out = append(out, *byInbound[id])
	}
	return out, nil
}

// syncPlan starts a new epoch when the effective sizing changed (a client was added), so the server and
// every client keep deriving the same tables.
func (s *InboundLaneService) syncPlan(l *model.InboundLane, now int64) {
	spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
	if err != nil {
		return
	}
	if h := laneHash(spec, l); h != l.ConfigHash {
		bumpEpoch(l, spec, h, now)
		_ = database.GetDB().Save(l).Error
	}
}

// epochSnap is what an epoch was derived from.
type epochSnap struct {
	Spec  addrpool.Spec
	Cfg   addrpool.LaneConfig
	Plan  addrpool.Sizing
	Epoch int
}

func snapshotOf(spec addrpool.Spec, l *model.InboundLane) string {
	b, _ := json.Marshal(epochSnap{Spec: spec, Cfg: laneConfig(l), Plan: lanePlan(l, spec), Epoch: l.Epoch})
	return string(b)
}

// bumpEpoch starts a new epoch for a changed config: the config of the epoch that ends is kept as the
// previous one, and the new number is past whatever a timed epoch had reached.
func bumpEpoch(l *model.InboundLane, spec addrpool.Spec, hash string, now int64) {
	ended := addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now)
	if l.CurSnapshot != "" {
		var cur epochSnap
		if json.Unmarshal([]byte(l.CurSnapshot), &cur) == nil {
			cur.Epoch = ended
			b, _ := json.Marshal(cur)
			l.PrevSnapshot = string(b)
		}
	} else {
		l.PrevSnapshot = ""
	}
	l.Epoch, l.EpochStart, l.ConfigHash = ended+1, now, hash
	l.CurSnapshot = snapshotOf(spec, l)
}

// prevEpoch is the stored config of the previous epoch while the lane is still in the epoch a change started.
func prevEpoch(l *model.InboundLane, effective int) *spraynft.PrevEpoch {
	if l.PrevSnapshot == "" || effective != l.Epoch {
		return nil
	}
	var s epochSnap
	if json.Unmarshal([]byte(l.PrevSnapshot), &s) != nil {
		return nil
	}
	return &spraynft.PrevEpoch{Spec: s.Spec, Cfg: s.Cfg, Plan: s.Plan, Epoch: s.Epoch}
}

// egressCount is the largest number of distinct egresses within one address family of a pool: each
// tunnel is one, all static prefixes of a family together one. Replies rewrite the source per family.
func (s *AddressPoolService) egressCount(poolId int) (int, error) {
	p, err := s.Get(poolId)
	if err != nil {
		return 0, err
	}
	return egressOf(p), nil
}

func egressOf(p *model.AddressPool) int {
	seen := map[string]map[string]bool{"6": {}, "4": {}}
	for _, it := range p.Items {
		if it.Source == addrpool.SourceTunnel {
			seen["6"][fmt.Sprintf("t%d", it.TunnelId)] = true
			continue
		}
		fam := "6"
		if pp, perr := netip.ParsePrefix(it.Prefix); perr == nil && pp.Addr().Is4() {
			fam = "4"
		}
		seen[fam]["native"] = true
	}
	return max(len(seen["6"]), len(seen["4"]))
}

// lanePlan is the sizing every machine derives for a lane: the server and the clients must agree on it.
func lanePlan(l *model.InboundLane, spec addrpool.Spec) addrpool.Sizing {
	var clients int64
	database.GetDB().Model(&model.ClientInbound{}).Where("inbound_id = ?", l.InboundId).Count(&clients)
	if l.Clients > 0 {
		clients = int64(l.Clients)
	} else {
		clients = clientBucket(clients)
	}
	return addrpool.Plan(addrpool.SizingInput{
		Units: spec.Units(), Clients: int(clients), ServerPorts: l.PortEnd - l.PortStart + 1,
		ClientPortSpan: l.ClientPortEnd - l.ClientPortStart + 1,
		Override:       addrpool.Sizing{Addrs: l.Addrs, Ports: l.Ports, ClientPorts: l.ClientPorts},
	})
}

func laneConfig(l *model.InboundLane) addrpool.LaneConfig {
	return addrpool.LaneConfig{
		Lane: addrpool.Lane(l.Lane), PortStart: l.PortStart, PortEnd: l.PortEnd,
		ClientPortStart: l.ClientPortStart, ClientPortEnd: l.ClientPortEnd,
		Addrs: l.Addrs, Ports: l.Ports, ClientPorts: l.ClientPorts, Clients: l.Clients,
	}
}

// validateHostSprayProfile accepts no profile or a hop one: clients that fetch a subscription have no rules of their own.
func validateHostSprayProfile(id int) error {
	if id == 0 {
		return nil
	}
	p, err := (&SprayProfileService{}).Get(id)
	if err != nil {
		return fmt.Errorf("spray profile %d does not exist", id)
	}
	if !addrpool.ClassALane(addrpool.Lane(p.Lane)) {
		return fmt.Errorf("spray profile %q uses lane %s; a host serves class A clients, which only get lane hop", p.Name, p.Lane)
	}
	return nil
}

// checkOutboundSourcePool validates the client address pool of an outbound: it needs a spray lane.
func checkOutboundSourcePool(o *model.AwgOutbound) error {
	if o.SourcePoolId < 0 {
		return fmt.Errorf("source pool id must be positive or zero")
	}
	if o.SourcePoolId == 0 {
		return nil
	}
	if _, err := SourcePoolPrefixes(o.SourcePoolId); err != nil {
		return err
	}
	if o.SprayLaneUrl != "" {
		return nil
	}
	if o.SprayProfileId == 0 {
		return fmt.Errorf("a source address pool needs a spray lane: set a lane URL or a spray profile")
	}
	prof, err := (&SprayProfileService{}).Get(o.SprayProfileId)
	if err != nil {
		return err
	}
	if prof.Lane != string(addrpool.LaneSpray) {
		return fmt.Errorf("a source address pool needs the spray lane, profile %q uses %s", prof.Name, prof.Lane)
	}
	return nil
}

// checkOutboundSprayProfile refuses a profile id that does not exist.
func checkOutboundSprayProfile(o *model.AwgOutbound) error {
	if o.SprayProfileId == 0 {
		return nil
	}
	if _, err := (&SprayProfileService{}).Get(o.SprayProfileId); err != nil {
		return fmt.Errorf("spray profile %d does not exist", o.SprayProfileId)
	}
	return ensureOutboundListenPort(o)
}

// ensureOutboundListenPort gives an outbound with a profile a fixed local port, because rules that rewrite
// the source port can only restore replies for a known one.
func ensureOutboundListenPort(o *model.AwgOutbound) error {
	var st map[string]any
	if err := json.Unmarshal([]byte(o.Settings), &st); err != nil {
		return fmt.Errorf("outbound settings: %w", err)
	}
	if v, _ := st["listenPort"].(float64); v > 0 {
		return nil
	}
	taken := takenPorts(o.Id)
	// Below the ephemeral range (32768 and up), so a transient socket cannot hold it.
	port := 20000 + rand.IntN(12000)
	for i := 0; i < 12000 && taken(port); i++ {
		port = 20000 + (port-20000+1)%12000
	}
	st["listenPort"] = port
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	o.Settings = string(b)
	return nil
}

// takenPorts reports ports already used here: inbounds (AWG ones included), the server and client ranges
// of lanes, and the listen ports of other AWG outbounds (except self).
func takenPorts(selfOutbound int) func(int) bool {
	db := database.GetDB()
	single := map[int]bool{}
	var ports []int
	db.Model(&model.Inbound{}).Pluck("port", &ports)
	for _, p := range ports {
		single[p] = true
	}
	var outs []model.AwgOutbound
	db.Find(&outs)
	for _, a := range outs {
		var st struct {
			ListenPort int `json:"listenPort"`
		}
		if a.Id != selfOutbound && json.Unmarshal([]byte(a.Settings), &st) == nil && st.ListenPort > 0 {
			single[st.ListenPort] = true
		}
	}
	var lanes []model.InboundLane
	db.Find(&lanes)
	return func(p int) bool {
		if single[p] {
			return true
		}
		for _, l := range lanes {
			if (p >= l.PortStart && p <= l.PortEnd) || (p >= l.ClientPortStart && p <= l.ClientPortEnd && l.ClientPortEnd > 0) {
				return true
			}
		}
		return false
	}
}

// clientBucket rounds a client count up to a power of two (at least 16): the count includes clients of
// class A that never touch the client-port pool, and a plan that changed with each of them would
// start an epoch for every sign-up.
func clientBucket(n int64) int64 {
	b := int64(16)
	for b < n {
		b *= 2
	}
	return b
}
