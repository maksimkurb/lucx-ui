// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package spraynft renders and applies the server-side nftables table of an
// inbound's address-pool lanes. Rendering is pure; applying is Linux only.
package spraynft

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// TablePrefix names every table this package owns.
const TablePrefix = "lucx_pool_"

// OwnerComment marks the chains of an owned table, so a foreign table of the same name is never replaced.
const OwnerComment = "lucx-ui:address-pool"

// LaneTable is one lane of the inbound at one effective epoch.
type LaneTable struct {
	Cfg   addrpool.LaneConfig
	Plan  addrpool.Sizing
	Epoch int
	// Prev is the exact config the previous epoch was derived from, when a config change started this epoch.
	// Without it the previous epoch is the current config at Epoch-1 (a timed epoch).
	Prev *PrevEpoch
}

// PrevEpoch is the pool, lane config and sizing a router still holds from before the last change.
type PrevEpoch struct {
	Spec  addrpool.Spec
	Cfg   addrpool.LaneConfig
	Plan  addrpool.Sizing
	Epoch int
}

// ClientPool is one client's own address pool: the server answers to a random address
// of it instead of the address that sent the last request. Key is a short stable id, Name is the
// client name for the panel and never reaches nft.
type ClientPool struct {
	Key      string
	Name     string
	Prefixes []netip.Prefix
}

// Table is everything one inbound's nft table is rendered from.
type Table struct {
	InboundID int
	Listen    int
	Spec      addrpool.Spec
	Lanes     []LaneTable
	// ClientPools are the pools of the clients of this inbound, deterministic order.
	ClientPools []ClientPool
	CtTimeout   bool
	// NdpProxy and NdpIface come from the pool: answer neighbor solicitations for WireAddrs6.
	NdpProxy bool
	NdpIface string
}

// TableName is the nft table of an inbound.
func TableName(inboundID int) string { return TablePrefix + strconv.Itoa(inboundID) }

// Validate rejects a table that cannot be rendered into working rules.
func Validate(t Table) error {
	if t.Listen < 1 || t.Listen > 65535 {
		return fmt.Errorf("listen port %d is invalid", t.Listen)
	}
	if len(t.Lanes) == 0 {
		return fmt.Errorf("no lanes")
	}
	seen := map[addrpool.Lane]bool{}
	for i, l := range t.Lanes {
		k := l.Cfg.Lane
		if !addrpool.ValidLane(k) {
			return fmt.Errorf("unknown lane %q", k)
		}
		if seen[k] {
			return fmt.Errorf("lane %s is defined twice", k)
		}
		seen[k] = true
		if l.Cfg.PortStart < 1 || l.Cfg.PortEnd > 65535 || l.Cfg.PortStart > l.Cfg.PortEnd {
			return fmt.Errorf("lane %s: port range %d-%d is invalid", k, l.Cfg.PortStart, l.Cfg.PortEnd)
		}
		if l.Cfg.PortStart <= t.Listen && t.Listen <= l.Cfg.PortEnd {
			return fmt.Errorf("lane %s: the range %d-%d contains the listen port %d", k, l.Cfg.PortStart, l.Cfg.PortEnd, t.Listen)
		}
		for _, o := range t.Lanes[:i] {
			if l.Cfg.PortStart <= o.Cfg.PortEnd && o.Cfg.PortStart <= l.Cfg.PortEnd {
				return fmt.Errorf("lanes %s and %s overlap in ports", o.Cfg.Lane, k)
			}
		}
		if k == addrpool.LaneMirror && l.Cfg.ClientPortEnd-l.Cfg.ClientPortStart < 1 {
			return fmt.Errorf("lane mirror needs a client source-port range")
		}
	}
	if seen[addrpool.LaneSpray] && len(t.Lanes) > 1 {
		return fmt.Errorf("lane spray sprays every reply of the inbound, so no other lane can share it")
	}
	if !seen[addrpool.LaneSpray] && len(t.ClientPools) > 0 {
		return fmt.Errorf("a client address pool needs a spray lane")
	}
	if len(t.ClientPools) > addrpool.MaxClientPoolPrefixes*addrpool.MaxClientPoolPrefixes {
		return fmt.Errorf("too many client address pools")
	}
	keys := map[string]bool{}
	for _, cp := range t.ClientPools {
		if cp.Key == "" || keys[cp.Key] {
			return fmt.Errorf("client address pool key %q is empty or repeated", cp.Key)
		}
		keys[cp.Key] = true
		var list []string
		for _, p := range cp.Prefixes {
			list = append(list, p.String())
		}
		if _, err := addrpool.ParseClientPool(list); err != nil {
			return fmt.Errorf("client address pool %s: %w", cp.Key, err)
		}
	}
	if len(t.Spec.Prefixes) == 0 {
		return fmt.Errorf("the pool has no prefixes")
	}
	for _, v6 := range []bool{true, false} {
		fs := t.Spec.Family(v6)
		if len(fs.Prefixes) == 0 {
			continue
		}
		c := t.Spec.Canonical4
		if v6 {
			c = t.Spec.Canonical6
		}
		if !c.IsValid() {
			return fmt.Errorf("the pool has no canonical %s address", familyName(v6))
		}
		inside := false
		for _, p := range fs.Prefixes {
			inside = inside || p.Contains(c)
		}
		if !inside {
			return fmt.Errorf("canonical address %s is outside the pool", c)
		}
	}
	return nil
}

