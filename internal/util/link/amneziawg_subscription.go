// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package link

import (
	"fmt"
	"net/url"
	"strings"
)

// LaneWarning marks the status line that says an AWG entry of a subscription carries a spray lane, but this host
// has no AmneziaWG kernel module to run it as a kernel outbound; the panel translates it, the text after it is the English fallback.
const LaneWarning = "[spray-lane-ignored]"

// LaneWarningText is the status line itself.
const LaneWarningText = LaneWarning + " spray needs the AmneziaWG kernel module, which this host lacks: the tunnel runs in userspace and its replies on the spray ports are lost"

// SubscriptionResult is what an outbound subscription body yields.
type SubscriptionResult struct {
	Outbounds  []Outbound
	Identities []string
	// LaneIdentities are the identities of AWG entries that carry a spray lane, which a subscription cannot apply.
	LaneIdentities map[string]bool
	// Lanes maps an AWG identity to the spray lane URL its entry carries.
	Lanes map[string]string
	// Confs maps an AWG identity to the .conf text of its entry (a legacy link is rendered into one).
	Confs map[string]string
	// Skipped names the AWG entries (amneziawg://, vpn://) that could not be read, with the reason.
	Skipped []string
}

// ParseSubscription reads a subscription body like ParseSubscriptionBody and also reports the AWG
// entries it skipped and those that carry a lane. A vpn:// key of a tunnel an amneziawg:// entry already lists is skipped silently.
func ParseSubscription(body []byte) SubscriptionResult {
	res := SubscriptionResult{LaneIdentities: map[string]bool{}, Lanes: map[string]string{}, Confs: map[string]string{}}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return res
	}
	if decoded, ok := tryBase64(text); ok {
		text = strings.TrimSpace(decoded)
	}
	type entry struct {
		ob       Outbound
		identity string
		vpn      bool
		conf     string
	}
	var entries []entry
	listed, laneTunnel := map[string]bool{}, map[string]string{}
	seen := map[string]int{}
	inflateBudget := maxSubscriptionInflatedBytes
	for n, ln := range splitLines(text) {
		if len(entries) >= MaxSubscriptionOutbounds {
			break
		}
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		var (
			r   *ParseResult
			err error
		)
		isAwg := strings.HasPrefix(ln, "amneziawg://") || strings.HasPrefix(ln, "awg://")
		isVpn := strings.HasPrefix(ln, "vpn://")
		switch {
		case isAwg:
			r, err = parseAmneziaWGShareLink(ln)
		default:
			r, err = parseLink(ln, &inflateBudget)
		}
		if err != nil || r == nil {
			if isAwg || isVpn {
				res.Skipped = append(res.Skipped, fmt.Sprintf("%s entry %s: %v", awgScheme(ln), awgEntryName(ln, n+1), err))
			}
			continue
		}
		if isAwg {
			listed[r.Identity] = true
		}
		entries = append(entries, entry{r.Outbound, r.Identity, isVpn, r.Conf})
		if r.Lane != "" && laneTunnel[r.Identity] == "" {
			laneTunnel[r.Identity] = r.Lane
		}
	}
	for _, e := range entries {
		if e.vpn && listed[e.identity] {
			continue
		}
		identity := e.identity
		// A repeated identity would share one stored tag, shifting both tags on every refresh.
		if n := seen[e.identity]; n > 0 {
			identity = fmt.Sprintf("%s#%d", e.identity, n)
		}
		seen[e.identity]++
		res.Outbounds = append(res.Outbounds, e.ob)
		res.Identities = append(res.Identities, identity)
		// A skipped duplicate may be the one that carries the lane.
		if lane := laneTunnel[e.identity]; lane != "" {
			res.LaneIdentities[identity] = true
			res.Lanes[identity] = lane
		}
		if e.conf != "" {
			res.Confs[identity] = e.conf
		}
	}
	return res
}

func awgScheme(ln string) string {
	scheme, _, _ := strings.Cut(ln, "://")
	return scheme + "://"
}

// awgEntryName is the remark of an entry, else its position: the link itself carries keys and is never quoted.
func awgEntryName(ln string, pos int) string {
	if _, frag, ok := strings.Cut(ln, "#"); ok {
		if name, err := url.PathUnescape(frag); err == nil && strings.TrimSpace(name) != "" {
			return fmt.Sprintf("%.64q", strings.TrimSpace(name))
		}
	}
	return fmt.Sprintf("#%d", pos)
}

// amneziaWGShareKeys are the query parameters of a legacy amneziawg:// link that match .conf keys 1:1.
var amneziaWGShareKeys = []string{
	"address", "mtu", "dns", "jc", "jmin", "jmax", "s1", "s2", "s3", "s4",
	"h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5", "headerprotectionkey",
	"contentpaddingaddition", "rekeyaftertime", "rekeytimeout", "rejectaftertime",
	"keepalivetimeout", "maxhandshakeattempts", "listenport",
}

// parseAmneziaWGShareLink reads the two amneziawg:// forms a lucx subscription emits: the legacy
// amneziawg://key@host:port?publickey=... and the INCY one, amneziawg://<base64 of the .conf>.
func parseAmneziaWGShareLink(raw string) (*ParseResult, error) {
	_, rest, _ := strings.Cut(raw, "://")
	rest, frag, _ := strings.Cut(rest, "#")
	remark, _ := url.PathUnescape(frag)
	remark = strings.TrimSpace(remark)
	if !strings.ContainsAny(rest, "@?") {
		conf, err := base64DecodeFlexible(rest)
		if err != nil {
			return nil, fmt.Errorf("neither a key link nor a base64 config: %w", err)
		}
		return amneziaWGOutboundFromConf(conf, remark)
	}
	u, err := url.Parse("amneziawg://" + rest)
	if err != nil {
		return nil, fmt.Errorf("unreadable address: %w", err)
	}
	q := u.Query()
	priv := u.User.Username()
	var b strings.Builder
	if remark != "" {
		fmt.Fprintf(&b, "# %s\n", strings.NewReplacer("\n", " ", "\r", " ").Replace(remark))
	}
	lane := strings.TrimSpace(q.Get("lane"))
	if lane == "" {
		lane = strings.TrimSpace(q.Get("lucx-lane"))
	}
	if lane != "" {
		fmt.Fprintf(&b, "# lucx-lane: %s\n", strings.NewReplacer("\n", " ", "\r", " ").Replace(lane))
	}
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\n", strings.NewReplacer("\n", "", "\r", "").Replace(priv))
	for _, k := range amneziaWGShareKeys {
		if v := q.Get(k); v != "" {
			fmt.Fprintf(&b, "%s = %s\n", k, strings.NewReplacer("\n", " ", "\r", " ").Replace(v))
		}
	}
	for _, k := range []string{"randomtrailers", "disablecookies"} {
		if strings.EqualFold(q.Get(k), "true") {
			fmt.Fprintf(&b, "%s = on\n", k)
		}
	}
	fmt.Fprintf(&b, "[Peer]\nEndpoint = %s\n", u.Host)
	if v := q.Get("publickey"); v != "" {
		fmt.Fprintf(&b, "PublicKey = %s\n", v)
	}
	if v := q.Get("presharedkey"); v != "" {
		fmt.Fprintf(&b, "PresharedKey = %s\n", v)
	}
	if v := q.Get("keepalive"); v != "" {
		fmt.Fprintf(&b, "PersistentKeepalive = %s\n", v)
	}
	return amneziaWGOutboundFromConf(b.String(), remark)
}
