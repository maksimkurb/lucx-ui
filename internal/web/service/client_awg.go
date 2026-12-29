// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/amneziawg"
	"github.com/mhsanaei/3x-ui/v3/internal/awg"
	awgcps "github.com/mhsanaei/3x-ui/v3/internal/awg/cps"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	wgutil "github.com/mhsanaei/3x-ui/v3/internal/util/wireguard"
)

// errAwgControlChar: a value rendered verbatim into a .conf held a control
// character, which would open a new config line downstream.
var errAwgControlChar = errors.New("awg: value contains control characters")

// errAwgSettingsMalformed: awg inbound settings are non-empty but not valid
// JSON, so none of the checks that follow parsing could run.
var errAwgSettingsMalformed = errors.New("awg: settings is not valid JSON")

// errAwgHeaderProtectionKey: the AWG3 cipher takes a 32-byte key, and the awg
// tools reject the whole .conf over a bad one, without naming the field.
var errAwgHeaderProtectionKey = errors.New("awg: headerProtectionKey is not a base64 32-byte key")

// defaultAwgBase is the tunnel subnet AWG clients are allocated from. It is
// intentionally distinct from WireGuard's 10.0.0.0/24 so an AWG inbound and a
// WireGuard inbound on the same panel don't collide on peer addresses. It also
// deliberately avoids the 10.6/10.7/10.8 ranges (lucx.64): those are the most
// common upstream WireGuard/AmneziaWG server subnets, so an AWG outbound
// (awgo-N) pasted from a provider conf almost always lands there — an inbound
// on the same /24 installs a second connected route and traffic dies (Pattern
// 1e). 10.200.0.0/24 sits far from both.
const defaultAwgBase = "10.200.0.0/24"

// awgAllocationFallback derives the allocation subnet from the inbound's
// tunnel address (e.g. "10.9.0.1/24" → "10.9.0.0/24"), falling back to
// defaultAwgBase when the address is empty or unparseable.
func awgAllocationFallback(serverAddr string) string {
	addr := strings.TrimSpace(serverAddr)
	if addr == "" {
		return defaultAwgBase
	}
	prefix, err := netip.ParsePrefix(addr)
	if err != nil {
		return defaultAwgBase
	}
	return prefix.Masked().String()
}

// awgAllocationFallback6 derives the IPv6 allocation subnet from the inbound's
// tunnel address6 (e.g. "fd00:1234::1/64" → "fd00:1234::/64"), returning ""
// when unset/unparseable so callers allocate IPv4 only (Rule 0: never
// auto-allocate IPv6).
func awgAllocationFallback6(serverAddr string) string {
	addr := strings.TrimSpace(serverAddr)
	if addr == "" {
		return ""
	}
	prefix, err := netip.ParsePrefix(addr)
	if err != nil || !prefix.Addr().Is6() {
		return ""
	}
	return prefix.Masked().String()
}

// awgAllowedIPsStale reports whether a client's stored allowedIPs no longer
// belong to the inbound's current tunnel subnet: every entry is a
// single-host address (/32 or /128) and at least one falls outside the
// subnet. That is the signature of a client detached from an AWG inbound
// and re-attached later — after the subnet changed or from another AWG
// inbound — carrying its old address (lucx.92). The handshake still
// succeeds (keys match), but the server routes a subnet it no longer owns,
// so traffic dies. Custom entries (0.0.0.0/0, ::/0, anything non-host) are
// never treated as stale — operator-managed configs stay untouched.
func awgAllowedIPsStale(allowedIPs []string, serverAddr string, rest ...string) bool {
	serverAddr6 := ""
	if len(rest) > 0 {
		serverAddr6 = strings.TrimSpace(rest[0])
	}
	if len(allowedIPs) == 0 {
		return false
	}
	var subnet4 netip.Prefix
	has4 := false
	var subnet6 netip.Prefix
	has6 := false
	if s := strings.TrimSpace(serverAddr); s != "" {
		if p, err := netip.ParsePrefix(s); err == nil {
			if p.Addr().Is4() {
				subnet4 = p.Masked()
				has4 = true
			} else {
				subnet6 = p.Masked()
				has6 = true
			}
		}
	}
	if serverAddr6 != "" {
		if p, err := netip.ParsePrefix(serverAddr6); err == nil {
			if p.Addr().Is6() {
				subnet6 = p.Masked()
				has6 = true
			} else {
				subnet4 = p.Masked()
				has4 = true
			}
		}
	}
	outside := false
	for _, raw := range allowedIPs {
		p, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			// try bare addr
			a, aErr := netip.ParseAddr(strings.TrimSpace(raw))
			if aErr != nil {
				return false
			}
			p, _ = a.Prefix(a.BitLen())
		}
		if p.Bits() != p.Addr().BitLen() {
			return false
		}
		if p.Addr().Is4() {
			if !has4 {
				return false
			}
			if !subnet4.Contains(p.Addr()) {
				outside = true
			}
			continue
		}
		if !has6 {
			return false
		}
		if !subnet6.Contains(p.Addr()) {
			outside = true
		}
	}
	return outside
}

// awgSettingsAddress extracts the tunnel address from an AWG inbound's
// settings JSON ("" when absent or malformed).
func awgSettingsAddress(settings string) string {
	var s struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(settings), &s); err != nil {
		return ""
	}
	return s.Address
}

func awgSettingsAddress6(settings string) string {
	var s struct {
		Address6 string `json:"address6"`
	}
	if err := json.Unmarshal([]byte(settings), &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s.Address6)
}