func familyName(v6 bool) string {
	if v6 {
		return "IPv6"
	}
	return "IPv4"
}

type famView struct {
	v6        bool
	ip        string // "ip6" or "ip"
	suffix    string // "6" or "4"
	canonical netip.Addr
	prefixes  []netip.Prefix
}

func (f famView) dnatTarget(port int) string {
	if f.v6 {
		return fmt.Sprintf("[%s]:%d", f.canonical, port)
	}
	return fmt.Sprintf("%s:%d", f.canonical, port)
}

func views(t Table) []famView {
	var out []famView
	if p := t.Spec.Family(true).Prefixes; len(p) > 0 {
		out = append(out, famView{true, "ip6", "6", t.Spec.Canonical6, p})
	}
	if p := t.Spec.Family(false).Prefixes; len(p) > 0 {
		out = append(out, famView{false, "ip", "4", t.Spec.Canonical4, p})
	}
	return out
}

type writer struct{ strings.Builder }

func (w *writer) line(indent int, format string, args ...any) {
	w.WriteString(strings.Repeat("    ", indent))
	fmt.Fprintf(w, format, args...)
	w.WriteByte('\n')
}

func portRange(l LaneTable) string { return fmt.Sprintf("%d-%d", l.Cfg.PortStart, l.Cfg.PortEnd) }

// mirrorTables is the union of the current and the previous epoch, so clients switch without a gap.
func mirrorTables(t Table, l LaneTable, v6 bool) (cur, prev addrpool.FamilyTables) {
	at := func(epoch int) addrpool.FamilyTables {
		d := addrpool.Derive(t.Spec, l.Cfg, l.Plan, epoch)
		if v6 {
			return d.V6
		}
		return d.V4
	}
	cur = at(l.Epoch)
	if l.Prev != nil {
		d := addrpool.Derive(l.Prev.Spec, l.Prev.Cfg, l.Prev.Plan, l.Prev.Epoch)
		if v6 {
			return cur, d.V6
		}
		return cur, d.V4
	}
	if l.Epoch > 0 {
		prev = at(l.Epoch - 1)
	}
	return cur, prev
}

