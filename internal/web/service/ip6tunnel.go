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
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/ip6tunnel"
)

// Ipv6TunnelService is CRUD for broker-neutral IPv6 tunnels. Secrets are write-only.
type Ipv6TunnelService struct{}

const firstTunnelTable = 4600

func masked(t *model.Ipv6Tunnel) *model.Ipv6Tunnel {
	c := *t
	c.UpdateSecretSet = t.UpdateSecret != ""
	c.WgKeySet = t.WgPrivateKey != ""
	c.WgPskSet = t.WgPresharedKey != ""
	c.UpdateSecret, c.WgPrivateKey, c.WgPresharedKey = "", "", ""
	return &c
}

// List returns every tunnel with its secrets blanked.
func (s *Ipv6TunnelService) List() ([]*model.Ipv6Tunnel, error) {
	var rows []*model.Ipv6Tunnel
	if err := database.GetDB().Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for i, r := range rows {
		rows[i] = masked(r)
	}
	return rows, nil
}

// Load returns the stored tunnel including secrets, for the manager only.
func (s *Ipv6TunnelService) Load(id int) (*model.Ipv6Tunnel, error) {
	var t model.Ipv6Tunnel
	if err := database.GetDB().First(&t, id).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Ipv6TunnelService) loadSecret(id int) string {
	t, err := s.Load(id)
	if err != nil {
		return ""
	}
	return t.UpdateSecret
}

func validateTunnel(t *model.Ipv6Tunnel) error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" {
		return fmt.Errorf("tunnel name is required")
	}
	t.Remote = strings.TrimSpace(t.Remote)
	switch t.Type {
	case "sit", "gre":
		if a, err := netip.ParseAddr(t.Remote); err != nil || !a.Is4() {
			return fmt.Errorf("tunnel type %s needs an IPv4 broker endpoint, got %q", t.Type, t.Remote)
		}
	case "ip6gre":
		if a, err := netip.ParseAddr(t.Remote); err != nil || !a.Is6() {
			return fmt.Errorf("tunnel type ip6gre needs an IPv6 broker endpoint, got %q", t.Remote)
		}
	case "wireguard":
		if !strings.Contains(t.Remote, ":") {
			return fmt.Errorf("tunnel type wireguard needs a host:port endpoint, got %q", t.Remote)
		}
		if t.WgPrivateKey == "" || t.WgPeerPublicKey == "" {
			return fmt.Errorf("tunnel type wireguard needs a private key and the broker public key")
		}
		if t.WgKeepalive < 0 || t.WgKeepalive > 65535 {
			return fmt.Errorf("wireguard keepalive %d is outside 0..65535", t.WgKeepalive)
		}
		if t.WgListenPort < 0 || t.WgListenPort > 65535 {
			return fmt.Errorf("wireguard listen port %d is outside 0..65535", t.WgListenPort)
		}
	case "none":
		if len(t.Prefixes) == 0 {
			return fmt.Errorf("tunnel type none needs at least one routed prefix")
		}
	default:
		return fmt.Errorf("unknown tunnel type %q", t.Type)
	}
	for i, p := range t.Prefixes {
		pp, err := addrpool.ParsePrefix(p)
		if err != nil {
			return err
		}
		if !pp.Addr().Is6() {
			return fmt.Errorf("tunnel prefix %q must be IPv6", p)
		}
		t.Prefixes[i] = pp.String()
	}
	if t.InnerLocal != "" {
		if _, err := netip.ParsePrefix(t.InnerLocal); err != nil {
			return fmt.Errorf("inner local address %q needs a prefix length such as 2001:db8:1::2/64: %w", t.InnerLocal, err)
		}
	}
	if t.InnerRemote != "" {
		// Brokers print the gateway as "addr/64"; only the address is the next hop.
		t.InnerRemote, _, _ = strings.Cut(strings.TrimSpace(t.InnerRemote), "/")
		if _, err := netip.ParseAddr(t.InnerRemote); err != nil {
			return fmt.Errorf("inner remote address %q: %w", t.InnerRemote, err)
		}
	}
	if t.UpdateUrl != "" && !strings.HasPrefix(t.UpdateUrl, "https://") {
		return fmt.Errorf("the IPv4 update request must use https")
	}
	if t.Mtu == 0 {
		t.Mtu = 1480
	}
	if t.Mtu < 1280 || t.Mtu > 9000 {
		return fmt.Errorf("mtu %d is outside 1280..9000", t.Mtu)
	}
	if t.Ttl == 0 {
		t.Ttl = 255
	}
	if t.Local == "" {
		t.Local = "auto"
	}
	if t.Type == "none" {
		t.DefaultEgress = false
	}
	return nil
}