// Blank means the feature is off. The control-character check must stay (a
// \r\n-wrapped key decodes fine) and go first, or DEL reads as bad base64.
func validateAwgHeaderProtectionKey(v string) error {
	if v == "" {
		return nil
	}
	if err := amneziawg.ValidateConfigValue("headerProtectionKey", v); err != nil {
		return fmt.Errorf("%w: %w", errAwgControlChar, err)
	}
	key, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return fmt.Errorf("%w: not base64: %w", errAwgHeaderProtectionKey, err)
	}
	if len(key) != 32 {
		return fmt.Errorf("%w: got %d bytes, want 32", errAwgHeaderProtectionKey, len(key))
	}
	return nil
}

// awgInboundIfnameShape names the awg+id interface these settings describe. The
// id is unknowable here (a node numbers its own), hence the shape, not a name.
const awgInboundIfnameShape = "awgN"

// AwgIFieldBudgetWarning is the note an over-budget I-set earns on a save: it
// stays stored, but `awg show` would fail on it, so no renderer emits it.
func AwgIFieldBudgetWarning(settings string) string {
	err := validateAwgSettingsJSON(settings)
	if !errors.Is(err, awg.ErrIFieldsTooLarge) {
		return ""
	}
	// The advice tail names a knob the operator of an adopted server lacks.
	measured, _, _ := strings.Cut(err.Error(), " — ")
	return measured
}

// AwgIFieldExportNote names the I-fields that will not reach a client, because
// one of the two engines cannot parse them and would fail the whole config.
// Deliberately outside validateAwgSettingsJSON: this never refuses a save, and
// folding it into the error path would make its class forgivable too.
func AwgIFieldExportNote(settings string) string {
	var s struct {
		I1 string `json:"i1"`
		I2 string `json:"i2"`
		I3 string `json:"i3"`
		I4 string `json:"i4"`
		I5 string `json:"i5"`
	}
	if json.Unmarshal([]byte(settings), &s) != nil {
		return ""
	}
	var lost []string
	for i, v := range []string{s.I1, s.I2, s.I3, s.I4, s.I5} {
		// An empty field is not a loss — it was never a value.
		if strings.TrimSpace(v) != "" && !awg.PortableIField(v) {
			lost = append(lost, fmt.Sprintf("I%d", i+1))
		}
	}
	return strings.Join(lost, ", ")
}

// validateAwgSettingsForSave refuses everything except an over-budget I-set,
// which is stored and logged once: refusing it froze node reconcile instead.
func validateAwgSettingsForSave(settings, tag string) error {
	if err := awg.ValidateTproxySettings(settings); err != nil {
		return err
	}
	err := validateAwgSettingsJSON(settings)
	if !errors.Is(err, awg.ErrIFieldsTooLarge) {
		return err
	}
	logger.Warningf("awg: inbound %s saved with an I-set no renderer will emit: %v", tag, err)
	return nil
}

// stripAwgRouteSettings deletes the now-inert routing keys when
// routeThroughXray is off, mirroring normalizeMtprotoXrayPort: without this a
// toggled-off inbound keeps xrayRoutingMode/tproxyPort/outboundTag in its
// settings and re-enabling routing resurrects the stale mode instead of the
// TUN default.
func stripAwgRouteSettings(inbound *model.Inbound) {
	if inbound == nil || inbound.Protocol != model.AWG {
		return
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(inbound.Settings), &parsed); err != nil || parsed == nil {
		return
	}
	if routed, _ := parsed["routeThroughXray"].(bool); routed {
		return
	}
	_, hadMode := parsed["xrayRoutingMode"]
	_, hadPort := parsed["tproxyPort"]
	_, hadTag := parsed["outboundTag"]
	if !hadMode && !hadPort && !hadTag {
		return
	}
	delete(parsed, "xrayRoutingMode")
	delete(parsed, "tproxyPort")
	delete(parsed, "outboundTag")
	if bs, err := json.MarshalIndent(parsed, "", "  "); err == nil {
		inbound.Settings = string(bs)
	} else {
		logger.Warning("awg: failed to marshal settings after disabling routing:", err)
	}
}

