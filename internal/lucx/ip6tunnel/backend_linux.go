//go:build linux

// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package ip6tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"github.com/mhsanaei/3x-ui/v3/internal/config"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// ProbeTarget is pinged from a pool address to prove the prefix routes out.
var ProbeTarget = netip.MustParseAddr("2606:4700:4700::1111")

type linuxBackend struct {
	mu   sync.Mutex
	fps  map[int]string
	cfgs map[int]Config
	lo   map[netip.Addr]bool
	// statePath remembers the addresses this process put on lo, so a restart removes only those.
	statePath string
	saved     string
	mkLink    func(c Config) (netlink.Link, error)
}

func newBackend() backend {
	b := &linuxBackend{fps: map[int]string{}, cfgs: map[int]Config{}, lo: map[netip.Addr]bool{}}
	b.mkLink = createLink
	b.statePath = filepath.Join(config.GetDBFolderPath(), "ip6tunnel-lo.json")
	b.loadLo()
	return b
}

func (b *linuxBackend) loadLo() {
	raw, err := os.ReadFile(b.statePath)
	if err != nil {
		return
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return
	}
	for _, s := range list {
		if a, err := netip.ParseAddr(s); err == nil {
			b.lo[a] = true
		}
	}
	b.saved = string(raw)
}

func (b *linuxBackend) saveLo() {
	list := make([]string, 0, len(b.lo))
	for a := range b.lo {
		list = append(list, a.String())
	}
	sort.Strings(list)
	raw, _ := json.Marshal(list)
	if string(raw) == b.saved {
		return
	}
	b.saved = string(raw)
	if err := os.WriteFile(b.statePath, raw, 0o600); err != nil {
		logger.Warningf("ip6tunnel: remember lo addresses: %v", err)
	}
}

func ipOf(s string) net.IP {
	if a, err := netip.ParseAddr(s); err == nil {
		return net.IP(a.AsSlice())
	}
	return nil
}

func createLink(c Config) (netlink.Link, error) {
	attrs := netlink.LinkAttrs{Name: IfName(c.ID), MTU: c.Mtu}
	remote, local := ipOf(c.Remote), ipOf(c.Local)
	var l netlink.Link
	switch c.Type {
	case "sit":
		l = &netlink.Sittun{LinkAttrs: attrs, Remote: remote, Local: local, Ttl: uint8(c.Ttl), PMtuDisc: 1}
	case "gre":
		l = &netlink.Gretun{LinkAttrs: attrs, Remote: remote, Local: local, Ttl: uint8(c.Ttl), PMtuDisc: 1}
	case "ip6gre":
		l = &netlink.Gretun{LinkAttrs: attrs, Remote: remote, Local: local, Ttl: uint8(c.Ttl)}
	case "wireguard":
		l = &netlink.Wireguard{LinkAttrs: attrs}
	default:
		return nil, fmt.Errorf("tunnel type %q has no interface", c.Type)
	}
	if err := netlink.LinkAdd(l); err != nil {
		return nil, err
	}
	return netlink.LinkByName(attrs.Name)
}

func linkMatches(l netlink.Link, c Config) bool {
	if l.Attrs().MTU != c.Mtu {
		return false
	}
	switch v := l.(type) {
	case *netlink.Sittun:
		return v.Remote.Equal(ipOf(c.Remote)) && int(v.Ttl) == c.Ttl && (c.Local == "auto" || v.Local.Equal(ipOf(c.Local)))
	case *netlink.Gretun:
		return v.Remote.Equal(ipOf(c.Remote)) && int(v.Ttl) == c.Ttl && (c.Local == "auto" || v.Local.Equal(ipOf(c.Local)))
	case *netlink.Wireguard:
		return c.Type == "wireguard"
	}
	return false
}

func (b *linuxBackend) ensure(c Config) (netip.Addr, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfgs[c.ID] = c
	var link netlink.Link
	if c.HasLink() {
		l, err := b.ensureLink(c)
		if err != nil {
			return netip.Addr{}, err
		}
		link = l
		if err := b.ensureAddrs(link, c); err != nil {
			return netip.Addr{}, err
		}
		if err := ensureRoute(link, c); err != nil {
			return netip.Addr{}, err
		}
	}
	if err := ensureRules(c); err != nil {
		return netip.Addr{}, err
	}
	return localV4(c), nil
}

