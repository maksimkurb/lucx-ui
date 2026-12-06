// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package ndproxy keeps kernel proxy neighbor entries (ip -6 neigh add proxy) for the IPv6
// addresses a pool puts on the wire. A provider that places a prefix on the link instead of
// routing it asks for each address with neighbor solicitations; ndppd answers only the
// multicast ones, so the unicast probes of neighbor unreachability detection go unanswered and
// the provider drops packets until it resolves the address again. With proxy_ndp on and an entry
// per address, the kernel answers both kinds.
package ndproxy

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// MaxEntries bounds the entries of one interface; a lane uses a few thousand addresses at most.
const MaxEntries = 16384

// Want is what one pool needs: entries for Addrs on Iface ("" = the interface of the IPv6 default
// route). Prefixes are the pool prefixes: an entry inside them that is not wanted is removed.
type Want struct {
	Iface    string
	Prefixes []netip.Prefix
	Addrs    []netip.Addr
}

// system is what the manager needs from the host; tests replace it.
type system interface {
	ip(stdin string, args ...string) (string, error)
	readSysctl(path string) (string, error)
	writeSysctl(path, val string) error
}

type host struct{}

func (host) ip(stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ip", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func (host) readSysctl(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}

func (host) writeSysctl(path, val string) error { return os.WriteFile(path, []byte(val), 0o644) }

// Manager converges the proxy entries. It owns every entry inside the prefixes it was given,
// now or earlier in this process, and restores the sysctls it changed when an interface is no
// longer used.
type Manager struct {
	mu       sync.Mutex
	sys      system
	prefixes map[string][]netip.Prefix // iface -> prefixes managed there
	saved    map[string]string         // sysctl path -> value before the manager changed it
	lastErr  string
}

var (
	defaultMgr  *Manager
	defaultOnce sync.Once
)

// GetManager returns the process-wide manager.
func GetManager() *Manager {
	defaultOnce.Do(func() { defaultMgr = newManager(host{}) })
	return defaultMgr
}

func newManager(s system) *Manager {
	return &Manager{sys: s, prefixes: map[string][]netip.Prefix{}, saved: map[string]string{}}
}

// LastError is the error of the latest Reconcile, empty when it succeeded.
func (m *Manager) LastError() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastErr
}

func ifaceOK(name string) bool {
	if name == "" || len(name) > 15 || strings.ContainsAny(name, "/ \t\n") || name == "." || name == ".." {
		return false
	}
	return true
}

func (m *Manager) defaultIface() (string, error) {
	out, err := m.sys.ip("", "-6", "route", "show", "default")
	if err != nil {
		return "", fmt.Errorf("ip -6 route show default: %w: %s", err, strings.TrimSpace(out))
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "dev" {
				return f[i+1], nil
			}
		}
	}
	return "", fmt.Errorf("no IPv6 default route to take the interface from")
}

// current lists the proxy entries on iface.
func (m *Manager) current(iface string) (map[netip.Addr]bool, error) {
	out, err := m.sys.ip("", "-6", "neigh", "show", "proxy", "dev", iface)
	if err != nil {
		return nil, fmt.Errorf("ip -6 neigh show proxy: %w: %s", err, strings.TrimSpace(out))
	}
	have := map[netip.Addr]bool{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		if a, err := netip.ParseAddr(f[0]); err == nil {
			have[a] = true
		}
	}
	return have, nil
}

func inside(a netip.Addr, ps []netip.Prefix) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (m *Manager) setSysctl(path, val string) error {
	cur, err := m.sys.readSysctl(path)
	if err != nil {
		return err
	}
	if cur == val {
		return nil
	}
	if _, ok := m.saved[path]; !ok {
		m.saved[path] = cur
	}
	return m.sys.writeSysctl(path, val)
}

func sysctlPaths(iface string) (proxy, delay string) {
	return filepath.Join("/proc/sys/net/ipv6/conf", iface, "proxy_ndp"), filepath.Join("/proc/sys/net/ipv6/neigh", iface, "proxy_delay")
}