func validateAwgSettingsJSON(settings string) error {
	var s struct {
		AwgVersion          string `json:"awgVersion"`
		H1                  string `json:"h1"`
		H2                  string `json:"h2"`
		H3                  string `json:"h3"`
		H4                  string `json:"h4"`
		Jc                  int    `json:"jc"`
		Jmin                int    `json:"jmin"`
		Jmax                int    `json:"jmax"`
		S1                  int    `json:"s1"`
		S2                  int    `json:"s2"`
		S3                  int    `json:"s3"`
		S4                  int    `json:"s4"`
		I1                  string `json:"i1"`
		I2                  string `json:"i2"`
		I3                  string `json:"i3"`
		I4                  string `json:"i4"`
		I5                  string `json:"i5"`
		HeaderProtectionKey string `json:"headerProtectionKey"`
		Address             string `json:"address"`
		Address6            string `json:"address6"`
		DNS                 string `json:"dns"`
		// AWG3 device-level timers/padding: string-typed so a lo-hi range
		// ("100-500") survives, same shape as awg.Instance's own fields.
		ContentPaddingAddition awg.AwgTimer `json:"contentPaddingAddition"`
		RekeyAfterTime         awg.AwgTimer `json:"rekeyAfterTime"`
		RekeyTimeout           awg.AwgTimer `json:"rekeyTimeout"`
		RejectAfterTime        awg.AwgTimer `json:"rejectAfterTime"`
		KeepaliveTimeout       awg.AwgTimer `json:"keepaliveTimeout"`
		MaxHandshakeAttempts   awg.AwgTimer `json:"maxHandshakeAttempts"`
	}
	if strings.TrimSpace(settings) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(settings), &s); err != nil {
		return fmt.Errorf("%w: %w", errAwgSettingsMalformed, err)
	}
	if err := awg.ValidateObfuscationFields(s.AwgVersion, s.Jc, s.S1, s.H1, s.H2, s.H3, s.H4); err != nil {
		return err
	}
	for _, dt := range []struct {
		name string
		val  awg.AwgTimer
	}{
		{"ContentPaddingAddition", s.ContentPaddingAddition},
		{"RekeyAfterTime", s.RekeyAfterTime},
		{"RekeyTimeout", s.RekeyTimeout},
		{"RejectAfterTime", s.RejectAfterTime},
		{"KeepaliveTimeout", s.KeepaliveTimeout},
		{"MaxHandshakeAttempts", s.MaxHandshakeAttempts},
	} {
		if err := awg.ValidateDeviceTimer(dt.name, dt.val); err != nil {
			return err
		}
	}
	// Reported last, never first: a caller that downgrades this to a warning
	// must still have had every other check run over these same I-fields.
	iFieldErr := awg.ValidateIFields(awgInboundIfnameShape, s.HeaderProtectionKey, s.I1, s.I2, s.I3, s.I4, s.I5)
	// Checked raw, because the renderers write raw: trimming here let a leading
	// "\n" hide a second directive from this loop and still reach the .conf.
	for _, cv := range []struct{ field, v string }{
		{"i1", s.I1},
		{"i2", s.I2},
		{"i3", s.I3},
		{"i4", s.I4},
		{"i5", s.I5},
		{"h1", s.H1},
		{"h2", s.H2},
		{"h3", s.H3},
		{"h4", s.H4},
		{"address", s.Address},
		{"address6", s.Address6},
		{"dns", s.DNS},
	} {
		if err := amneziawg.ValidateConfigValue(cv.field, cv.v); err != nil {
			return fmt.Errorf("%w: %w", errAwgControlChar, err)
		}
	}
	if err := validateAwgHeaderProtectionKey(s.HeaderProtectionKey); err != nil {
		return err
	}
	if s.Jc == 0 && s.S1 == 0 {
		return iFieldErr
	}
	p := awgcps.AWGParams{
		Jc: s.Jc, Jmin: s.Jmin, Jmax: s.Jmax,
		S1: s.S1, S2: s.S2, S3: s.S3, S4: s.S4,
		HeaderProtectionKey: s.HeaderProtectionKey,
	}
	if err := p.Validate(); err != nil {
		return err
	}
	return iFieldErr
}

func (s *InboundService) applyLocalAwg(inboundId int) {
	inbound, err := s.GetInbound(inboundId)
	if err != nil || inbound == nil || inbound.Protocol != model.AWG || inbound.NodeID != nil {
		return
	}
	if !inbound.Enable {
		awg.GetManager().Remove(inboundId)
		return
	}
	inst, ok := awg.InstanceFromInbound(inbound)
	if !ok {
		return
	}
	if !awg.KernelAvailable() {
		return
	}
	if err := awg.GetManager().Ensure(inst); err != nil {
		logger.Debug("awg: immediate client apply failed for inbound", inboundId, ":", err)
	}
}

func awgSettingsVersion(settings string) string {
	var s struct {
		AwgVersion string `json:"awgVersion"`
	}
	if err := json.Unmarshal([]byte(settings), &s); err != nil {
		return ""
	}
	return s.AwgVersion
}

func defaultAwgKeepAlive(version string) model.KeepAliveValue {
	if awg.IsAwg3Plus(version) {
		return "15-25"
	}
	return "25"
}

// awgSettingsClientIPs returns the single-host client tunnel addresses found in
// an AWG inbound's settings.clients[].allowedIPs. Bare addresses and /32 (or
// /128) entries are returned as bare address strings; network entries such as
// 0.0.0.0/0 or a whole /24 are skipped because they are not a single client
// host. Consumed by the AWG-outbound subnet-conflict guard, which must compare
// a pasted provider tunnel against the addresses clients actually occupy — NOT
// only the inbound's server address, since a legacy wrong-subnet inbound keeps
// its clients in a different /24 than its own (lucx.69).
func awgSettingsClientIPs(settings string) []string {
	var parsed struct {
		Clients []struct {
			AllowedIPs []string `json:"allowedIPs"`
		} `json:"clients"`
	}
	if err := json.Unmarshal([]byte(settings), &parsed); err != nil {
		return nil
	}
	var out []string
	for _, cl := range parsed.Clients {
		for _, raw := range cl.AllowedIPs {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			if p, err := netip.ParsePrefix(raw); err == nil {
				if p.Bits() == p.Addr().BitLen() {
					out = append(out, p.Addr().String())
				}
				continue
			}
			if a, err := netip.ParseAddr(raw); err == nil {
				out = append(out, a.String())
			}
		}
	}
	return out
}