func (b *linuxBackend) ensureLink(c Config) (netlink.Link, error) {
	name := IfName(c.ID)
	link, err := netlink.LinkByName(name)
	var notFound netlink.LinkNotFoundError
	if err != nil && !errors.As(err, &notFound) {
		return nil, err
	}
	fp := c.Fingerprint()
	if link != nil && b.fps[c.ID] != fp && !linkMatches(link, c) {
		if err := netlink.LinkDel(link); err != nil {
			return nil, err
		}
		link = nil
	}
	fresh := link == nil
	if fresh {
		if link, err = b.mkLink(c); err != nil {
			return nil, fmt.Errorf("create %s: %w", name, err)
		}
	}
	if c.Type == "wireguard" && (fresh || b.fps[c.ID] != fp) {
		if err := configureWireguard(name, c); err != nil {
			return nil, err
		}
	}
	b.fps[c.ID] = fp
	if err := netlink.LinkSetMTU(link, c.Mtu); err != nil {
		return nil, err
	}
	return link, netlink.LinkSetUp(link)
}

// wgCommand is one `wg` call; secrets travel on stdin so they never show in the process list.
type wgCommand struct {
	args  []string
	stdin string
}

// wireguardCommands builds the calls that configure the broker as the interface's only peer.
func wireguardCommands(name string, c Config) ([]wgCommand, error) {
	endpoint, err := wgEndpoint(c.Remote)
	if err != nil {
		return nil, err
	}
	base := wgCommand{
		args: []string{
			"set", name, "private-key", "/dev/stdin", "listen-port", strconv.Itoa(c.WgListenPort),
			"peer", c.WgPeerPublicKey, "endpoint", endpoint, "allowed-ips", "::/0,0.0.0.0/0",
			"persistent-keepalive", strconv.Itoa(c.WgKeepalive),
		},
		stdin: c.WgPrivateKey + "\n",
	}
	psk := wgCommand{args: []string{"set", name, "peer", c.WgPeerPublicKey, "preshared-key", "/dev/null"}}
	if c.WgPresharedKey != "" {
		// /dev/null clears a key left by an earlier config of the same interface.
		psk = wgCommand{args: []string{"set", name, "peer", c.WgPeerPublicKey, "preshared-key", "/dev/stdin"}, stdin: c.WgPresharedKey + "\n"}
	}
	return []wgCommand{base, psk}, nil
}

func wgEndpoint(remote string) (string, error) {
	host, port, err := net.SplitHostPort(remote)
	if err != nil {
		return "", fmt.Errorf("wireguard endpoint %q: %w", remote, err)
	}
	return net.JoinHostPort(host, port), nil
}

func configureWireguard(name string, c Config) error {
	cmds, err := wireguardCommands(name, c)
	if err != nil {
		return err
	}
	for _, w := range cmds {
		if err := runWg(w); err != nil {
			return fmt.Errorf("wg set %s: %w", name, err)
		}
	}
	return nil
}

func runWg(w wgCommand) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wg", w.args...)
	cmd.Stdin = strings.NewReader(w.stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (b *linuxBackend) ensureAddrs(link netlink.Link, c Config) error {
	var want []netip.Prefix
	if c.InnerLocal.IsValid() {
		want = append(want, c.InnerLocal)
	}
	for _, a := range c.Canonicals {
		want = append(want, netip.PrefixFrom(a, a.BitLen()))
	}
	keep := map[netip.Addr]bool{}
	for _, p := range want {
		keep[p.Addr()] = true
		addr := &netlink.Addr{IPNet: &net.IPNet{IP: net.IP(p.Addr().AsSlice()), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())}, Flags: unix.IFA_F_NODAD}
		if err := netlink.AddrReplace(link, addr); err != nil {
			return fmt.Errorf("address %s: %w", p, err)
		}
	}
	// The link belongs to the panel: a canonical address of an earlier config must not stay on it.
	have, _ := netlink.AddrList(link, netlink.FAMILY_V6)
	for _, a := range have {
		ip, ok := netip.AddrFromSlice(a.IP)
		if ok && ip.IsGlobalUnicast() && !keep[ip] {
			_ = netlink.AddrDel(link, &a)
		}
	}
	return nil
}

func ensureRoute(link netlink.Link, c Config) error {
	r := &netlink.Route{
		LinkIndex: link.Attrs().Index, Table: c.Table, Protocol: RouteProto, Family: netlink.FAMILY_V6,
		Dst: &net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)}, Scope: netlink.SCOPE_UNIVERSE,
	}
	if c.InnerRemote.IsValid() {
		r.Gw = net.IP(c.InnerRemote.AsSlice())
	}
	if err := netlink.RouteReplace(r); err != nil {
		return fmt.Errorf("default route in table %d: %w", c.Table, err)
	}
	return nil
}

func ruleSources(c Config) []*net.IPNet {
	var out []*net.IPNet
	for _, p := range c.Prefixes {
		out = append(out, &net.IPNet{IP: net.IP(p.Addr().AsSlice()), Mask: net.CIDRMask(p.Bits(), 128)})
	}
	if c.InnerLocal.IsValid() {
		a := c.InnerLocal.Addr()
		out = append(out, &net.IPNet{IP: net.IP(a.AsSlice()), Mask: net.CIDRMask(128, 128)})
	}
	return out
}

