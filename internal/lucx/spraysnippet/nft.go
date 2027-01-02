// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

type nw struct{ strings.Builder }

func (w *nw) l(ind int, f string, a ...any) {
	w.WriteString(strings.Repeat("    ", ind))
	fmt.Fprintf(&w.Builder, f, a...)
	w.WriteByte('\n')
}

// sessionOffset is the bit offset of the WireGuard receiver index in a data packet: the UDP header,
// the AWG 2.0 S4 pad and the 4-byte message type.
func sessionOffset(s4 int) int { return 64 + (4+s4)*8 }

func (p Params) pickExpr(mode addrpool.Mode, mod int, mapName string) string {
	switch mode {
	case addrpool.PickInterval:
		return fmt.Sprintf("numgen inc mod 1 map @%s", mapName)
	case addrpool.PickSession:
		return fmt.Sprintf("jhash @th,%d,32 mod %d map @%s", sessionOffset(p.S4), mod, mapName)
	}
	return fmt.Sprintf("numgen random mod %d map @%s", mod, mapName)
}

func (p Params) keyExpr(mode addrpool.Mode, mod int) string {
	switch mode {
	case addrpool.PickInterval:
		return "numgen inc mod 1"
	case addrpool.PickSession:
		return fmt.Sprintf("jhash @th,%d,32 mod %d", sessionOffset(p.S4), mod)
	}
	return fmt.Sprintf("numgen random mod %d", mod)
}

// mapDecl is the type line of a map keyed by the pick expression. nft 1.0 to 1.1 segfaults when it
// lists a map declared with typeof jhash, so the key is declared as the equally 32-bit integer numgen.
func (p Params) mapDecl(mode addrpool.Mode, mod int, val string) string {
	if mode == addrpool.PickSession {
		mode = addrpool.PickPacket
	}
	return fmt.Sprintf("typeof %s : %s", p.keyExpr(mode, mod), val)
}

// modulus is the number of map entries a pick mode needs.
func modulus(mode addrpool.Mode, n int) int {
	if mode == addrpool.PickInterval {
		return 1
	}
	return n
}

func elems(w *nw, items []string) {
	w.l(2, "elements = {")
	for i, it := range items {
		w.l(3, "%d : %s,", i, it)
	}
	w.l(2, "}")
}

