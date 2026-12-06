// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sprayclient

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// ReplyComment prefixes the comment of every host-firewall rule this package owns.
const ReplyComment = "lucx-spray-reply:"

// fwRunner runs iptables or ip6tables; a nil runner disables the host firewall step.
type fwRunner func(bin string, args ...string) (string, error)

func execFw(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	return string(out), err
}

// replyRule is one INPUT accept for the untracked replies of an outbound.
type replyRule struct {
	key, src     string
	sport, dport int
	comment      string
}

// replyRuleFor describes the replies of e as they reach the filter INPUT hook: the raw prerouting fold-back
// has already set the canonical source address and the server port. Hop replies are conntrack-tracked, so they need none.
func replyRuleFor(e Entry) (replyRule, bool) {
	p := e.Params
	if p.Lane == addrpool.LaneHop {
		return replyRule{}, false
	}
	canon := p.Spec.Canonical4
	if p.V6 {
		canon = p.Spec.Canonical6
	}
	if !canon.IsValid() || p.ServerPort <= 0 {
		return replyRule{}, false
	}
	dport := "any"
	if p.ClientListen > 0 {
		dport = strconv.Itoa(p.ClientListen)
	}
	return replyRule{
		key: e.Key, src: canon.String(), sport: p.ServerPort, dport: p.ClientListen,
		comment: fmt.Sprintf("%s%s:%s:%d:%s", ReplyComment, e.Key, canon, p.ServerPort, dport),
	}, true
}

func (r replyRule) args(op string) []string {
	a := []string{"-w", "5", op, "INPUT"}
	if op == "-I" {
		a = append(a, "1")
	}
	a = append(a, "-s", r.src, "-p", "udp", "--sport", strconv.Itoa(r.sport))
	if r.dport > 0 {
		a = append(a, "--dport", strconv.Itoa(r.dport))
	}
	return append(a, "-m", "comment", "--comment", r.comment, "-j", "ACCEPT")
}

// planReply compares an "iptables -S INPUT" dump with the wanted rules: it returns the delete argv of stale,
// foreign-keyed and duplicate owned rules and the rules still to insert.
func planReply(dump string, want []replyRule) (dels [][]string, ins []replyRule) {
	have := map[string]bool{}
	wanted := map[string]bool{}
	for _, r := range want {
		wanted[r.comment] = true
	}
	for _, line := range strings.Split(dump, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "-A INPUT ")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		comment := ""
		for i := range f {
			f[i] = strings.Trim(f[i], "\"")
			if i > 0 && f[i-1] == "--comment" {
				comment = f[i]
			}
		}
		if !strings.HasPrefix(comment, ReplyComment) {
			continue
		}
		if wanted[comment] && !have[comment] {
			have[comment] = true
			continue
		}
		dels = append(dels, append([]string{"-w", "5", "-D", "INPUT"}, f...))
	}
	for _, r := range want {
		if !have[r.comment] {
			ins = append(ins, r)
		}
	}
	return dels, ins
}

// syncFirewall makes the host INPUT chains accept the replies of entries and nothing else of ours.
// ufw and firewalld both run on iptables or nftables hooks that a rule at the top of INPUT precedes.
func (m *Manager) syncFirewall(entries map[string]Entry) {
	if m.fw == nil {
		return
	}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, v6 := range []bool{false, true} {
		bin := map[bool]string{false: "iptables", true: "ip6tables"}[v6]
		var want []replyRule
		for _, k := range keys {
			if r, ok := replyRuleFor(entries[k]); ok && entries[k].Params.V6 == v6 {
				want = append(want, r)
			}
		}
		dump, err := m.fw(bin, "-w", "5", "-S", "INPUT")
		if err != nil {
			if len(want) > 0 {
				logger.Warningf("spray client: %s unavailable, replies may be dropped by the host firewall: %v", bin, err)
			}
			continue
		}
		dels, ins := planReply(dump, want)
		for _, a := range dels {
			if out, err := m.fw(bin, a...); err != nil {
				logger.Warningf("spray client: %s delete: %v %s", bin, err, strings.TrimSpace(out))
			}
		}
		for _, r := range ins {
			if out, err := m.fw(bin, r.args("-I")...); err != nil {
				logger.Warningf("spray client: %s allow replies of %s: %v %s", bin, r.key, err, strings.TrimSpace(out))
			}
		}
	}
}