// migrateAwgClientSubnets keeps client tunnel IPs stable when the operator
// changes the inbound Address. Peer AllowedIPs are independent of the server's
// Address/24 (kernel NAT marks by iif; routeThroughXray ignores the subnet),
// so clients do NOT need a re-exported .conf for Address edits or for toggling
// routeThroughXray. Only a client whose single-host AllowedIPs collides with
// the server's own NEW host address is re-allocated (otherwise awg-quick would
// install a peer /32 equal to the interface address).
//
// Pure JSON→JSON; no-op when addresses match / unparseable / no collision.
// Accepts the v4/v6 addresses in any common ordering; the settings JSON is
// detected by its braces.
func migrateAwgClientSubnets(parts ...string) string {
	var settings string
	addrs := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.Contains(p, "{") && strings.Contains(p, "}") {
			settings = p
		} else {
			addrs = append(addrs, strings.TrimSpace(p))
		}
	}
	if settings == "" && len(parts) > 0 {
		last := parts[len(parts)-1]
		if !strings.Contains(last, "/") && !strings.Contains(last, ":") && !strings.Contains(last, ".") {
			settings = last
		}
	}
	if settings == "" {
		return ""
	}
	// Infer old/new v4 and v6 from the address list.
	old4, new4, old6, new6 := "", "", "", ""
	if len(addrs) == 2 {
		old4, new4 = addrs[0], addrs[1]
	} else if len(addrs) == 4 {
		if isIPv6Addr(addrs[1]) {
			old4, old6, new4, new6 = addrs[0], addrs[1], addrs[2], addrs[3]
		} else {
			old4, new4, old6, new6 = addrs[0], addrs[1], addrs[2], addrs[3]
		}
	} else if len(addrs) >= 6 {
		old4, old6, new4, new6 = addrs[0], addrs[1], addrs[2], addrs[3]
	} else if len(addrs) == 3 {
		// best effort: old4, new4, and one v6 (treat as new6)
		old4, new4 = addrs[0], addrs[1]
		if isIPv6Addr(addrs[2]) {
			new6 = addrs[2]
		} else {
			old6 = addrs[2]
		}
	}
	old4 = strings.TrimSpace(old4)
	new4 = strings.TrimSpace(new4)
	old6 = strings.TrimSpace(old6)
	new6 = strings.TrimSpace(new6)

	hasNew4 := false
	var newP4 netip.Prefix
	serverHost4 := ""
	if new4 != "" {
		if p, err := netip.ParsePrefix(new4); err == nil && p.Addr().Is4() {
			newP4 = p.Masked()
			serverHost4 = p.Addr().String()
			hasNew4 = true
		}
	}
	hasNew6 := false
	var newP6 netip.Prefix
	serverHost6 := ""
	if new6 != "" {
		if p, err := netip.ParsePrefix(new6); err == nil && p.Addr().Is6() {
			newP6 = p.Masked()
			serverHost6 = p.Addr().String()
			hasNew6 = true
		}
	}
	if !hasNew4 && !hasNew6 {
		return settings
	}
	if old4 == new4 && old6 == new6 {
		return settings
	}

	var s map[string]any
	if err := json.Unmarshal([]byte(settings), &s); err != nil || s == nil {
		return settings
	}
	clients, ok := s["clients"].([]any)
	if !ok || len(clients) == 0 {
		return settings
	}
	_ = hasNew4

	used := make([]string, 0)
	_ = serverHost4
	if serverHost4 != "" {
		used = append(used, serverHost4)
	}
	if serverHost6 != "" {
		used = append(used, serverHost6)
	}
	for _, it := range clients {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		for _, ip := range anyStringSlice(m["allowedIPs"]) {
			a := strings.TrimSpace(ip)
			if host := addrHost(a); host != "" {
				if host != serverHost4 && host != serverHost6 {
					used = append(used, host)
				}
			}
		}
	}

	changed := false
	for _, it := range clients {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		ips := anyStringSlice(m["allowedIPs"])
		// Work on a mutable copy.
		newIPs := append([]string(nil), ips...)
		// Re-allocate colliding IPv4 host.
		if hasNew4 && serverHost4 != "" {
			for idx, ip := range newIPs {
				host := addrHost(strings.TrimSpace(ip))
				if host == "" || host != serverHost4 {
					continue
				}
				// only single-host entries
				if !isSingleHostIP(strings.TrimSpace(ip)) {
					continue
				}
				addr, err := allocateWireguardAddress(used, newP4.String(), false)
				if err != nil {
					return settings
				}
				newIPs[idx] = addr
				used = append(used, addr)
				changed = true
			}
		}
		if hasNew6 && serverHost6 != "" {
			for idx, ip := range newIPs {
				host := addrHost(strings.TrimSpace(ip))
				if host == "" || host != serverHost6 {
					continue
				}
				if !isSingleHostIP(strings.TrimSpace(ip)) {
					continue
				}
				addr, err := allocateWireguardAddress(used, newP6.String(), false)
				if err != nil {
					return settings
				}
				newIPs[idx] = addr
				used = append(used, addr)
				changed = true
			}
		}
		if changed {
			// update slice in map
			arr := make([]any, len(newIPs))
			for i, v := range newIPs {
				arr[i] = v
			}
			m["allowedIPs"] = arr
		}
	}
	if !changed {
		return settings
	}
	out, err := json.Marshal(s)
	if err != nil {
		return settings
	}
	return string(out)
}

func isIPv6Addr(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return false
	}
	// strip prefix
	if i := strings.Index(v, "/"); i >= 0 {
		v = v[:i]
	}
	ip := net.ParseIP(v)
	return ip != nil && ip.To4() == nil
}