func renderNft(p Params, mode addrpool.Mode) string {
	ft := p.tables()
	ip := p.ip()
	t := p.table()
	var w nw
	w.l(0, "# lucx-ui address pool rules: lane %s, pick %s, epoch %d", p.Lane, mode, p.Epoch)
	w.l(0, "add table inet %s", t)
	w.l(0, "delete table inet %s", t)
	w.l(0, "table inet %s {", t)
	w.l(1, "set pool {")
	w.l(2, "type %s_addr", map[bool]string{true: "ipv6", false: "ipv4"}[p.V6])
	w.l(2, "flags interval")
	w.l(2, "elements = { %s }", prefixList(p))
	w.l(1, "}")
	if p.Lane == addrpool.LaneSpray {
		clientPoolData(&w, p)
		diagSets(&w, p)
	}

	match := fmt.Sprintf("%s daddr %s udp dport %d", ip, p.canonical(), p.ServerPort)
	if p.ClientListen > 0 {
		match += fmt.Sprintf(" udp sport %d", p.ClientListen)
	}
	flow := ""
	if p.V6 {
		flow = " " + addrpool.NftClearFlowLabel
	}
	wan := ""
	if p.WanDev != "" {
		wan = fmt.Sprintf(`iifname "%s" `, p.WanDev)
	}
	var out, nat, pre []string
	switch p.Lane {
	case addrpool.LaneMirror:
		keys, s2a, s2p := mirrorMaps(ft)
		mod := len(keys)
		w.l(1, "map s2a {")
		w.l(2, "typeof udp sport : %s daddr", ip)
		w.l(2, "elements = {")
		for _, k := range keys {
			w.l(3, "%d : %s,", k, s2a[k])
		}
		w.l(2, "}")
		w.l(1, "}")
		w.l(1, "map s2p {")
		w.l(2, "typeof udp sport : udp dport")
		w.l(2, "elements = {")
		for _, k := range keys {
			w.l(3, "%d : %d,", k, s2p[k])
		}
		w.l(2, "}")
		w.l(1, "}")
		w.l(1, "map pick {")
		w.l(2, "typeof numgen random mod %d : udp sport", mod)
		items := make([]string, len(keys))
		for i, k := range keys {
			items[i] = fmt.Sprint(k)
		}
		elems(&w, items)
		w.l(1, "}")
		out = append(out, fmt.Sprintf(`%s notrack%s udp sport set numgen random mod %d map @pick %s daddr set udp sport map @s2a udp dport set udp sport map @s2p counter comment "lucx mirror output"`,
			match, flow, mod, ip))
		pre = append(pre, fmt.Sprintf(`%s%s saddr @pool udp sport %d-%d udp dport @s2a notrack %s saddr set %s udp sport set %d%s counter comment "lucx mirror fold"`,
			wan, ip, p.Cfg.PortStart, p.Cfg.PortEnd, ip, p.canonical(), p.ServerPort, dportBack(p)))
	case addrpool.LaneHop:
		n := modulus(mode, len(ft.Addrs))
		w.l(1, "map targets {")
		w.l(2, "%s", p.mapDecl(mode, n, ip+" daddr . udp dport"))
		var items []string
		for i := 0; i < n; i++ {
			items = append(items, fmt.Sprintf("%s . %d", ft.Addrs[(i+p.off(mode))%len(ft.Addrs)], hopPort(ft, p, i+p.off(mode))))
		}
		elems(&w, items)
		w.l(1, "}")
		nat = append(nat, fmt.Sprintf(`%s counter dnat %s addr . port to %s map @targets comment "lucx hop output"`, match, ip, p.keyExpr(mode, n)))
	default:
		na, nd := modulus(mode, len(ft.Addrs)), modulus(mode, len(ft.Ports))
		w.l(1, "map dst_addrs {")
		w.l(2, "%s", p.mapDecl(mode, na, ip+" daddr"))
		items := make([]string, na)
		for i := range items {
			items[i] = ft.Addrs[(i+p.off(mode))%len(ft.Addrs)].String()
		}
		elems(&w, items)
		w.l(1, "}")
		w.l(1, "map dst_ports {")
		w.l(2, "%s", p.mapDecl(mode, nd, "udp dport"))
		items = make([]string, nd)
		for i := range items {
			items[i] = fmt.Sprint(ft.Ports[(i+p.off(mode))%len(ft.Ports)])
		}
		elems(&w, items)
		w.l(1, "}")
		rule := fmt.Sprintf("%s notrack%s %s daddr set %s udp dport set %s", match, flow, ip, p.pickExpr(mode, na, "dst_addrs"), p.pickExpr(mode, nd, "dst_ports"))
		seen := ""
		if p.Lane == addrpool.LaneSpray {
			ports := clientSprayPorts(p, p.Epoch)
			w.l(1, "map src_ports {")
			w.l(2, "typeof numgen random mod %d : udp sport", len(ports))
			items = make([]string, len(ports))
			for i, v := range ports {
				items[i] = fmt.Sprint(v)
			}
			elems(&w, items)
			w.l(1, "}")
			// Replies come back to the last source port the server saw: this epoch's or the previous one's.
			w.l(1, "set sports {")
			w.l(2, "type inet_service")
			w.l(2, "elements = { %s }", strings.Join(portStrings(append(append([]uint16{}, ports...), clientSprayPorts(p, max(p.Epoch-1, 1))...)), ", "))
			w.l(1, "}")
			rule += fmt.Sprintf(" udp sport set numgen random mod %d map @src_ports", len(ports))
			if addrs := clientPoolAddrs(p); len(addrs) > 0 {
				rule += fmt.Sprintf(" %s saddr set numgen random mod %d map @csrc", ip, len(addrs))
			}
			// Last, after the counter: `update` leaves the rule when the set is full.
			seen = fmt.Sprintf(" update @seen_req { %s daddr . udp dport }", ip)
			fold := ""
			if p.ClientPool != nil {
				// The reply is addressed to an address of the client pool: return it to the address the socket owns.
				fold = fmt.Sprintf(" %s daddr set %s", ip, p.ClientPool.Main)
			}
			// The count has a rule of its own: a full set must not stop the rewrite below it.
			from := fmt.Sprintf("%s%s saddr @pool udp sport %d-%d udp dport @sports", wan, ip, p.Cfg.PortStart, p.Cfg.PortEnd)
			pre = append(pre, fmt.Sprintf("%s update @seen_rep { %s saddr . udp sport }", from, ip),
				fmt.Sprintf(`%s notrack %s saddr set %s udp sport set %d%s%s counter comment "lucx spray fold"`,
					from, ip, p.canonical(), p.ServerPort, dportBack(p), fold))
		} else {
			pre = append(pre, fmt.Sprintf(`%s%s saddr %s udp sport %d notrack counter comment "lucx canonical fold"`, wan, ip, p.canonical(), p.ServerPort))
		}
		out = append(out, rule+" counter"+seen+` comment "lucx `+string(p.Lane)+` output"`)
		if mode == addrpool.PickInterval {
			writeRotation(&w, p, ft)
		}
	}
	if len(out) > 0 {
		w.l(1, "chain output {")
		w.l(2, "type filter hook output priority raw; policy accept;")
		for _, r := range out {
			w.l(2, "%s", r)
		}
		w.l(1, "}")
	}
	if len(nat) > 0 {
		w.l(1, "chain output_nat {")
		w.l(2, "type nat hook output priority -100; policy accept;")
		for _, r := range nat {
			w.l(2, "%s", r)
		}
		w.l(1, "}")
	}
	if len(pre) > 0 {
		w.l(1, "chain prerouting {")
		w.l(2, "type filter hook prerouting priority raw; policy accept;")
		for _, r := range pre {
			w.l(2, "%s", r)
		}
		w.l(1, "}")
	}
	w.l(0, "}")
	return w.String()
}