// Reconcile makes the proxy entries match wants. Entries inside a managed prefix that are not
// wanted are removed, entries outside every managed prefix are never touched.
func (m *Manager) Reconcile(wants []Want) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var errs []string
	fail := func(format string, args ...any) {
		e := fmt.Sprintf(format, args...)
		errs = append(errs, e)
		logger.Warning("ndp proxy: " + e)
	}
	desired := map[string]map[netip.Addr]bool{}
	prefixes := map[string][]netip.Prefix{}
	for _, w := range wants {
		iface := w.Iface
		if iface == "" {
			d, err := m.defaultIface()
			if err != nil {
				fail("%v", err)
				continue
			}
			iface = d
		}
		if !ifaceOK(iface) {
			fail("interface name %q is invalid", iface)
			continue
		}
		set := desired[iface]
		if set == nil {
			set = map[netip.Addr]bool{}
			desired[iface] = set
		}
		for _, p := range w.Prefixes {
			if p.Addr().Is6() {
				prefixes[iface] = append(prefixes[iface], p.Masked())
			}
		}
		for _, a := range w.Addrs {
			if a.Is6() && !a.Is4In6() && inside(a, w.Prefixes) {
				set[a] = true
			}
		}
	}
	// Interfaces managed before keep being cleaned with their old prefixes.
	for iface, ps := range m.prefixes {
		prefixes[iface] = append(prefixes[iface], ps...)
	}
	ifaces := make([]string, 0, len(prefixes))
	for iface := range prefixes {
		ifaces = append(ifaces, iface)
	}
	sort.Strings(ifaces)
	for _, iface := range ifaces {
		want := desired[iface]
		if len(want) > MaxEntries {
			fail("%s: %d addresses exceed the limit of %d; no entries changed", iface, len(want), MaxEntries)
			continue
		}
		proxyPath, delayPath := sysctlPaths(iface)
		if len(want) > 0 {
			if err := m.setSysctl(proxyPath, "1"); err != nil {
				fail("%s: enable proxy_ndp: %v", iface, err)
				continue
			}
			// Without this the kernel answers a multicast solicitation for a proxied address after a
			// random delay of up to 0.8 s, and the first packets to a new address wait for it.
			if err := m.setSysctl(delayPath, "0"); err != nil {
				fail("%s: set proxy_delay: %v", iface, err)
			}
		}
		have, err := m.current(iface)
		if err != nil {
			fail("%s: %v", iface, err)
			continue
		}
		var batch strings.Builder
		added, removed := 0, 0
		for a := range have {
			if !want[a] && inside(a, prefixes[iface]) {
				fmt.Fprintf(&batch, "neigh del proxy %s dev %s\n", a, iface)
				removed++
			}
		}
		for a := range want {
			if !have[a] {
				fmt.Fprintf(&batch, "neigh add proxy %s dev %s\n", a, iface)
				added++
			}
		}
		if batch.Len() > 0 {
			// -force keeps the batch going past one failed line (an entry that vanished meanwhile).
			if out, err := m.sys.ip(batch.String(), "-6", "-force", "-batch", "-"); err != nil {
				fail("%s: ip -batch: %v: %s", iface, err, strings.TrimSpace(out))
			}
			logger.Infof("ndp proxy: %s: %d entries added, %d removed, %d kept", iface, added, removed, len(want)-added)
		}
		if len(want) == 0 {
			m.restore(proxyPath)
			m.restore(delayPath)
			delete(m.prefixes, iface)
			continue
		}
		m.prefixes[iface] = dedupe(prefixes[iface])
	}
	m.lastErr = strings.Join(errs, "; ")
}

func (m *Manager) restore(path string) {
	v, ok := m.saved[path]
	if !ok {
		return
	}
	if err := m.sys.writeSysctl(path, v); err != nil {
		logger.Warningf("ndp proxy: restore %s: %v", path, err)
		return
	}
	delete(m.saved, path)
}

func dedupe(ps []netip.Prefix) []netip.Prefix {
	seen := map[netip.Prefix]bool{}
	out := ps[:0:0]
	for _, p := range ps {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
