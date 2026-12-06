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
	if p.Format != FormatIptables {
		n = append(n, "Copy both files and run sh /etc/lucx/spray.sh install (or use the one-line installer): it sets up the firewall include or the systemd units, the refresh and rotation callers and the host firewall rule, and replaces the files of older installers. /etc/lucx/spray.sh --help lists its subcommands.")
	}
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
		every := fmt.Sprintf("%d", p.IntervalSec)
		if p.IntervalMaxSec > p.IntervalSec {
			every = fmt.Sprintf("%d-%d (a random time in the range)", p.IntervalSec, p.IntervalMaxSec)
		}
		n = append(n, fmt.Sprintf("The path changes every %s seconds: spray.sh rotate swaps it in the loaded table.", every))
	}
	return n
}

// addGlue adds the files a device needs: the rules, and the one script that installs, refreshes and
// rotates them (sh /etc/lucx/spray.sh install sets up uci or systemd, cron and the host firewall).
func addGlue(b *Bundle, p Params) {
	switch p.Format {
	case FormatOpenWrt, FormatNft:
		b.Files = append(b.Files,
			File{Path: "/etc/lucx/spray.nft", Content: b.Nft},
			File{Path: ScriptPath, Content: renderScript(p, b.Nft), Exec: true},
		)
	}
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
