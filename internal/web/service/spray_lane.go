// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/sprayclient"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
	"github.com/mhsanaei/3x-ui/v3/internal/util/netsafe"
)

const (
	laneRefresh    = 5 * time.Minute
	laneBackoffMin = 30 * time.Second
	laneFetchLimit = 20 * time.Second
)

// NormalizeLaneURL turns a subscription URL or a spray.json URL into the spray.json URL.
func NormalizeLaneURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", errors.New("the lane URL must be an http(s) address of a subscription")
	}
	if u.User != nil {
		return "", errors.New("the lane URL must not carry a login or password")
	}
	u.Fragment = ""
	p := strings.TrimSuffix(u.Path, "/")
	switch {
	case strings.HasSuffix(p, "/spray.json"):
	case strings.HasSuffix(p, "/spray.nft"), strings.HasSuffix(p, "/spray.sh"):
		p = p[:strings.LastIndex(p, "/")] + "/spray.json"
		u.RawQuery = ""
	default:
		p += "/spray.json"
		u.RawQuery = ""
	}
	u.Path, u.RawPath = p, ""
	return u.String(), nil
}

// laneBackoff is the wait after fails failed fetches in a row: 30s doubling up to the refresh interval.
func laneBackoff(fails int) time.Duration {
	d := laneBackoffMin
	for i := 1; i < fails && d < laneRefresh; i++ {
		d *= 2
	}
	return min(d, laneRefresh)
}

type laneState struct {
	fetchedAt, checkedAt time.Time
	fails                int
	// epoch is the effective epoch of the lane when it was fetched.
	epoch int
}

// laneDue decides a fetch: never fetched, every 5 minutes, right after an epoch boundary, or when the backoff of failures ran out.
func laneDue(st laneState, now time.Time, effEpoch int) bool {
	if st.fetchedAt.IsZero() && st.checkedAt.IsZero() {
		return true
	}
	if st.fails > 0 {
		return !now.Before(st.checkedAt.Add(laneBackoff(st.fails)))
	}
	return !now.Before(st.fetchedAt.Add(laneRefresh)) || effEpoch > st.epoch
}

var laneHTTPClient = &http.Client{
	Timeout: laneFetchLimit,
	Transport: &http.Transport{
		DialContext:            netsafe.SSRFGuardedDialContext,
		TLSHandshakeTimeout:    8 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		IdleConnTimeout:        30 * time.Second,
	},
	// The server picks nothing: a redirect is a failure, not a new target.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func fetchLaneBody(rawURL string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), laneFetchLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, WithoutRequestURL(err)
	}
	// An address the operator typed is theirs to reach; a name the server controls stays held to public addresses.
	if ip := net.ParseIP(req.URL.Hostname()); ip != nil {
		req = req.WithContext(netsafe.ContextWithAllowPrivate(ctx, netsafe.IsBlockedIP(ip)))
	}
	req.Header.Set("Accept", "application/json")
	resp, err := laneHTTPClient.Do(req)
	if err != nil {
		return nil, WithoutRequestURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, spraydoc.MaxBytes+1))
	if err != nil {
		return nil, WithoutRequestURL(err)
	}
	return body, nil
}

// pickDocLane finds the lane of the document that the endpoint of the outbound points at: by the pool main
// address and port, else by port alone (a domain or another address, which laneEndpoint replaces).
func pickDocLane(doc spraydoc.Doc, endpoint string) (*spraydoc.Lane, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(endpoint))
	if err != nil {
		return nil, fmt.Errorf("endpoint %q: %w", endpoint, err)
	}
	port, _ := strconv.Atoi(portStr)
	addr, _ := netip.ParseAddr(host)
	var exact, byPort []*spraydoc.Lane
	for i := range doc.Lanes {
		l := &doc.Lanes[i]
		if l.Port != port {
			continue
		}
		byPort = append(byPort, l)
		if addr.IsValid() {
			if spec, err := l.Spec(); err == nil && (addr == spec.Canonical6 || addr == spec.Canonical4) {
				exact = append(exact, l)
			}
		}
	}
	hit := byPort
	if len(exact) > 0 {
		hit = exact
	}
	switch len(hit) {
	case 0:
		return nil, fmt.Errorf("no lane of the subscription is served on %s: check the endpoint of the outbound", net.JoinHostPort(host, portStr))
	case 1:
		return hit[0], nil
	}
	return nil, fmt.Errorf("several lanes of the subscription are served on port %d: add ?inbound=<id> to the lane URL", port)
}