// Generate renders the table as one nft transaction.
func Generate(t Table) (string, error) {
	if err := Validate(t); err != nil {
		return "", err
	}
	name := TableName(t.InboundID)
	var w writer
	w.line(0, "add table inet %s", name)
	w.line(0, "delete table inet %s", name)
	w.line(0, "table inet %s {", name)
	vs := views(t)
	lanes := append([]LaneTable(nil), t.Lanes...)
	sort.Slice(lanes, func(a, b int) bool { return lanes[a].Cfg.PortStart < lanes[b].Cfg.PortStart })

	for _, f := range vs {
		w.line(1, "set pool%s {", f.suffix)
		w.line(2, "type %s_addr", map[bool]string{true: "ipv6", false: "ipv4"}[f.v6])
		w.line(2, "flags interval")
		w.line(2, "elements = { %s }", joinPrefixes(f.prefixes))
		w.line(1, "}")
	}
	hasHop, hasStateless := false, false
	for _, l := range lanes {
		hasHop = hasHop || l.Cfg.Lane == addrpool.LaneHop
		hasStateless = hasStateless || l.Cfg.Lane == addrpool.LaneMirror || l.Cfg.Lane == addrpool.LaneSpray
	}
	if hasStateless {
		// peers learns the clients whose packets were folded here, so only their replies are rewritten.
		// Spray keys on the client address alone: its source ports are many and would fill the set.
		for _, f := range vs {
			w.line(1, "set peers%s {", f.suffix)
			typ := map[bool]string{true: "ipv6", false: "ipv4"}[f.v6] + "_addr"
			if !hasSpray(lanes) {
				typ += " . inet_service"
			}
			w.line(2, "type %s", typ)
			w.line(2, "flags dynamic,timeout")
			w.line(2, "timeout 3m")
			w.line(2, "size 65536")
			w.line(1, "}")
		}
	}
	if hasHop && t.CtTimeout {
		for _, f := range vs {
			w.line(1, "ct timeout hop_udp%s {", f.suffix)
			w.line(2, "protocol udp")
			w.line(2, "l3proto %s", f.ip)
			w.line(2, "policy = { unreplied : 30, replied : 120 }")
			w.line(1, "}")
		}
	}
	if hasSpray(lanes) {
		writeDiagSets(&w, vs)
		writeClientPoolData(&w, t, lanes, vs)
	}
	for _, l := range lanes {
		for _, f := range vs {
			writeLaneData(&w, t, l, f)
		}
	}
	writeRaw(&w, t, lanes, vs)
	writeNat(&w, t, lanes, vs)
	writeOutput(&w, t, lanes, vs)
	w.line(0, "}")
	return w.String(), nil
}

func joinPrefixes(ps []netip.Prefix) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = p.String()
	}
	return strings.Join(s, ", ")
}

// sprayEpoch is the epoch of the spray lane: client pool lists rotate with it.
func sprayEpoch(lanes []LaneTable) int {
	for _, l := range lanes {
		if l.Cfg.Lane == addrpool.LaneSpray {
			return l.Epoch
		}
	}
	return 1
}

// writeDiagSets adds the dynamic sets the diagnostics read: distinct destinations and ports
// of requests and of replies seen in the last ten minutes.
func writeDiagSets(w *writer, vs []famView) {
	for _, f := range vs {
		for _, name := range []string{"seen_req", "seen_rep"} {
			w.line(1, "set %s%s {", name, f.suffix)
			w.line(2, "type %s_addr . inet_service", map[bool]string{true: "ipv6", false: "ipv4"}[f.v6])
			w.line(2, "flags dynamic,timeout")
			w.line(2, "timeout 10m")
			w.line(2, "size 65536")
			w.line(1, "}")
		}
	}
}

// writeClientPoolData declares one prefix set and one random address map per client pool.
func writeClientPoolData(w *writer, t Table, lanes []LaneTable, vs []famView) {
	epoch := sprayEpoch(lanes)
	for _, cp := range t.ClientPools {
		spec := addrpool.ClientPoolSpec(cp.Prefixes)
		for _, f := range vs {
			ps := spec.Family(f.v6).Prefixes
			addrs := addrpool.ClientPoolAddrs(spec, f.v6, epoch)
			if len(ps) == 0 || len(addrs) == 0 {
				continue
			}
			w.line(1, "set cpool_%s%s {", cp.Key, f.suffix)
			w.line(2, "type %s_addr", map[bool]string{true: "ipv6", false: "ipv4"}[f.v6])
			w.line(2, "flags interval")
			w.line(2, "elements = { %s }", joinPrefixes(ps))
			w.line(1, "}")
			w.line(1, "map caddr_%s%s {", cp.Key, f.suffix)
			w.line(2, "typeof numgen random mod %d : %s daddr", len(addrs), f.ip)
			w.line(2, "elements = {")
			for i, a := range addrs {
				w.line(3, "%d : %s,", i, a)
			}
			w.line(2, "}")
			w.line(1, "}")
		}
	}
}

// clientPoolAddrs is the address list of one client pool for a family at epoch.
func clientPoolAddrs(cp ClientPool, v6 bool, epoch int) []netip.Addr {
	return addrpool.ClientPoolAddrs(addrpool.ClientPoolSpec(cp.Prefixes), v6, epoch)
}