func addrHost(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if p, err := netip.ParsePrefix(v); err == nil {
		return p.Addr().String()
	}
	if a, err := netip.ParseAddr(v); err == nil {
		return a.String()
	}
	return ""
}

func isSingleHostIP(v string) bool {
	v = strings.TrimSpace(v)
	if p, err := netip.ParsePrefix(v); err == nil {
		return p.Bits() == p.Addr().BitLen()
	}
	if _, err := netip.ParseAddr(v); err == nil {
		return true
	}
	return false
}

func anyStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// defaultAwgClients fills in blank AmneziaWG credentials for newly added
// clients, mirroring defaultWireguardClients: a generated Curve25519 keypair
// when none was provided, a derived public key when only a private key was
// given, a fresh PSK when none was provided, and a unique tunnel address
// allocated from the inbound's subnet. It mutates both the typed clients and
// the parallel raw client maps that get persisted into the inbound settings.
// Existing values are never overwritten, so editing a client never rotates its
// keys.
//
// AmneziaWG uses the same Curve25519 base keypair and PSK format as WireGuard;
// only the obfuscation parameters (Jc/S1-S4/H1-H4/I1-I5) are AWG-specific and
// live on the inbound (shared by all peers), not on the client.
//
// serverAddr is the inbound's tunnel address (settings.address, e.g.
// "10.9.0.1/24"): client addresses are allocated from ITS subnet, not from a
// hardcoded pool — otherwise a first client on a non-default tunnel subnet
// would get an address the server never routes (caught live on a 10.9.0.1/24
// inbound whose first client received 10.8.0.2).
// defaultAwgClients fills in blank AmneziaWG credentials for newly added
// clients, mirroring defaultWireguardClients: a generated Curve25519 keypair
// when none was provided, a derived public key when only a private key was
// given, a fresh PSK when none was provided, and a unique tunnel address
// allocated from the inbound's subnet. It mutates both the typed clients and
// the parallel raw client maps that get persisted into the inbound settings.
// Existing values are never overwritten, so editing a client never rotates its
// keys.
//
// AmneziaWG uses the same Curve25519 base keypair and PSK format as WireGuard;
// only the obfuscation parameters (Jc/S1-S4/H1-H4/I1-I5) are AWG-specific and
// live on the inbound (shared by all peers), not on the client.
//
// serverAddr is the inbound's tunnel address (settings.address, e.g.
// "10.9.0.1/24"): client addresses are allocated from ITS subnet, not from a
// hardcoded pool — otherwise a first client on a non-default tunnel subnet
// would get an address the server never routes (caught live on a 10.9.0.1/24
// inbound whose first client received 10.8.0.2).
func defaultAwgClients(parts ...interface{}) error {
	var existing []model.Client
	var clients []model.Client
	var interfaceClients []any
	var serverAddr, serverAddr6, awgVersion string
	if len(parts) > 0 {
		if v, ok := parts[0].([]model.Client); ok {
			existing = v
		}
	}
	if len(parts) > 1 {
		if v, ok := parts[1].([]model.Client); ok {
			clients = v
		}
	}
	if len(parts) > 2 {
		if v, ok := parts[2].([]any); ok {
			interfaceClients = v
		}
	}
	for i := 3; i < len(parts); i++ {
		switch v := parts[i].(type) {
		case string:
			if strings.Contains(v, "/") {
				if serverAddr == "" {
					serverAddr = v
				} else if serverAddr6 == "" {
					serverAddr6 = v
				}
			} else {
				awgVersion = v
			}
		}
	}
	var extraUsed []string
	// LUCX-HOOK: AWG outbound collision guard — exclude tunnel IPs already
	// claimed by enabled AWG outbounds (awgo-N kernel interfaces). Without
	// this, allocateWireguardAddress can hand a new client the same IP an
	// awgo-N interface owns (e.g. 10.8.0.2), and the kernel then treats the
	// client IP as local → return-path packets go to lo instead of awgN →
	// the client's traffic dies. This is the root cause of "второй клиент не
	// идёт трафик" when an AWG outbound is enabled on the same panel.
	if awgOuts, err := (&AwgOutboundService{}).ActiveOutboundAddresses(); err == nil {
		extraUsed = awgOuts
	}
	// END LUCX-HOOK
	// LUCX-HOOK (lucx.63): allocate strictly from the inbound's OWN tunnel
	// subnet, not from wireguardAllocationBase. The latter derives the base from
	// the first already-claimed IP in `used` — which includes awgo-* outbound
	// tunnel IPs appended by the collision guard above. With an active AWG
	// outbound on 10.8.0.x the base became 10.8.0.0/24 even for a 15.11.5.0/24
	// inbound, so the first client got an address the server never routes →
	// awg-quick up installs a colliding /32 → RTNETLINK "File exists" → the
	// interface rolls back ("Device awgN does not exist"). `used` stays an
	// exclusion set; only the base source changes.
	return fillAwgClients(existing, clients, interfaceClients, awgAllocationFallback(serverAddr), awgAllocationFallback6(serverAddr6), extraUsed, defaultAwgKeepAlive(awgVersion))
}