// laneEndpoint is the address the tunnel must dial for lane l: the client rules match the pool main
// address, so a domain or another address is replaced by it (same family as an IP endpoint, else IPv6 first).
// replaced is false when the endpoint already is the main address.
func laneEndpoint(l *spraydoc.Lane, endpoint string) (eff string, replaced bool, err error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(endpoint))
	if err != nil {
		return "", false, fmt.Errorf("endpoint %q: %w", endpoint, err)
	}
	spec, err := l.Spec()
	if err != nil {
		return "", false, err
	}
	addr, _ := netip.ParseAddr(host)
	if addr.IsValid() && (addr == spec.Canonical6 || addr == spec.Canonical4) {
		return endpoint, false, nil
	}
	main := spec.Canonical6
	if !main.IsValid() || (addr.IsValid() && addr.Is4() && spec.Canonical4.IsValid()) {
		main = spec.Canonical4
	}
	if !main.IsValid() {
		return "", false, errors.New("the pool of the lane has no main address: set one in the server panel")
	}
	return net.JoinHostPort(main.String(), portStr), true, nil
}

func laneMode(o *model.AwgOutbound, lane addrpool.Lane) addrpool.Mode {
	if o.SprayPick != "" {
		return addrpool.Mode(o.SprayPick)
	}
	return defaultPick(lane)
}

func laneInterval(o *model.AwgOutbound) int {
	if o.SprayIntervalSec > 0 {
		return o.SprayIntervalSec
	}
	return 30
}

// laneURLTarget turns a spray.json document into the rules of the outbound; every refusal is a clear error.
// It also returns the endpoint the tunnel must dial, which is not always the typed one.
func laneURLTarget(o *model.AwgOutbound, doc spraydoc.Doc, now int64) (sprayclient.Entry, int, string, error) {
	var st struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.Unmarshal([]byte(o.Settings), &st); err != nil {
		return sprayclient.Entry{}, 0, "", err
	}
	l, err := pickDocLane(doc, st.Endpoint)
	if err != nil {
		return sprayclient.Entry{}, 0, "", err
	}
	eff, _, err := laneEndpoint(l, st.Endpoint)
	if err != nil {
		return sprayclient.Entry{}, 0, "", err
	}
	o, err = withEndpoint(o, eff)
	if err != nil {
		return sprayclient.Entry{}, 0, "", err
	}
	lane := addrpool.Lane(l.Lane)
	mode := laneMode(o, lane)
	if err := addrpool.ValidatePickLane(lane, mode); err != nil {
		return sprayclient.Entry{}, 0, "", err
	}
	if (lane == addrpool.LaneSpray || lane == addrpool.LaneMirror) && l.ListenPort < 1 {
		return sprayclient.Entry{}, 0, "", errors.New("the server gave this client no listen port: open the client in the server panel and set one")
	}
	if l.ListenPort > 0 && takenPorts(o.Id)(l.ListenPort) {
		return sprayclient.Entry{}, 0, "", fmt.Errorf("listen port %d of this client (set in the server panel) is already used on this panel by an inbound, a lane range or another outbound: change the port of the client in the server panel", l.ListenPort)
	}
	spec, err := l.Spec()
	if err != nil {
		return sprayclient.Entry{}, 0, "", err
	}
	rl := remoteLane(spec, l.HelloLane)
	e, err := outboundEntry(o, rl, lane, mode, laneInterval(o), l.S4, l.ListenPort, l.ClientPool, now)
	if err == nil && o.SprayIntervalMaxSec > laneInterval(o) {
		e.Params.IntervalMaxSec = o.SprayIntervalMaxSec
	}
	return e, l.ListenPort, eff, err
}