func writeLaneData(w *writer, t Table, l LaneTable, f famView) {
	d := addrpool.Derive(t.Spec, l.Cfg, l.Plan, l.Epoch)
	ft := d.V4
	if f.v6 {
		ft = d.V6
	}
	switch l.Cfg.Lane {
	case addrpool.LaneMirror:
		cur, prev := mirrorTables(t, l, f.v6)
		keys, s2a, s2p := mergeMirror(cur, prev)
		w.line(1, "map s2a%s {", f.suffix)
		w.line(2, "typeof udp sport : %s daddr", f.ip)
		w.line(2, "elements = {")
		for _, k := range keys {
			w.line(3, "%d : %s,", k, s2a[k])
		}
		w.line(2, "}")
		w.line(1, "}")
		w.line(1, "map s2p%s {", f.suffix)
		w.line(2, "typeof udp sport : udp dport")
		w.line(2, "elements = {")
		for _, k := range keys {
			w.line(3, "%d : %d,", k, s2p[k])
		}
		w.line(2, "}")
		w.line(1, "}")
	case addrpool.LaneSpray:
		w.line(1, "map src_addrs%s {", f.suffix)
		w.line(2, "typeof numgen random mod %d : %s saddr", len(ft.Addrs), f.ip)
		w.line(2, "elements = {")
		for i, a := range ft.Addrs {
			w.line(3, "%d : %s,", i, a)
		}
		w.line(2, "}")
		w.line(1, "}")
		w.line(1, "map src_ports%s {", f.suffix)
		w.line(2, "typeof numgen random mod %d : udp sport", len(ft.Ports))
		w.line(2, "elements = {")
		for i, p := range ft.Ports {
			w.line(3, "%d : %d,", i, p)
		}
		w.line(2, "}")
		w.line(1, "}")
	}
}

func mergeMirror(cur, prev addrpool.FamilyTables) (keys []uint16, s2a map[uint16]netip.Addr, s2p map[uint16]uint16) {
	s2a, s2p = map[uint16]netip.Addr{}, map[uint16]uint16{}
	for _, ft := range []addrpool.FamilyTables{prev, cur} {
		for k, a := range ft.S2A {
			s2a[k] = a
			s2p[k] = ft.S2P[k]
		}
	}
	for k := range s2a {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return keys[a] < keys[b] })
	return keys, s2a, s2p
}

func writeRaw(w *writer, t Table, lanes []LaneTable, vs []famView) {
	w.line(1, "chain prerouting_raw {")
	w.line(2, "type filter hook prerouting priority raw; policy accept;")
	for _, l := range lanes {
		for _, f := range vs {
			base := fmt.Sprintf("%s daddr @pool%s udp dport %s", f.ip, f.suffix, portRange(l))
			fold := fmt.Sprintf("notrack %s daddr set %s udp dport set %d", f.ip, f.canonical, t.Listen)
			stage := "fold"
			if l.Cfg.Lane == addrpool.LaneMirror || l.Cfg.Lane == addrpool.LaneSpray {
				fold = fmt.Sprintf("update @peers%s { %s saddr%s } ", f.suffix, f.ip, peerKey(lanes, "saddr", "sport")) + fold
			}
			if l.Cfg.Lane == addrpool.LaneSpray {
				// A rule of its own: `update` leaves the rule when the set is full, and the
				// address and port pairs of a lane are many more than the set can hold.
				w.line(2, "%s update @seen_req%s { %s daddr . udp dport }", base, f.suffix, f.ip)
			}
			switch l.Cfg.Lane {
			case addrpool.LaneHop:
				if t.CtTimeout {
					w.line(2, `%s ct timeout set "hop_udp%s" counter comment "lucx hop %s"`, base, f.suffix, OwnerComment)
				}
			case addrpool.LaneMirror:
				w.line(2, `%s udp sport @s2a%s %s counter comment "lucx mirror %s %s"`, base, f.suffix, fold, stage, OwnerComment)
			default:
				w.line(2, `%s %s counter comment "lucx %s %s %s"`, base, fold, l.Cfg.Lane, stage, OwnerComment)
			}
		}
	}
	w.line(1, "}")
}

