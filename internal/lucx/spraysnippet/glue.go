// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"fmt"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

func notes(p Params) []string {
	n := []string{"The rules live in their own nft table and never touch the router's firewall chains."}
	switch p.Lane {
	case addrpool.LaneSpray, addrpool.LaneCanonical, addrpool.LaneMirror:
		n = append(n, "Replies arrive from pool addresses with no conntrack entry, so the rules fold them back without tracking.")
	}
	if p.Pick == addrpool.PickSession {
		n = append(n, "Session pick hashes the WireGuard receiver index; spray.fallback.nft (interval pick) is provided in case your nft cannot load it.")
	}
	if p.Pick == addrpool.PickInterval {
		n = append(n, fmt.Sprintf("The path changes every %d seconds: the timer script reloads the table.", p.IntervalSec))
	}
	return n
}

func addGlue(b *Bundle, p Params) {
	t := p.table()
	switch p.Format {
	case FormatOpenWrt:
		b.Files = append(b.Files,
			File{Path: "/etc/lucx/spray.nft", Content: b.Nft},
			File{Path: "/etc/lucx/uci.sh", Content: fmt.Sprintf(`#!/bin/sh
# Load the rules in their own table after fw4, and accept the untracked pool replies on the WAN zone.
uci -q delete firewall.lucx_spray_inc
uci set firewall.lucx_spray_inc=include
uci set firewall.lucx_spray_inc.type='nftables'
uci set firewall.lucx_spray_inc.path='/etc/lucx/spray.nft'
uci set firewall.lucx_spray_inc.position='ruleset-post'
uci -q delete firewall.lucx_spray
uci set firewall.lucx_spray=rule
uci set firewall.lucx_spray.name='lucx-spray-replies'
uci set firewall.lucx_spray.src='wan'
uci set firewall.lucx_spray.proto='udp'
uci set firewall.lucx_spray.src_port='%d'
uci set firewall.lucx_spray.target='ACCEPT'
uci commit firewall
/etc/init.d/firewall reload
%s`, p.ServerPort, cronLines(p)), Exec: true},
		)
		if p.Pick == addrpool.PickInterval {
			b.Files = append(b.Files, File{Path: "/etc/lucx/rotate.sh", Content: rotateScript(p), Exec: true},
				File{Path: "/etc/init.d/lucx-spray", Content: procd(p), Exec: true})
		}
	case FormatNft:
		b.Files = append(b.Files, File{Path: "/etc/lucx/spray.nft", Content: b.Nft})
		if p.Pick == addrpool.PickInterval {
			b.Files = append(b.Files,
				File{Path: "/etc/lucx/rotate.sh", Content: rotateScript(p), Exec: true},
				File{Path: "/etc/systemd/system/lucx-rotate.service", Content: "[Unit]\nDescription=Rotate lucx spray path\n\n[Service]\nType=oneshot\nExecStart=/etc/lucx/rotate.sh\n"},
				File{Path: "/etc/systemd/system/lucx-rotate.timer", Content: fmt.Sprintf("[Unit]\nDescription=Rotate lucx spray path\n\n[Timer]\nOnBootSec=5\nOnUnitActiveSec=%ds\nAccuracySec=1s\n\n[Install]\nWantedBy=timers.target\n", p.IntervalSec)},
			)
		}
		if p.FetchURL != "" {
			b.Files = append(b.Files,
				File{Path: "/etc/systemd/system/lucx-spray.service", Content: fmt.Sprintf("[Unit]\nDescription=Refresh lucx spray rules\n\n[Service]\nType=oneshot\nExecStart=/bin/sh -c \"curl -fsS '%s' -o /etc/lucx/spray.nft && nft -f /etc/lucx/spray.nft\"\n", p.FetchURL)},
				File{Path: "/etc/systemd/system/lucx-spray.timer", Content: "[Unit]\nDescription=Refresh lucx spray rules\n\n[Timer]\nOnBootSec=30\nOnUnitActiveSec=10min\n\n[Install]\nWantedBy=timers.target\n"},
			)
		}
	}
	_ = t
}

func procd(p Params) string {
	return fmt.Sprintf(`#!/bin/sh /etc/rc.common
START=99
USE_PROCD=1
start_service() {
    procd_open_instance
    procd_set_param command /bin/sh -c '/etc/lucx/rotate.sh; while sleep %d; do /etc/lucx/rotate.sh; done'
    procd_set_param respawn
    procd_close_instance
}
`, p.IntervalSec)
}