var errLaneNotFetched = errors.New("the lane of the subscription is not fetched yet")

// laneURLEntry builds the rules from the stored copy of the document.
func laneURLEntry(o *model.AwgOutbound, now int64) (sprayclient.Entry, error) {
	var c model.AwgOutboundLane
	if err := database.GetDB().First(&c, o.Id).Error; err != nil || c.Doc == "" {
		return sprayclient.Entry{}, errLaneNotFetched
	}
	doc, err := spraydoc.Parse([]byte(c.Doc))
	if err != nil {
		return sprayclient.Entry{}, err
	}
	e, _, _, err := laneURLTarget(o, doc, now)
	return e, err
}

// checkOutboundSprayLane normalizes the lane URL and refuses combinations that cannot work.
func checkOutboundSprayLane(o *model.AwgOutbound) error {
	o.SprayLaneUrl = strings.TrimSpace(o.SprayLaneUrl)
	if o.SprayLaneUrl == "" {
		o.SprayPick, o.SprayIntervalSec, o.SprayIntervalMaxSec = "", 0, 0
		return nil
	}
	if o.SprayProfileId > 0 {
		return errors.New("choose either a spray profile or a lane URL from the subscription, not both")
	}
	u, err := NormalizeLaneURL(o.SprayLaneUrl)
	if err != nil {
		return err
	}
	o.SprayLaneUrl = u
	switch addrpool.Mode(o.SprayPick) {
	case "", addrpool.PickPacket, addrpool.PickInterval, addrpool.PickSession, addrpool.PickMirror:
	default:
		return fmt.Errorf("unknown pick %q", o.SprayPick)
	}
	if o.SprayIntervalSec < 0 || (o.SprayIntervalSec > 0 && o.SprayIntervalSec < 5) {
		return errors.New("the interval must be at least 5 seconds")
	}
	if o.SprayIntervalMaxSec < 0 || (o.SprayIntervalMaxSec > 0 && o.SprayIntervalMaxSec < laneInterval(o)) {
		return errors.New("the end of the interval range must not be smaller than its start")
	}
	if o.SprayIntervalMaxSec > 86400 {
		return errors.New("the interval must not exceed a day")
	}
	return nil
}

// setOutboundListenPort writes the listen port of the server into the outbound, so the tunnel binds it.
func setOutboundListenPort(o *model.AwgOutbound, port int) error {
	var st map[string]any
	if err := json.Unmarshal([]byte(o.Settings), &st); err != nil {
		return err
	}
	if v, _ := st["listenPort"].(float64); int(v) == port {
		return nil
	}
	st["listenPort"] = port
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	o.Settings = string(b)
	return database.GetDB().Model(&model.AwgOutbound{}).Where("id = ?", o.Id).Update("settings", o.Settings).Error
}

// withEndpoint is a copy of o whose settings dial endpoint.
func withEndpoint(o *model.AwgOutbound, endpoint string) (*model.AwgOutbound, error) {
	var st map[string]any
	if err := json.Unmarshal([]byte(o.Settings), &st); err != nil {
		return nil, err
	}
	st["endpoint"] = endpoint
	b, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	cp := *o
	cp.Settings = string(b)
	return &cp, nil
}