func writeNat(w *writer, t Table, lanes []LaneTable, vs []famView) {
	var rules []string
	for _, l := range lanes {
		if l.Cfg.Lane != addrpool.LaneHop && l.Cfg.Lane != addrpool.LaneMirror {
			continue
		}
		for _, f := range vs {
			protos := []string{"udp"}
			if l.Cfg.Lane == addrpool.LaneHop {
				protos = append(protos, "tcp")
			}
			for _, p := range protos {
				rules = append(rules, fmt.Sprintf(`%s daddr @pool%s %s dport %s counter dnat %s to %s comment "lucx %s %s"`,
					f.ip, f.suffix, p, portRange(l), f.ip, f.dnatTarget(t.Listen), l.Cfg.Lane, OwnerComment))
			}
		}
	}
	if len(rules) == 0 {
		return
	}
	w.line(1, "chain prerouting_nat {")
	w.line(2, "type nat hook prerouting priority dstnat; policy accept;")
	for _, r := range rules {
		w.line(2, "%s", r)
	}
	w.line(1, "}")
}

func writeOutput(w *writer, t Table, lanes []LaneTable, vs []famView) {
	w.line(1, "chain output_raw {")
	w.line(2, "type filter hook output priority raw; policy accept;")
	for _, f := range vs {
		from := fmt.Sprintf("%s saddr %s udp sport %d", f.ip, f.canonical, t.Listen)
		flow := ""
		if f.v6 {
			flow = " " + addrpool.NftClearFlowLabel
		}
		for _, l := range lanes {
			switch l.Cfg.Lane {
			case addrpool.LaneMirror:
				w.line(2, `%s %s daddr%s @peers%s udp dport @s2a%s notrack%s %s saddr set udp dport map @s2a%s udp sport set udp dport map @s2p%s counter comment "lucx mirror %s"`,
					from, f.ip, peerKey(lanes, "daddr", "dport"), f.suffix, f.suffix, flow, f.ip, f.suffix, f.suffix, OwnerComment)
			case addrpool.LaneSpray:
				d := addrpool.Derive(t.Spec, l.Cfg, l.Plan, l.Epoch)
				ft := d.V4
				if f.v6 {
					ft = d.V6
				}
				base := fmt.Sprintf("%s %s daddr @peers%s", from, f.ip, f.suffix)
				src := fmt.Sprintf("%s saddr set numgen random mod %d map @src_addrs%s udp sport set numgen random mod %d map @src_ports%s",
					f.ip, len(ft.Addrs), f.suffix, len(ft.Ports), f.suffix)
				// Counted apart from the rewrite, see writeRaw.
				w.line(2, "%s update @seen_rep%s { %s daddr . udp dport }", base, f.suffix, f.ip)
				// A reply to an address of a client pool is sent to a random address of that pool:
				// the original destination names the client, since the pool holds only its addresses.
				for _, cp := range t.ClientPools {
					n := len(clientPoolAddrs(cp, f.v6, l.Epoch))
					if n == 0 {
						continue
					}
					w.line(2, `%s %s daddr @cpool_%s%s notrack%s %s daddr set numgen random mod %d map @caddr_%s%s %s counter comment "lucx spray spray %s"`,
						base, f.ip, cp.Key, f.suffix, flow, f.ip, n, cp.Key, f.suffix, src, OwnerComment)
				}
				w.line(2, `%s notrack%s %s counter comment "lucx spray spray %s"`,
					base, flow, src, OwnerComment)
			}
		}
		if f.v6 && onlyFlowLanes(lanes) {
			w.line(2, `%s %s counter comment "lucx flowlabel %s"`, from, addrpool.NftClearFlowLabel, OwnerComment)
		}
	}
	w.line(1, "}")
}

// onlyFlowLanes is true when no lane rewrites the reply itself, so the flow label still has to be cleared.
func onlyFlowLanes(lanes []LaneTable) bool {
	for _, l := range lanes {
		if l.Cfg.Lane == addrpool.LaneSpray {
			return false
		}
	}
	return true
}

func hasSpray(lanes []LaneTable) bool {
	for _, l := range lanes {
		if l.Cfg.Lane == addrpool.LaneSpray {
			return true
		}
	}
	return false
}

// peerKey is the tail of the key expression of the peers set: a spray table keys on the address alone.
func peerKey(lanes []LaneTable, addr, port string) string {
	if hasSpray(lanes) {
		return ""
	}
	return " . udp " + port
}