func dportBack(p Params) string {
	if p.ClientListen > 0 {
		return fmt.Sprintf(" udp dport set %d", p.ClientListen)
	}
	return ""
}

func hopPort(ft addrpool.FamilyTables, p Params, i int) uint16 {
	if len(ft.Ports) == 0 {
		return uint16(p.Cfg.PortStart)
	}
	return ft.Ports[i%len(ft.Ports)]
}

// clientSprayPorts are the source ports a spray client picks from: the client range when the lane has one.
func clientSprayPorts(p Params, epoch int) []uint16 {
	cfg := p.Cfg
	if cfg.ClientPortEnd <= cfg.ClientPortStart {
		cfg.ClientPortStart, cfg.ClientPortEnd = 49152, 49152+1023
	}
	lo, hi := addrpool.ClientHalf(cfg, epoch)
	n := p.Plan.ClientPorts
	if n <= 0 {
		n = 64
	}
	span := hi - lo + 1
	if n > span {
		n = span
	}
	out := make([]uint16, n)
	for i := range out {
		out[i] = uint16(lo + i*span/n)
	}
	return out
}

// clientPoolSpec is the normalized client pool both sides derive the same addresses from.
func (p Params) clientPoolSpec() addrpool.Spec {
	if p.ClientPool == nil {
		return addrpool.Spec{}
	}
	return addrpool.ClientPoolSpec(p.ClientPool.Prefixes)
}

func clientPoolAddrs(p Params) []netip.Addr {
	if p.ClientPool == nil {
		return nil
	}
	return addrpool.ClientPoolAddrs(p.clientPoolSpec(), p.V6, p.Epoch)
}

// clientPoolData declares the client pool and the random source address map.
func clientPoolData(w *nw, p Params) {
	if p.ClientPool == nil {
		return
	}
	spec := p.clientPoolSpec()
	ps := spec.Family(p.V6).Prefixes
	addrs := clientPoolAddrs(p)
	if len(ps) == 0 || len(addrs) == 0 {
		return
	}
	w.l(1, "set cpool {")
	w.l(2, "type %s_addr", map[bool]string{true: "ipv6", false: "ipv4"}[p.V6])
	w.l(2, "flags interval")
	vals := make([]string, len(ps))
	for i, x := range ps {
		vals[i] = x.String()
	}
	w.l(2, "elements = { %s }", strings.Join(vals, ", "))
	w.l(1, "}")
	w.l(1, "map csrc {")
	w.l(2, "typeof numgen random mod %d : %s saddr", len(addrs), p.ip())
	items := make([]string, len(addrs))
	for i, a := range addrs {
		items[i] = a.String()
	}
	elems(w, items)
	w.l(1, "}")
}

// diagSets are the dynamic sets the --diag output counts: distinct request destinations
// and reply sources seen in the last ten minutes.
func diagSets(w *nw, p Params) {
	for _, name := range []string{"seen_req", "seen_rep"} {
		w.l(1, "set %s {", name)
		w.l(2, "type %s_addr . inet_service", map[bool]string{true: "ipv6", false: "ipv4"}[p.V6])
		w.l(2, "flags dynamic,timeout")
		w.l(2, "timeout 10m")
		w.l(2, "size 65536")
		w.l(1, "}")
	}
}

func portStrings(ports []uint16) []string {
	seen := map[uint16]bool{}
	var out []string
	for _, v := range ports {
		if !seen[v] {
			seen[v] = true
			out = append(out, fmt.Sprint(v))
		}
	}
	return out
}

func mirrorMaps(ft addrpool.FamilyTables) (keys []uint16, s2a map[uint16]netip.Addr, s2p map[uint16]uint16) {
	for k := range ft.S2A {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return keys[a] < keys[b] })
	return keys, ft.S2A, ft.S2P
}

// writeRotation stores every address and port of the epoch inside the table, so rotate.sh reads them from
// the loaded rules and a refetched table can never be paired with stale lists.
func writeRotation(w *nw, p Params, ft addrpool.FamilyTables) {
	typ := map[bool]string{true: "ipv6_addr", false: "ipv4_addr"}[p.V6]
	w.l(1, "map rot_a {")
	w.l(2, "type inet_service : %s", typ)
	items := make([]string, len(ft.Addrs))
	for i, a := range ft.Addrs {
		items[i] = a.String()
	}
	elems(w, items)
	w.l(1, "}")
	w.l(1, "map rot_p {")
	w.l(2, "type inet_service : inet_service")
	items = make([]string, len(ft.Ports))
	for i, v := range ft.Ports {
		items[i] = fmt.Sprint(v)
	}
	elems(w, items)
	w.l(1, "}")
	w.l(1, "map rot_n {")
	w.l(2, "type inet_service : inet_service")
	elems(w, []string{fmt.Sprint(len(ft.Addrs)), fmt.Sprint(len(ft.Ports))})
	w.l(1, "}")
}