// setOutboundLaneEndpoint stores the endpoint the tunnel dials next to the typed one; "" or the typed
// endpoint itself clears it. The kernel interface reads it through awg.ClientInstanceFromOutbound.
func setOutboundLaneEndpoint(o *model.AwgOutbound, eff string) error {
	var st map[string]any
	if err := json.Unmarshal([]byte(o.Settings), &st); err != nil {
		return err
	}
	if typed, _ := st["endpoint"].(string); strings.TrimSpace(typed) == eff {
		eff = ""
	}
	if cur, _ := st["laneEndpoint"].(string); cur == eff {
		return nil
	}
	if eff == "" {
		delete(st, "laneEndpoint")
	} else {
		st["laneEndpoint"] = eff
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	o.Settings = string(b)
	return database.GetDB().Model(&model.AwgOutbound{}).Where("id = ?", o.Id).Update("settings", o.Settings).Error
}

// FetchSprayLane fetches the spray.json of outbound id, checks it against this panel and stores it.
// A failure keeps the last good copy and records the error.
func FetchSprayLane(id int, now time.Time) error {
	var o model.AwgOutbound
	if err := database.GetDB().First(&o, id).Error; err != nil {
		return err
	}
	if o.SprayLaneUrl == "" {
		return errors.New("the outbound has no lane URL")
	}
	c := model.AwgOutboundLane{OutboundId: id}
	_ = database.GetDB().First(&c, id).Error
	err := func() error {
		body, err := fetchLaneBody(o.SprayLaneUrl)
		if err != nil {
			return err
		}
		doc, err := spraydoc.Parse(body)
		if err != nil {
			return err
		}
		_, listen, eff, err := laneURLTarget(&o, doc, now.Unix())
		if err != nil {
			return err
		}
		if err := setOutboundLaneEndpoint(&o, eff); err != nil {
			return err
		}
		if listen > 0 {
			if err := setOutboundListenPort(&o, listen); err != nil {
				return err
			}
		}
		c.Doc, c.FetchedAt = string(body), now.Unix()
		return nil
	}()
	c.CheckedAt = now.Unix()
	if perr := announceOutboundPool(&o); perr != nil {
		c.PoolError = perr.Error()
		logger.Warningf("spray lane: outbound %d: client pool announcement: %v", id, perr)
	} else {
		c.PoolError = ""
	}
	if err != nil {
		c.Fails++
		c.Error = err.Error()
	} else {
		c.Fails, c.Error = 0, ""
	}
	if serr := database.GetDB().Save(&c).Error; serr != nil && err == nil {
		err = serr
	}
	return err
}

// announceURL turns the spray.json URL into the spray-pool announcement URL.
func announceURL(laneURL string) (string, error) {
	u, err := url.Parse(laneURL)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(u.Path, "/spray.json") {
		return "", errors.New("the lane URL does not point at spray.json")
	}
	u.Path = strings.TrimSuffix(u.Path, "/spray.json") + "/spray-pool"
	u.RawQuery = ""
	return u.String(), nil
}

// announceOutboundPool reports the source pool of the outbound to the server. A refusal is not
// fatal: the client rules still work, only the reply address is then not randomized by the server.
func announceOutboundPool(o *model.AwgOutbound) error {
	if o.SourcePoolId <= 0 || o.SprayLaneUrl == "" {
		return nil
	}
	prefixes, err := SourcePoolPrefixes(o.SourcePoolId)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"prefixes": prefixes})
	if err != nil {
		return err
	}
	u, err := announceURL(o.SprayLaneUrl)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), laneFetchLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(string(body)))
	if err != nil {
		return WithoutRequestURL(err)
	}
	if ip := net.ParseIP(req.URL.Hostname()); ip != nil {
		req = req.WithContext(netsafe.ContextWithAllowPrivate(ctx, netsafe.IsBlockedIP(ip)))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := laneHTTPClient.Do(req)
	if err != nil {
		return WithoutRequestURL(err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", strings.TrimSpace(string(msg)))
	}
	return nil
}

var laneInFlight sync.Map

// FetchSprayLaneAsync fetches in the background; a fetch already running for the outbound is not doubled.
func FetchSprayLaneAsync(id int) {
	if _, busy := laneInFlight.LoadOrStore(id, true); busy {
		return
	}
	go func() {
		defer laneInFlight.Delete(id)
		if err := FetchSprayLane(id, time.Now()); err != nil {
			logger.Warningf("spray lane: outbound %d: %v", id, err)
		}
	}()
}

// RefreshSprayLanes starts a fetch for every outbound with a lane URL that is due at now.
func RefreshSprayLanes(now time.Time) {
	var outs []*model.AwgOutbound
	if err := database.GetDB().Where("enable = ? AND spray_lane_url <> ''", true).Find(&outs).Error; err != nil {
		return
	}
	for _, o := range outs {
		var c model.AwgOutboundLane
		st := laneState{}
		eff := 0
		if database.GetDB().First(&c, o.Id).Error == nil {
			st = laneState{fetchedAt: unixOrZero(c.FetchedAt), checkedAt: unixOrZero(c.CheckedAt), fails: c.Fails}
			if doc, err := spraydoc.Parse([]byte(c.Doc)); err == nil {
				var ep struct {
					Endpoint string `json:"endpoint"`
				}
				_ = json.Unmarshal([]byte(o.Settings), &ep)
				if l, err := pickDocLane(doc, ep.Endpoint); err == nil {
					st.epoch = addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, c.FetchedAt)
					eff = addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now.Unix())
				}
			}
		}
		if laneDue(st, now, eff) {
			FetchSprayLaneAsync(o.Id)
		}
	}
}