func ensureRules(c Config) error {
	if !c.HasLink() {
		return nil
	}
	have, err := netlink.RuleList(netlink.FAMILY_V6)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, src := range ruleSources(c) {
		keep[src.String()] = true
	}
	present := map[string]bool{}
	for _, r := range have {
		if r.Protocol != RouteProto || r.Table != c.Table {
			continue
		}
		if r.Src != nil && keep[r.Src.String()] && r.Priority == c.Prio {
			present[r.Src.String()] = true
			continue
		}
		rr := r
		_ = netlink.RuleDel(&rr)
	}
	for _, src := range ruleSources(c) {
		if present[src.String()] {
			continue
		}
		r := netlink.NewRule()
		r.Family, r.Src, r.Table, r.Priority, r.Protocol = netlink.FAMILY_V6, src, c.Table, c.Prio, RouteProto
		if err := netlink.RuleAdd(r); err != nil {
			return fmt.Errorf("rule from %s: %w", src, err)
		}
	}
	return nil
}

func localV4(c Config) netip.Addr {
	if c.Type != "sit" && c.Type != "gre" {
		return netip.Addr{}
	}
	if a, err := netip.ParseAddr(c.Local); err == nil {
		return a
	}
	routes, err := netlink.RouteGet(ipOf(c.Remote))
	if err != nil || len(routes) == 0 {
		return netip.Addr{}
	}
	a, _ := netip.AddrFromSlice(routes[0].Src)
	return a.Unmap()
}

func (b *linuxBackend) remove(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, known := b.cfgs[id]
	b.dropEgressLocked(id)
	if link, err := netlink.LinkByName(IfName(id)); err == nil {
		_ = netlink.LinkDel(link)
	}
	if known {
		c.Prefixes, c.InnerLocal = nil, netip.Prefix{}
		b.dropRules(c.Table)
		_ = netlink.RouteDel(&netlink.Route{Table: c.Table, Protocol: RouteProto, Family: netlink.FAMILY_V6, Dst: &net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)}})
	}
	delete(b.cfgs, id)
	delete(b.fps, id)
}

// dropRules deletes every rule we tagged for table.
func (b *linuxBackend) dropRules(table int) {
	rules, _ := netlink.RuleList(netlink.FAMILY_V6)
	for _, r := range rules {
		if r.Protocol == RouteProto && r.Table == table {
			rr := r
			_ = netlink.RuleDel(&rr)
		}
	}
}

// sweep drops interfaces and tagged rules left by an earlier run for tunnels that are gone.
func (b *linuxBackend) sweep(keepIDs map[int]bool, keepTables map[int]bool) {
	// The default route is re-added once its tunnel is up; a stale one must not outlive a changed option.
	for _, r := range mainDefaults() {
		if r.Protocol == RouteProto {
			rr := r
			_ = netlink.RouteDel(&rr)
		}
	}
	links, _ := netlink.LinkList()
	for _, l := range links {
		id, err := strconv.Atoi(strings.TrimPrefix(l.Attrs().Name, "lx6t"))
		if err == nil && strings.HasPrefix(l.Attrs().Name, "lx6t") && !keepIDs[id] {
			_ = netlink.LinkDel(l)
		}
	}
	rules, _ := netlink.RuleList(netlink.FAMILY_V6)
	for _, r := range rules {
		if r.Protocol == RouteProto && !keepTables[r.Table] {
			rr := r
			_ = netlink.RuleDel(&rr)
		}
	}
}

func (b *linuxBackend) ensureLocal(addrs []netip.Addr) error {
	lo, err := netlink.LinkByName("lo")
	if err != nil {
		return err
	}
	want := map[netip.Addr]bool{}
	b.mu.Lock()
	defer b.mu.Unlock()
	// An address any interface already carries answers there: it is neither copied to lo nor removed later.
	existing, _ := netlink.AddrList(nil, netlink.FAMILY_ALL)
	for _, a := range addrs {
		want[a] = true
		if !b.lo[a] && hasAddr(existing, a) {
			// Put there by the administrator: use it, but never remove it.
			continue
		}
		addr := &netlink.Addr{IPNet: &net.IPNet{IP: net.IP(a.AsSlice()), Mask: net.CIDRMask(a.BitLen(), a.BitLen())}, Flags: unix.IFA_F_NODAD}
		if err := netlink.AddrReplace(lo, addr); err != nil {
			return fmt.Errorf("address %s on lo: %w", a, err)
		}
		b.lo[a] = true
	}
	for a := range b.lo {
		if !want[a] {
			_ = netlink.AddrDel(lo, &netlink.Addr{IPNet: &net.IPNet{IP: net.IP(a.AsSlice()), Mask: net.CIDRMask(a.BitLen(), a.BitLen())}})
			delete(b.lo, a)
		}
	}
	b.saveLo()
	return nil
}

