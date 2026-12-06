// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

// Package ip6tunnel brings up broker-neutral IPv6 tunnels with netlink and
// reports their health. It names no broker: the type and addresses are data.
package ip6tunnel

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// RouteProto tags every route and rule this package adds, so cleanup never touches foreign ones.
const RouteProto = 210

// WaitGrace is how long a tunnel that never came up stays "waiting": brokers activate with a delay.
const WaitGrace = 15 * time.Minute

// failuresBeforeError is how many failed probes in a row take an up tunnel down.
const failuresBeforeError = 3

// State is the health of one tunnel.
type State string

const (
	StateWaiting State = "waiting"
	StateUp      State = "up"
	StateError   State = "error"
)

// Config is one tunnel as the manager needs it.
type Config struct {
	ID              int
	Name            string
	Type            string
	Remote          string
	Local           string
	InnerLocal      netip.Prefix
	InnerRemote     netip.Addr
	Prefixes        []netip.Prefix
	Canonicals      []netip.Addr
	Mtu             int
	Ttl             int
	Table           int
	Prio            int
	WgPrivateKey    string
	WgPeerPublicKey string
	WgPresharedKey  string
	WgKeepalive     int
	WgListenPort    int
	UpdateURL       string
	UpdateSecret    string
	// DefaultEgress asks for a main-table default route via this tunnel, with source EgressSrc.
	DefaultEgress bool
	EgressSrc     netip.Addr
}

// IfName is the kernel interface of a tunnel.
func IfName(id int) string { return "lx6t" + strconv.Itoa(id) }

// HasLink reports whether the type needs a kernel interface of its own.
func (c Config) HasLink() bool { return c.Type != "none" }

// Fingerprint changes whenever the link has to be recreated.
func (c Config) Fingerprint() string {
	return fmt.Sprintf("%s|%s|%s|%d|%d|%s|%s|%s|%d|%d", c.Type, c.Remote, c.Local, c.Mtu, c.Ttl,
		c.WgPrivateKey, c.WgPeerPublicKey, c.WgPresharedKey, c.WgKeepalive, c.WgListenPort)
}

// Status is the last known health of a tunnel.
type Status struct {
	State   State     `json:"state"`
	Detail  string    `json:"detail"`
	Since   time.Time `json:"since"`
	LocalV4 string    `json:"localV4,omitempty"`
	// Egress is a warning about the default IPv6 route of this server; empty when fine.
	Egress string `json:"egress,omitempty"`
}

// ProbeResult is one health check: the broker's inner address and a ping from a pool address.
type ProbeResult struct {
	InnerOK bool
	OutOK   bool
	Detail  string
}

func (p ProbeResult) ok() bool { return p.InnerOK && p.OutOK }

// health is the state machine: waiting until the first success, up, error after repeated failures.
type health struct {
	created  time.Time
	everUp   bool
	failures int
	status   Status
}

func newHealth(now time.Time) *health {
	return &health{created: now, status: Status{State: StateWaiting, Detail: "waiting for the broker", Since: now}}
}

func (h *health) set(s State, detail string, now time.Time) {
	if h.status.State != s {
		h.status.Since = now
	}
	h.status.State, h.status.Detail = s, detail
}

// observe folds one probe in and returns the new state.
func (h *health) observe(p ProbeResult, now time.Time) State {
	if p.ok() {
		h.everUp, h.failures = true, 0
		h.set(StateUp, "ok", now)
		return StateUp
	}
	h.failures++
	switch {
	case h.everUp && h.failures < failuresBeforeError:
		// A single lost probe does not take a working tunnel down.
	case !h.everUp && now.Sub(h.created) < WaitGrace:
		h.set(StateWaiting, p.Detail, now)
	default:
		h.set(StateError, p.Detail, now)
	}
	return h.status.State
}

// applyFailed records a failure to configure the kernel, which is an error at once.
func (h *health) applyFailed(err error, now time.Time) { h.set(StateError, err.Error(), now) }

// ExpandUpdateURL substitutes {ip} and {secret}.
func ExpandUpdateURL(tpl, ip, secret string) string {
	return strings.NewReplacer("{ip}", ip, "{secret}", secret).Replace(tpl)
}

// RedactUpdateURL is the form of the request that may be logged.
func RedactUpdateURL(tpl, ip string) string { return ExpandUpdateURL(tpl, ip, "***") }