func unixOrZero(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0)
}

// SprayLaneStatus is what the outbound list shows of a lane taken from a subscription.
type SprayLaneStatus struct {
	FetchedAt  int64  `json:"fetchedAt"`
	CheckedAt  int64  `json:"checkedAt"`
	Error      string `json:"error,omitempty"`
	PoolError  string `json:"poolError,omitempty"`
	Lane       string `json:"lane,omitempty"`
	Epoch      int    `json:"epoch,omitempty"`
	ListenPort int    `json:"listenPort,omitempty"`
	// ClientPool is the effective client pool of the lane and where it came from.
	ClientPoolOrigin   string   `json:"clientPoolOrigin,omitempty"`
	ClientPoolPrefixes []string `json:"clientPoolPrefixes,omitempty"`
	// EndpointReplacedBy is the pool main address the tunnel dials instead of the typed endpoint.
	EndpointReplacedBy string `json:"endpointReplacedBy,omitempty"`
}

// SprayLaneStatuses reports the fetch state of every outbound that has a lane URL, keyed by outbound id.
func SprayLaneStatuses(outs []*model.AwgOutbound, now int64) map[int]SprayLaneStatus {
	res := map[int]SprayLaneStatus{}
	for _, o := range outs {
		if o.SprayLaneUrl == "" {
			continue
		}
		var c model.AwgOutboundLane
		st := SprayLaneStatus{}
		if database.GetDB().First(&c, o.Id).Error == nil {
			st.FetchedAt, st.CheckedAt, st.Error = c.FetchedAt, c.CheckedAt, c.Error
			st.PoolError = c.PoolError
			if doc, err := spraydoc.Parse([]byte(c.Doc)); err == nil {
				var ep struct {
					Endpoint string `json:"endpoint"`
				}
				_ = json.Unmarshal([]byte(o.Settings), &ep)
				if l, err := pickDocLane(doc, ep.Endpoint); err == nil {
					st.Lane, st.ListenPort = l.Lane, l.ListenPort
					if l.ClientPool != nil {
						st.ClientPoolOrigin, st.ClientPoolPrefixes = l.ClientPool.Origin, l.ClientPool.Prefixes
					}
					if eff, replaced, err := laneEndpoint(l, ep.Endpoint); err == nil && replaced {
						st.EndpointReplacedBy = eff
					}
					st.Epoch = addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now)
				}
			}
		}
		if _, err := laneURLEntry(o, now); err != nil && st.Error == "" && st.FetchedAt > 0 {
			st.Error = err.Error()
		}
		res[o.Id] = st
	}
	return res
}
