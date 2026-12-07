// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package spraysnippet renders the client side of an address-pool lane: nftables
// rules plus the glue for OpenWrt fw4, a plain nftables host or iptables.
package spraysnippet

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// Format is the target firewall.
type Format string

const (
	FormatOpenWrt  Format = "openwrt"
	FormatNft      Format = "nft"
	FormatIptables Format = "iptables"
)

// DefaultTable is the nft table the rules live in, apart from the router's own firewall.
const DefaultTable = "lucx_spray"

// ClientPool is the client's own address pool for a spray lane: outgoing requests leave from
// a random address of it and replies to any of its addresses are folded back to Main.
type ClientPool struct {
	Prefixes []netip.Prefix
	Main     netip.Addr
}

// Params is everything one (client, lane) rule set is rendered from.
type Params struct {
	Format       Format
	Lane         addrpool.Lane
	Pick         addrpool.Mode
	V6           bool
	Spec         addrpool.Spec
	Cfg          addrpool.LaneConfig
	Plan         addrpool.Sizing
	Epoch        int
	ServerPort   int
	ClientListen int
	WanDev       string
	IntervalSec  int
	// IntervalMaxSec makes the interval a range IntervalSec..IntervalMaxSec: the panel picks a
	// deterministic schedule, spray.sh sleeps a random time in the range between rotations.
	IntervalMaxSec int
	S4             int
	Table          string
	Slot           int
	FetchURL       string
	ClientPool     *ClientPool
}

// File is one file of a bundle.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Exec    bool   `json:"exec"`
}

// Bundle is the rendered result: the nft text, the helper files and what to tell the operator.
type Bundle struct {
	Nft      string   `json:"nft"`
	Fallback string   `json:"fallback"`
	Files    []File   `json:"files"`
	Notes    []string `json:"notes"`
	// Install and InstallWget are the one-line commands that fetch and run the installer (spray.sh).
	Install     string `json:"install"`
	InstallWget string `json:"installWget"`
}

// off is where the one-element tables of an interval pick start in the derived lists.
func (p Params) off(mode addrpool.Mode) int {
	if mode == addrpool.PickInterval {
		return p.Slot
	}
	return 0
}

func (p Params) table() string {
	if p.Table == "" {
		return DefaultTable
	}
	return p.Table
}

func (p Params) canonical() netip.Addr {
	if p.V6 {
		return p.Spec.Canonical6
	}
	return p.Spec.Canonical4
}

func (p Params) ip() string {
	if p.V6 {
		return "ip6"
	}
	return "ip"
}

// Validate rejects a combination that cannot work.
func Validate(p Params) error {
	if err := addrpool.ValidatePickLane(p.Lane, p.Pick); err != nil {
		return err
	}
	if p.Lane != p.Cfg.Lane {
		return fmt.Errorf("lane %s does not match the lane config %s", p.Lane, p.Cfg.Lane)
	}
	if p.ServerPort < 1 || p.ServerPort > 65535 {
		return fmt.Errorf("server port %d is invalid", p.ServerPort)
	}
	if !p.canonical().IsValid() || len(p.Spec.Family(p.V6).Prefixes) == 0 {
		return fmt.Errorf("the pool has no %s prefix with a canonical address", map[bool]string{true: "IPv6", false: "IPv4"}[p.V6])
	}
	if (p.Lane == addrpool.LaneMirror || p.Lane == addrpool.LaneSpray) && p.ClientListen < 1 {
		return fmt.Errorf("lane %s rewrites the client source port, so replies can only be restored for a client with a fixed listen port: set the client listen port", p.Lane)
	}
	if p.Lane == addrpool.LaneHop && p.Format != FormatIptables && p.Pick != addrpool.PickSession {
		return fmt.Errorf("lane hop picks a path once per new connection (conntrack keeps the first one while the tunnel lives): use pick session")
	}
	if p.Pick == addrpool.PickInterval && p.IntervalSec < 5 {
		return fmt.Errorf("the interval must be at least 5 seconds")
	}
	if p.Format == FormatIptables && p.Lane != addrpool.LaneHop {
		return fmt.Errorf("iptables can only pick a path per connection (lane hop): it cannot rewrite packets one by one or keep replies stateless, use nftables for lane %s", p.Lane)
	}
	if p.Format != FormatOpenWrt && p.Format != FormatNft && p.Format != FormatIptables {
		return fmt.Errorf("unknown format %q", p.Format)
	}
	if p.ClientPool != nil {
		if p.Lane != addrpool.LaneSpray {
			return fmt.Errorf("a client address pool needs lane spray")
		}
		if p.Format == FormatIptables {
			return fmt.Errorf("iptables cannot rewrite the client address per packet: use nftables for a client address pool")
		}
		if !p.ClientPool.Main.IsValid() || p.ClientPool.Main.Is4() == p.V6 {
			return fmt.Errorf("the client main address %s is not of the %s family", p.ClientPool.Main, map[bool]string{true: "IPv6", false: "IPv4"}[p.V6])
		}
		var list []string
		for _, c := range p.ClientPool.Prefixes {
			list = append(list, c.String())
		}
		if _, err := addrpool.ParseClientPool(list); err != nil {
			return err
		}
	}
	return nil
}

func (p Params) tables() addrpool.FamilyTables {
	t := addrpool.Derive(p.Spec, p.Cfg, p.Plan, p.Epoch)
	if p.V6 {
		return t.V6
	}
	return t.V4
}

// Render builds the bundle for p.
func Render(p Params) (Bundle, error) {
	if err := Validate(p); err != nil {
		return Bundle{}, err
	}
	if p.Format == FormatIptables {
		return renderIptables(p), nil
	}
	b := Bundle{Nft: renderNft(p, p.Pick)}
	// The fallback is an interval table; lane hop has no per-slot lists to fall back to.
	if p.Pick == addrpool.PickSession && p.Lane != addrpool.LaneHop {
		b.Fallback = renderNft(p, addrpool.PickInterval)
	}
	b.Notes = notes(p)
	addGlue(&b, p)
	return b, nil
}

func prefixList(p Params) string {
	var s []string
	for _, x := range p.Spec.Family(p.V6).Prefixes {
		s = append(s, x.String())
	}
	return strings.Join(s, ", ")
}

// IntervalAddr is the server address an interval pick sends to in slot, the first element of
// dst_addrs in the table rendered with Params.Slot = slot.
func IntervalAddr(p Params, slot int) (netip.Addr, bool) {
	ft := p.tables()
	if len(ft.Addrs) == 0 {
		return netip.Addr{}, false
	}
	i := slot % len(ft.Addrs)
	if i < 0 {
		i += len(ft.Addrs)
	}
	return ft.Addrs[i], true
}