// fillAwgClients is the pure core of defaultAwgClients (no DB access) so the
// allocation/collision logic stays unit-testable. extraUsed carries the
// awgo-N tunnel addresses (collision guard) on top of the existing clients.
//
// The collision check excludes the client's OWN stored addresses (matched by
// email or public key — the stable identities): UpdateInbound submits the whole
// clients array, so every existing client would otherwise collide with itself
// in the exclusion set and block saving any edit on an AWG inbound that has
// clients (lucx.127, reporter: tester Malderin "allowedIPs entry already used
// by another client" on a plain metadata edit).
func fillAwgClients(parts ...interface{}) error {
	var existing []model.Client
	var clients []model.Client
	var interfaceClients []any
	var base, base6 string
	var extraUsed []string
	var keepDefault model.KeepAliveValue = "25"
	if len(parts) > 0 {
		if v, ok := parts[0].([]model.Client); ok {
			existing = v
		}
	}
	if len(parts) > 1 {
		if v, ok := parts[1].([]model.Client); ok {
			clients = v
		}
	}
	if len(parts) > 2 {
		if v, ok := parts[2].([]any); ok {
			interfaceClients = v
		}
	}
	for i := 3; i < len(parts); i++ {
		switch v := parts[i].(type) {
		case []string:
			extraUsed = v
		case string:
			if isAwgSubnetLike(v) {
				if base == "" {
					base = v
				} else if base6 == "" {
					base6 = v
				}
			} else {
				keepDefault = model.KeepAliveValue(v)
			}
		case model.KeepAliveValue:
			keepDefault = v
		}
	}
	if keepDefault == "" || keepDefault == "0" || keepDefault == "0-0" {
		keepDefault = "25"
	}
	used := make([]string, 0, len(extraUsed)+len(existing))
	used = append(used, extraUsed...)
	own := make(map[string]map[string]struct{}, 2*len(existing))
	rememberOwn := func(key string, ips []string) {
		if key == "" {
			return
		}
		set, ok := own[key]
		if !ok {
			set = make(map[string]struct{}, len(ips))
			own[key] = set
		}
		for _, ip := range ips {
			set[strings.TrimSpace(ip)] = struct{}{}
		}
	}
	for i := range existing {
		used = append(used, existing[i].AllowedIPs...)
		rememberOwn(strings.ToLower(strings.TrimSpace(existing[i].Email)), existing[i].AllowedIPs)
		rememberOwn(existing[i].PublicKey, existing[i].AllowedIPs)
	}
	for i := range clients {
		c := &clients[i]
		known := awgKnownClient(existing, c)
		if c.PrivateKey == "" && c.PublicKey == "" {
			priv, pub, err := wgutil.GenerateWireguardKeypair()
			if err != nil {
				return err
			}
			c.PrivateKey = priv
			c.PublicKey = pub
		} else if c.PublicKey == "" && c.PrivateKey != "" {
			pub, err := wgutil.PublicKeyFromPrivate(c.PrivateKey)
			if err != nil {
				return err
			}
			c.PublicKey = pub
		}
		if c.PreSharedKey == "" && !known {
			psk, err := wgutil.GenerateWireguardPSK()
			if err != nil {
				return err
			}
			c.PreSharedKey = psk
		}
		if len(c.AllowedIPs) == 0 {
			var allocated []string
			if base != "" {
				addr, err := allocateWireguardAddress(used, base, false)
				if err != nil {
					return err
				}
				allocated = append(allocated, addr)
				used = append(used, addr)
			}
			if base6 != "" {
				addr, err := allocateWireguardAddress(used, base6, false)
				if err != nil {
					return err
				}
				allocated = append(allocated, addr)
				used = append(used, addr)
			}
			if len(allocated) == 0 {
				return common.NewError("awg: allowedIPs has no usable entry")
			}
			c.AllowedIPs = allocated
		} else {
			normalized, err := normalizeWireguardAllowedIPs(c.AllowedIPs)
			if err != nil {
				return err
			}
			if len(normalized) == 0 {
				return common.NewError("awg: allowedIPs has no usable entry")
			}
			// Addresses handed out below are not "another client"; check overlaps against the pool as it was.
			usedBefore := used
			// Ensure dual-stack completeness when address6 is configured.
			hasV4 := false
			hasV6 := false
			for _, ip := range normalized {
				p, err := netip.ParsePrefix(strings.TrimSpace(ip))
				if err != nil {
					continue
				}
				if p.Addr().Is4() && p.Bits() == p.Addr().BitLen() {
					hasV4 = true
				}
				if p.Addr().Is6() && p.Bits() == p.Addr().BitLen() {
					hasV6 = true
				}
			}
			if base != "" && !hasV4 {
				addr, err := allocateWireguardAddress(used, base, false)
				if err != nil {
					return err
				}
				normalized = append(normalized, addr)
				used = append(used, addr)
			}
			if base6 != "" && !hasV6 {
				addr, err := allocateWireguardAddress(used, base6, false)
				if err != nil {
					return err
				}
				normalized = append(normalized, addr)
				used = append(used, addr)
			}
			peers := usedBefore
			if self := awgOwnAllowedIPs(own, c); self != nil {
				peers = make([]string, 0, len(usedBefore))
				for _, u := range usedBefore {
					if _, isOwn := self[strings.TrimSpace(u)]; !isOwn {
						peers = append(peers, u)
					}
				}
			}
			if entry, taken := wireguardAllowedIPsOverlap(normalized, peers); taken != "" {
				return common.NewError("awg: allowedIPs entry", entry, "overlaps", taken, "used by another client")
			}
			c.AllowedIPs = normalized
		}
		used = append(used, c.AllowedIPs...)
		if keepAliveOf(c.KeepAlive) == "" {
			c.KeepAlive = keepAliveOfPtr(keepDefault)
		}

		if i < len(interfaceClients) {
			if m, ok := interfaceClients[i].(map[string]any); ok {
				m["privateKey"] = c.PrivateKey
				m["publicKey"] = c.PublicKey
				m["allowedIPs"] = c.AllowedIPs
				if c.PreSharedKey != "" {
					m["preSharedKey"] = c.PreSharedKey
				}
				m["keepAlive"] = c.KeepAlive.String()
				interfaceClients[i] = m
			}
		}
	}
	return nil
}