// checkDefaultEgress lets only one tunnel carry this server's outgoing IPv6.
func checkDefaultEgress(t *model.Ipv6Tunnel) error {
	if !t.DefaultEgress {
		return nil
	}
	var other model.Ipv6Tunnel
	err := database.GetDB().Where("default_egress = ? AND id != ?", true, t.Id).First(&other).Error
	if err == nil {
		return fmt.Errorf("tunnel %q already carries this server's outgoing IPv6; turn that option off first", other.Name)
	}
	return nil
}

func (s *Ipv6TunnelService) assignTable(t *model.Ipv6Tunnel) error {
	if t.RouteTable == 0 {
		var used []int
		if err := database.GetDB().Model(&model.Ipv6Tunnel{}).Where("id != ?", t.Id).Pluck("route_table", &used).Error; err != nil {
			return err
		}
		taken := map[int]bool{}
		for _, u := range used {
			taken[u] = true
		}
		t.RouteTable = firstTunnelTable
		for taken[t.RouteTable] {
			t.RouteTable++
		}
	}
	if t.RulePrio == 0 {
		t.RulePrio = t.RouteTable
	}
	if err := checkRouteNumbers(t.RouteTable, t.RulePrio); err != nil {
		return err
	}
	var clash int64
	database.GetDB().Model(&model.Ipv6Tunnel{}).Where("route_table = ? AND id != ?", t.RouteTable, t.Id).Count(&clash)
	if clash > 0 {
		return fmt.Errorf("route table %d is used by another tunnel", t.RouteTable)
	}
	return nil
}

// Add validates and stores a tunnel.
func (s *Ipv6TunnelService) Add(t *model.Ipv6Tunnel) (*model.Ipv6Tunnel, error) {
	t.Id = 0
	if err := validateTunnel(t); err != nil {
		return nil, err
	}
	if err := checkDefaultEgress(t); err != nil {
		return nil, err
	}
	if err := s.assignTable(t); err != nil {
		return nil, err
	}
	if err := database.GetDB().Create(t).Error; err != nil {
		return nil, err
	}
	return masked(t), nil
}

// Update overwrites a tunnel; an empty secret keeps the stored one.
func (s *Ipv6TunnelService) Update(t *model.Ipv6Tunnel) (*model.Ipv6Tunnel, error) {
	old, err := s.Load(t.Id)
	if err != nil {
		return nil, err
	}
	if t.UpdateSecret == "" {
		t.UpdateSecret = old.UpdateSecret
	}
	if t.WgPrivateKey == "" {
		t.WgPrivateKey = old.WgPrivateKey
	}
	if t.WgPresharedKey == "" {
		t.WgPresharedKey = old.WgPresharedKey
	}
	if err := validateTunnel(t); err != nil {
		return nil, err
	}
	if err := checkDefaultEgress(t); err != nil {
		return nil, err
	}
	if err := s.assignTable(t); err != nil {
		return nil, err
	}
	t.CreatedAt = old.CreatedAt
	if err := database.GetDB().Save(t).Error; err != nil {
		return nil, err
	}
	return masked(t), nil
}

// Del removes a tunnel that no pool uses.
func (s *Ipv6TunnelService) Del(id int) error {
	var pools []*model.AddressPool
	if err := database.GetDB().Find(&pools).Error; err != nil {
		return err
	}
	for _, p := range pools {
		for _, it := range p.Items {
			if it.Source == addrpool.SourceTunnel && it.TunnelId == id {
				return fmt.Errorf("tunnel is used by pool %q", p.Name)
			}
		}
	}
	return database.GetDB().Delete(&model.Ipv6Tunnel{}, id).Error
}

