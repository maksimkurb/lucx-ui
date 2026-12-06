// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

func notes(p Params) []string {
	n := []string{"The rules live in their own nft table and never touch the router's firewall chains."}
	if p.Pick == addrpool.PickSession && p.Lane != addrpool.LaneHop {
		n = append(n, "spray.fallback.nft is for an nft that cannot hash the session: it holds one fixed path until you load it again. Use pick interval to rotate on a router.")
	}
	if p.Format != FormatOpenWrt && p.Lane != addrpool.LaneHop {
		n = append(n, fmt.Sprintf("Replies are untracked. A host firewall that drops everything but established traffic (ufw, firewalld) needs an accept rule for UDP from %s port %d (the installer adds it for ufw, firewalld and iptables).", p.canonical(), p.ServerPort))
	}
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
uci set firewall.lucx_spray.family='%s'
uci set firewall.lucx_spray.src_ip='%s'
uci set firewall.lucx_spray.src_port='%d'
%suci set firewall.lucx_spray.target='ACCEPT'
uci commit firewall
/etc/init.d/firewall reload
%s`, map[bool]string{true: "ipv6", false: "ipv4"}[p.V6], p.canonical(), p.ServerPort, destPortLine(p), cronLines(p)), Exec: true},
		)
		if p.FetchURL != "" {
			b.Files = append(b.Files, File{Path: "/etc/lucx/refresh.sh", Content: refreshScript(p), Exec: true},
				File{Path: "/etc/lucx/pool.sh", Content: poolScript(), Exec: true})
		}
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
				File{Path: "/etc/lucx/refresh.sh", Content: refreshScript(p), Exec: true},
				File{Path: "/etc/lucx/pool.sh", Content: poolScript(), Exec: true},
				File{Path: "/etc/systemd/system/lucx-spray.service", Content: "[Unit]\nDescription=Refresh lucx spray rules\n\n[Service]\nType=oneshot\nExecStart=/etc/lucx/refresh.sh\n"},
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
// The lists are read from the loaded table, so a refetched table brings its own addresses.
func rotateScript(p Params) string {
	t := p.table()
	var w strings.Builder
	fmt.Fprintf(&w, "#!/bin/sh\n# lucx-ui: rotate the path every %d seconds.\nslot=$(( $(date +%%s) / %d ))\n", p.IntervalSec, p.IntervalSec)
	// -n keeps ports numeric; the output is joined to one line so both the one-line and the wrapped
	// forms of nft 1.0.x and 1.1.x parse the same way.
	fmt.Fprintf(&w, "get() { nft -n get element inet %s \"$1\" \"{ $2 }\" 2>/dev/null | tr '\\n\\t' '  ' | sed -n 's/.*elements = {[[:space:]]*[0-9][0-9]*[[:space:]]*:[[:space:]]*\\([^[:space:],}]*\\).*/\\1/p'; }\n", t)
	w.WriteString("na=$(get rot_n 0); np=$(get rot_n 1)\n[ -n \"$na\" ] && [ -n \"$np\" ] || exit 1\n")
	w.WriteString("a=$(get rot_a $(( slot % na ))); p=$(get rot_p $(( slot % np )))\n[ -n \"$a\" ] && [ -n \"$p\" ] || exit 1\n")
	w.WriteString("nft -f - <<EOF\n")
	fmt.Fprintf(&w, "flush map inet %s dst_addrs\nadd element inet %s dst_addrs { 0 : $a }\n", t, t)
	fmt.Fprintf(&w, "flush map inet %s dst_ports\nadd element inet %s dst_ports { 0 : $p }\n", t, t)
	w.WriteString("EOF\n")
	return w.String()
}

// cronLines makes a router refetch the rules from the subscription server, which tracks pool and epoch changes.
func cronLines(p Params) string {
	if p.FetchURL == "" {
		return ""
	}
	return `( crontab -l 2>/dev/null | grep -v lucx-spray; echo "*/10 * * * * /etc/lucx/refresh.sh # lucx-spray" ) | crontab -
/etc/init.d/cron enable
/etc/init.d/cron restart
`
}

// laneBaseURL drops the client pool parameters from a lane URL: the router adds its own.
func laneBaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Del("clientPool")
	q.Del("clientMain")
	u.RawQuery = q.Encode()
	return u.String()
}

func destPortLine(p Params) string {
	if p.ClientListen > 0 {
		return fmt.Sprintf("uci set firewall.lucx_spray.dest_port='%d'\n", p.ClientListen)
	}
	return ""
}

// refreshScript loads rules only after nft -c accepts the download, which lives in /tmp (RAM) so a
// router with flash storage is not written to every few minutes. /etc/lucx/spray.nft, the copy loaded
// at boot, is rewritten only when the rules really change. The URL carries the subscription id, so
// curl reads it from stdin and keeps it out of the process list. The client pool, when enabled, is
// detected again on every run and appended to the URL.
func refreshScript(p Params) string {
	base := laneBaseURL(p.FetchURL)
	return fmt.Sprintf(`#!/bin/sh
tmp=/tmp/lucx-spray.nft.new
[ -r /etc/lucx/pool.sh ] && . /etc/lucx/pool.sh
q=''
if lucx_pool_detect; then
    q="&clientPool=$LUCX_POOLS&clientMain=$LUCX_MAIN"
    lucx_announce || true
fi
url="%s$q"
if command -v curl >/dev/null 2>&1; then
    printf 'url = "%%s"\n' "$url" | curl -fsS -K - -o "$tmp"
else
    wget -qO "$tmp" "$url"
fi || { rm -f "$tmp"; exit 1; }
nft -c -f "$tmp" || { rm -f "$tmp"; exit 1; }
if [ "$(md5sum < "$tmp")" != "$(md5sum < /etc/lucx/spray.nft 2>/dev/null)" ]; then
    cp "$tmp" /etc/lucx/.spray.nft.new && mv /etc/lucx/.spray.nft.new /etc/lucx/spray.nft
fi
nft -f "$tmp"
rc=$?
rm -f "$tmp"
exit $rc
`, base)
}