func isAwgSubnetLike(v string) bool {
	v = strings.TrimSpace(v)
	return strings.Contains(v, "/") || strings.Contains(v, ".") || strings.Contains(v, ":")
}

func awgKnownClient(existing []model.Client, c *model.Client) bool {
	email := strings.ToLower(strings.TrimSpace(c.Email))
	pub := strings.TrimSpace(c.PublicKey)
	for i := range existing {
		if email != "" && strings.ToLower(strings.TrimSpace(existing[i].Email)) == email {
			return true
		}
		if pub != "" && strings.TrimSpace(existing[i].PublicKey) == pub {
			return true
		}
	}
	return false
}

func countAwgOrWireguard(inbounds []*model.Inbound) int {
	n := 0
	for _, ib := range inbounds {
		if ib != nil && (ib.Protocol == model.AWG || ib.Protocol == model.WireGuard) {
			n++
		}
	}
	return n
}

func clearBroadcastTunnelIP(c *model.Client, proto model.Protocol, tunnelInboundCount int) {
	if c == nil {
		return
	}
	if isTunnelProtocol(proto) && tunnelInboundCount != 1 {
		c.AllowedIPs = nil
	}
}

func isTunnelProtocol(proto model.Protocol) bool {
	return proto == model.AWG || proto == model.WireGuard || proto == model.AmneziaWG
}

// portForwardProtocol is the tunnel inbounds whose client JSON and client
// record both store forwardedPorts. WireGuard has no host DNAT layer.
func portForwardProtocol(proto model.Protocol) bool {
	return proto == model.AmneziaWG || proto == model.AWG
}

func clearForeignTunnelFields(c *model.Client, proto model.Protocol) {
	if c == nil || isTunnelProtocol(proto) {
		return
	}
	c.PrivateKey = ""
	c.PublicKey = ""
	c.PreSharedKey = ""
	c.AllowedIPs = nil
}

func mintTunnelKeypairOnce(c *model.Client, tunnelTarget bool) error {
	if !tunnelTarget || c.PrivateKey != "" || c.PublicKey != "" {
		return nil
	}
	priv, pub, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		return err
	}
	c.PrivateKey = priv
	c.PublicKey = pub
	return nil
}

func hasTunnelInbound(inbounds []*model.Inbound) bool {
	for _, ib := range inbounds {
		if ib != nil && isTunnelProtocol(ib.Protocol) {
			return true
		}
	}
	return false
}

func fillAwgPSK(c *model.Client) error {
	if c.PreSharedKey != "" {
		return nil
	}
	psk, err := wgutil.GenerateWireguardPSK()
	if err != nil {
		return err
	}
	c.PreSharedKey = psk
	return nil
}

func awgOwnAllowedIPs(own map[string]map[string]struct{}, c *model.Client) map[string]struct{} {
	if set, ok := own[strings.ToLower(strings.TrimSpace(c.Email))]; ok {
		return set
	}
	if c.PublicKey != "" {
		if set, ok := own[c.PublicKey]; ok {
			return set
		}
	}
	return nil
}

// ResolveInboundShareHost picks the host for client Endpoint=/share links,
// mirroring sub.SubService.resolveInboundAddress and frontend resolveShareHost.
// Order depends on inbound.ShareAddrStrategy (node/listen/custom). fallback is
// the panel public host (sub/web domain or public IP) — never an OS hostname.
// nodeAddr is the hosting node address when inbound is node-managed ("" local).
func ResolveInboundShareHost(inbound *model.Inbound, nodeAddr, fallback string) string {
	var listenAddr string
	if inbound != nil {
		listen := strings.TrimSpace(inbound.Listen)
		if listen != "" && listen[0] != '@' && listen[0] != '/' && isShareableListen(listen) {
			listenAddr = listen
		}
	}
	nodeAddr = strings.TrimSpace(nodeAddr)
	fallback = strings.TrimSpace(fallback)
	custom := ""
	strategy := "node"
	if inbound != nil {
		custom = strings.TrimSpace(inbound.ShareAddr)
		if s := strings.TrimSpace(inbound.ShareAddrStrategy); s != "" {
			strategy = s
		}
	}
	var candidates []string
	switch strategy {
	case "listen":
		candidates = []string{listenAddr, nodeAddr, fallback}
	case "custom":
		candidates = []string{custom, nodeAddr, listenAddr, fallback}
	default:
		candidates = []string{nodeAddr, listenAddr, fallback}
	}
	for _, c := range candidates {
		if c != "" {
			return c
		}
	}
	return ""
}

// isShareableListen reports whether a bind address is usable as a client
// Endpoint host (not loopback / unspecified / unix socket).
func isShareableListen(host string) bool {
	if host == "" {
		return false
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return !ip.IsLoopback() && !ip.IsUnspecified()
	}
	return true
}

// formatEndpointHost returns host suitable for Endpoint = host:port (IPv6 bracketed).
func formatEndpointHost(host string) string {
	host = strings.TrimSpace(host)
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return "[" + host + "]"
	}
	return host
}