// ManagerConfigs turns the enabled tunnels into manager input. Canonical addresses of pools that
// have a lane go on the tunnel owning their prefix; the rest are kept on lo.
func (s *Ipv6TunnelService) ManagerConfigs() (cfgs []ip6tunnel.Config, local []netip.Addr, err error) {
	var rows []*model.Ipv6Tunnel
	if err = database.GetDB().Where("enable = ?", true).Order("id").Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	canon, err := (&AddressPoolService{}).laneCanonicals()
	if err != nil {
		return nil, nil, err
	}
	pools, err := (&AddressPoolService{}).List()
	if err != nil {
		return nil, nil, err
	}
	placed := map[netip.Addr]bool{}
	for _, r := range rows {
		c := ip6tunnel.Config{
			ID: r.Id, Name: r.Name, Type: r.Type, Remote: r.Remote, Local: r.Local, Mtu: r.Mtu, Ttl: r.Ttl,
			Table: r.RouteTable, Prio: r.RulePrio, WgPrivateKey: r.WgPrivateKey, WgPeerPublicKey: r.WgPeerPublicKey,
			WgPresharedKey: r.WgPresharedKey, WgKeepalive: r.WgKeepalive, WgListenPort: r.WgListenPort,
			UpdateURL: r.UpdateUrl, UpdateSecret: r.UpdateSecret,
		}
		if p, perr := netip.ParsePrefix(r.InnerLocal); perr == nil {
			c.InnerLocal = p
		}
		c.InnerRemote, _ = netip.ParseAddr(r.InnerRemote)
		for _, p := range r.Prefixes {
			if pp, perr := netip.ParsePrefix(p); perr == nil {
				c.Prefixes = append(c.Prefixes, pp)
			}
		}
		for _, a := range canon {
			for _, p := range c.Prefixes {
				if r.Type != "none" && p.Contains(a) && !placed[a] {
					c.Canonicals, placed[a] = append(c.Canonicals, a), true
				}
			}
		}
		if r.DefaultEgress && r.Type != "none" {
			s.applyEgress(&c, pools)
		}
		cfgs = append(cfgs, c)
	}
	for _, a := range canon {
		if !placed[a] {
			local = append(local, a)
		}
	}
	return cfgs, local, nil
}

// applyEgress picks the source of the main-table default route and keeps it on the tunnel.
func (s *Ipv6TunnelService) applyEgress(c *ip6tunnel.Config, pools []*model.AddressPool) {
	var canon []netip.Addr
	for _, p := range pools {
		for _, it := range p.Items {
			if it.Source != addrpool.SourceTunnel || it.TunnelId != c.ID {
				continue
			}
			if spec, err := (&AddressPoolService{}).Resolve(p.Id); err == nil && spec.Canonical6.IsValid() {
				canon = append(canon, spec.Canonical6)
			}
			break
		}
	}
	c.DefaultEgress = true
	c.EgressSrc = ip6tunnel.EgressSource(canon, c.Prefixes, c.InnerLocal)
	if !c.EgressSrc.IsValid() || (c.InnerLocal.IsValid() && c.EgressSrc == c.InnerLocal.Addr()) {
		return
	}
	for _, a := range c.Canonicals {
		if a == c.EgressSrc {
			return
		}
	}
	c.Canonicals = append(c.Canonicals, c.EgressSrc)
}

// rtTablesFile lists the named routing tables of the host; a var so tests can point elsewhere.
var rtTablesFile = "/etc/iproute2/rt_tables"

// checkRouteNumbers keeps a tunnel out of the host's own routing tables and rule priorities.
func checkRouteNumbers(table, prio int) error {
	if table < 1 || (table >= 253 && table <= 255) {
		return fmt.Errorf("route table %d is reserved (default, main, local)", table)
	}
	if prio < 1 || prio > 32765 {
		return fmt.Errorf("rule priority %d must be between 1 and 32765", prio)
	}
	data, err := os.ReadFile(rtTablesFile)
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(f) >= 2 && f[0] == strconv.Itoa(table) {
			return fmt.Errorf("route table %d is already named %q in %s", table, f[1], rtTablesFile)
		}
	}
	return nil
}