// renderIptables covers lane hop only: iptables can pick a path per connection, never per packet.
func renderIptables(p Params) Bundle {
	ft := p.tables()
	bin, ipt := "iptables", "iptables"
	if p.V6 {
		bin, ipt = "ip6tables", "ip6tables"
	}
	var w strings.Builder
	w.WriteString("#!/bin/sh\n# lucx-ui address pool rules for iptables: one path per connection.\n")
	fmt.Fprintf(&w, "%s -t nat -N LUCX_SPRAY 2>/dev/null || %s -t nat -F LUCX_SPRAY\n", bin, bin)
	n := len(ft.Addrs)
	for i, a := range ft.Addrs {
		port := hopPort(ft, p, i)
		if i < n-1 {
			fmt.Fprintf(&w, "%s -t nat -A LUCX_SPRAY -m statistic --mode nth --every %d --packet 0 -j DNAT --to-destination %s\n", ipt, n-i, dest(p, a.String(), port))
		} else {
			fmt.Fprintf(&w, "%s -t nat -A LUCX_SPRAY -j DNAT --to-destination %s\n", ipt, dest(p, a.String(), port))
		}
	}
	fmt.Fprintf(&w, "%s -t nat -C OUTPUT -d %s -p udp --dport %d -j LUCX_SPRAY 2>/dev/null || %s -t nat -A OUTPUT -d %s -p udp --dport %d -j LUCX_SPRAY\n",
		ipt, p.canonical(), p.ServerPort, ipt, p.canonical(), p.ServerPort)
	return Bundle{
		Files: []File{{Path: "/etc/lucx/spray-iptables.sh", Content: w.String(), Exec: true}},
		Notes: []string{"iptables chooses a new path only for a new connection (conntrack); it cannot pick per packet or fold replies statelessly. Use nftables for that."},
	}
}

func dest(p Params, addr string, port uint16) string {
	if p.V6 {
		return fmt.Sprintf("[%s]:%d", addr, port)
	}
	return fmt.Sprintf("%s:%d", addr, port)
}

// rotateScript swaps the one-element maps of an interval pick atomically, one list index per time slot.
func rotateScript(p Params) string {
	ft := p.tables()
	ip := p.ip()
	t := p.table()
	var addrs, ports, pairs []string
	for i := range ft.Addrs {
		addrs = append(addrs, ft.Addrs[i].String())
	}
	for _, x := range ft.Ports {
		ports = append(ports, fmt.Sprint(x))
	}
	for i := range ft.Addrs {
		pairs = append(pairs, fmt.Sprintf("%s . %d", ft.Addrs[i], hopPort(ft, p, i)))
	}
	var w strings.Builder
	fmt.Fprintf(&w, "#!/bin/sh\n# lucx-ui: rotate the path every %d seconds (epoch %d).\nslot=$(( $(date +%%s) / %d ))\n", p.IntervalSec, p.Epoch, p.IntervalSec)
	w.WriteString("pick() { n=$1; shift; shift $(( slot % n )); echo \"$1\"; }\n")
	fmt.Fprintf(&w, "nft -f - <<EOF\n")
	if p.Lane == addrpool.LaneHop {
		fmt.Fprintf(&w, "flush map inet %s targets\nadd element inet %s targets { 0 : $(pick %d %s) }\n", t, t, len(pairs), strings.Join(quoteAll(pairs), " "))
	} else {
		fmt.Fprintf(&w, "flush map inet %s dst_addrs\nadd element inet %s dst_addrs { 0 : $(pick %d %s) }\n", t, t, len(addrs), strings.Join(addrs, " "))
		fmt.Fprintf(&w, "flush map inet %s dst_ports\nadd element inet %s dst_ports { 0 : $(pick %d %s) }\n", t, t, len(ports), strings.Join(ports, " "))
	}
	w.WriteString("EOF\n")
	_ = ip
	return w.String()
}

func quoteAll(s []string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = "'" + v + "'"
	}
	return out
}

// cronLines makes a router refetch the rules from the subscription server, which tracks pool and epoch changes.
func cronLines(p Params) string {
	if p.FetchURL == "" {
		return ""
	}
	return fmt.Sprintf(`( crontab -l 2>/dev/null | grep -v lucx-spray; echo "*/10 * * * * wget -qO /etc/lucx/spray.nft '%s' && nft -f /etc/lucx/spray.nft # lucx-spray" ) | crontab -
/etc/init.d/cron enable
/etc/init.d/cron restart
`, p.FetchURL)
}