// NodeAddressForInbound returns the node Address when inbound is node-managed.
func NodeAddressForInbound(inbound *model.Inbound) string {
	if inbound == nil || inbound.NodeID == nil {
		return ""
	}
	var n model.Node
	if err := database.GetDB().Select("address").First(&n, *inbound.NodeID).Error; err != nil {
		return ""
	}
	return strings.TrimSpace(n.Address)
}

// AwgClientTunnelAddress returns the per-inbound tunnel IP for email from
// settings.clients[].allowedIPs, then fallback (clients-table AllowedIPs).
func AwgClientTunnelAddress(settings, email string, fallback []string) string {
	if email = strings.TrimSpace(email); email != "" {
		if ip := InboundAwgPeerAddresses(settings)[email]; ip != "" {
			return ip
		}
	}
	if len(fallback) > 0 {
		ips := make([]string, 0, len(fallback))
		for _, ip := range fallback {
			if ip = strings.TrimSpace(ip); ip != "" {
				ips = append(ips, ip)
			}
		}
		return strings.Join(ips, ", ")
	}
	return ""
}

func BuildAwgClientConf(inbound *model.Inbound, client *model.Client, endpointHost string, endpointPort int) (string, error) {
	if inbound == nil || client == nil {
		return "", common.NewError("awg: missing inbound or client")
	}
	if inbound.Protocol != model.AWG {
		return "", common.NewError("awg: inbound is not AWG")
	}
	for _, value := range []struct{ field, text string }{
		{"privateKey", client.PrivateKey},
		{"preSharedKey", client.PreSharedKey},
		{"endpoint", endpointHost},
		{"keepAlive", client.KeepAliveText()},
	} {
		if err := amneziawg.ValidateConfigValue(value.field, value.text); err != nil {
			return "", err
		}
	}
	priv := strings.TrimSpace(client.PrivateKey)
	if priv == "" {
		return "", common.NewError("awg: client has no private key")
	}
	var s struct {
		PrivateKey string `json:"privateKey"`
		PublicKey  string `json:"publicKey"`
		MTU        int    `json:"mtu"`
		DNS        string `json:"dns"`
	}
	_ = json.Unmarshal([]byte(inbound.Settings), &s)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(inbound.Settings), &fields); err != nil {
		return "", fmt.Errorf("awg: invalid inbound settings: %w", err)
	}
	for _, name := range []string{"publicKey", "dns", "h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5", "headerProtectionKey", "contentPaddingAddition", "rekeyAfterTime", "rekeyTimeout", "rejectAfterTime", "keepaliveTimeout", "maxHandshakeAttempts"} {
		var value string
		if json.Unmarshal(fields[name], &value) == nil {
			if err := amneziawg.ValidateConfigValue(name, value); err != nil {
				return "", err
			}
		}
	}
	serverPub := ""
	if sk := strings.TrimSpace(s.PrivateKey); sk != "" {
		if pub, err := wgutil.PublicKeyFromPrivate(sk); err == nil {
			serverPub = pub
		}
	}
	if serverPub == "" {
		serverPub = strings.TrimSpace(s.PublicKey)
	}
	if serverPub == "" {
		return "", common.NewError("awg: cannot derive server public key")
	}
	address := AwgClientTunnelAddress(inbound.Settings, client.Email, client.AllowedIPs)
	if err := amneziawg.ValidateConfigValue("address", address); err != nil {
		return "", err
	}
	if address == "" {
		address = "10.200.0.2/32"
	}
	dns := strings.TrimSpace(s.DNS)
	if dns == "" {
		dns = "1.1.1.1, 1.0.0.1"
	}
	mtu := s.MTU
	if mtu <= 0 {
		mtu = awg.DefaultMTU
	}
	host := formatEndpointHost(endpointHost)
	if host == "" {
		host = "127.0.0.1"
	}
	// A host rule with a blank port inherits the inbound's own port.
	if endpointPort <= 0 {
		endpointPort = inbound.Port
	}
	_, obf, _ := inboundAwgHints(inbound.Settings, inbound.NodeID == nil)

	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\n", priv)
	fmt.Fprintf(&b, "Address = %s\n", address)
	fmt.Fprintf(&b, "DNS = %s\n", dns)
	fmt.Fprintf(&b, "MTU = %d\n", mtu)
	if lp := AwgClientListenPort(inbound, client.Email, client.ListenPort); lp > 0 {
		fmt.Fprintf(&b, "ListenPort = %d\n", lp)
	}
	if obf = strings.TrimSpace(obf); obf != "" {
		b.WriteString(obf)
		if !strings.HasSuffix(obf, "\n") {
			b.WriteByte('\n')
		}
	}
	b.WriteString("\n[Peer]\n")
	fmt.Fprintf(&b, "PublicKey = %s\n", serverPub)
	if psk := strings.TrimSpace(client.PreSharedKey); psk != "" {
		fmt.Fprintf(&b, "PresharedKey = %s\n", psk)
	}
	b.WriteString("AllowedIPs = 0.0.0.0/0, ::/0\n")
	fmt.Fprintf(&b, "Endpoint = %s:%d\n", host, endpointPort)
	if ka := awg.CollapseTimerForVersion(client.KeepAliveText(), awgSettingsVersion(inbound.Settings)); ka != "" {
		fmt.Fprintf(&b, "PersistentKeepalive = %s\n", ka)
	}
	return b.String(), nil
}