func hasAddr(list []netlink.Addr, a netip.Addr) bool {
	for _, x := range list {
		if ip, ok := netip.AddrFromSlice(x.IP); ok && ip.Unmap() == a {
			return true
		}
	}
	return false
}

func (b *linuxBackend) probe(c Config) ProbeResult {
	res := ProbeResult{InnerOK: true}
	src := c.InnerLocal.Addr()
	if c.InnerRemote.IsValid() && src.IsValid() {
		res.InnerOK = ping(src, c.InnerRemote)
		if !res.InnerOK {
			res.Detail = "no reply from the broker address " + c.InnerRemote.String()
			return res
		}
	}
	from := src
	if len(c.Canonicals) > 0 {
		from = c.Canonicals[0]
	}
	if !from.IsValid() {
		res.OutOK = res.InnerOK
		return res
	}
	if res.OutOK = ping(from, ProbeTarget); !res.OutOK {
		res.Detail = "no reply to a ping from " + from.String()
	}
	return res
}

func ping(src, dst netip.Addr) bool {
	conn, err := icmp.ListenPacket("ip6:ipv6-icmp", src.String())
	if err != nil {
		return false
	}
	defer conn.Close()
	msg := icmp.Message{Type: ipv6.ICMPTypeEchoRequest, Code: 0, Body: &icmp.Echo{ID: 0x6c78, Seq: 1, Data: []byte("lucx")}}
	wb, err := msg.Marshal(nil)
	if err != nil {
		return false
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.WriteTo(wb, &net.IPAddr{IP: net.IP(dst.AsSlice())}); err != nil {
		return false
	}
	rb := make([]byte, 1500)
	for {
		n, peer, err := conn.ReadFrom(rb)
		if err != nil {
			return false
		}
		m, err := icmp.ParseMessage(58, rb[:n])
		if err == nil && m.Type == ipv6.ICMPTypeEchoReply && peer.String() == dst.String() {
			return true
		}
	}
}

func defaultDst() *net.IPNet { return &net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)} }

// mainDefaults lists the IPv6 default routes of the main table.
func mainDefaults() []netlink.Route {
	rs, err := netlink.RouteListFiltered(netlink.FAMILY_V6, &netlink.Route{Table: unix.RT_TABLE_MAIN}, netlink.RT_FILTER_TABLE)
	if err != nil {
		return nil
	}
	var out []netlink.Route
	for _, r := range rs {
		if r.Dst == nil || (r.Dst.IP.IsUnspecified() && ones(r.Dst.Mask) == 0) {
			out = append(out, r)
		}
	}
	return out
}

func ones(m net.IPMask) int { n, _ := m.Size(); return n }

// egressRoute is the main-table default route via the tunnel; Gw and Src are set when known.
func egressRoute(c Config, linkIndex int) *netlink.Route {
	r := &netlink.Route{
		LinkIndex: linkIndex, Table: unix.RT_TABLE_MAIN, Protocol: RouteProto, Family: netlink.FAMILY_V6,
		Dst: defaultDst(), Scope: netlink.SCOPE_UNIVERSE, Priority: EgressMetric,
	}
	if c.InnerRemote.IsValid() {
		r.Gw = net.IP(c.InnerRemote.AsSlice())
	}
	if c.EgressSrc.IsValid() {
		r.Src = net.IP(c.EgressSrc.AsSlice())
	}
	return r
}

func (b *linuxBackend) ensureEgress(c Config) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	link, err := netlink.LinkByName(IfName(c.ID))
	if err != nil {
		return "", err
	}
	var have []mainDefault
	for _, r := range mainDefaults() {
		have = append(have, mainDefault{Proto: int(r.Protocol), Metric: r.Priority})
	}
	install, note := planEgress(have)
	if !install {
		b.dropEgressLocked(c.ID)
		return note, nil
	}
	if err := netlink.RouteReplace(egressRoute(c, link.Attrs().Index)); err != nil {
		return "", fmt.Errorf("main table: %w", err)
	}
	return "", nil
}

func (b *linuxBackend) dropEgress(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dropEgressLocked(id)
}

// dropEgressLocked removes our main-table default route of tunnel id; its link taking it along is fine too.
func (b *linuxBackend) dropEgressLocked(id int) {
	link, err := netlink.LinkByName(IfName(id))
	if err != nil {
		return
	}
	for _, r := range mainDefaults() {
		if r.Protocol == RouteProto && r.LinkIndex == link.Attrs().Index {
			rr := r
			_ = netlink.RouteDel(&rr)
		}
	}
}
