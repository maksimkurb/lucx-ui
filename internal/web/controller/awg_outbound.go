// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package controller

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/awg"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/sprayclient"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// AwgOutboundController exposes CRUD + status/test endpoints for client-mode
// AmneziaWG outbounds. Routes are registered under /panel/api/awg-outbounds/*
// (see the LUCX-HOOK block in internal/web/controller/api.go). Each outbound
// owns a kernel AWG interface named "awgo-{Id}" that the reconcile job
// (Task 7) keeps in sync with the DB row; this controller only reads the live
// state via awg.GetManager() for status/test, and mutates the DB row — the
// reconcile loop is what actually brings the interface up/down.
//
// xrayService is held (zero-value is safe — RestartXray takes the
// package-level lock, no fields touched) so the mutating handlers can force
// Xray to regenerate its config after a successful DB write. This mirrors
// the InboundController pattern: AWG outbounds inject `freedom` outbounds
// with a `sockopt.interface` of `awgo-{Id}` into the Xray config, so any
// add/del/update/enable change MUST trigger a config regeneration or Xray
// keeps running with a stale outbound pointing at a now-missing interface
// (the silent-default-route hazard the spec warns about).
//
// Force-restart is used rather than SetToNeedRestart (the flag the
// InboundController uses) because tryHotApply's core-API path silently
// failed to add freedom outbounds bound to a kernel interface in live
// testing — config.json stayed stale and the running Xray never saw the
// new outbound until a manual force-restart. A synchronous restart
// guarantees the outbound is regenerated into config.json.
type AwgOutboundController struct {
	svc         *service.AwgOutboundService
	xrayService service.XrayService
}

// NewAwgOutboundController creates a new AwgOutboundController bound to the
// given gin group and registers its 8 routes. Mirrors NewInboundController's
// self-registering constructor style.
func NewAwgOutboundController(g *gin.RouterGroup) *AwgOutboundController {
	a := &AwgOutboundController{svc: &service.AwgOutboundService{}}
	a.initRouter(g)
	return a
}

func (a *AwgOutboundController) initRouter(g *gin.RouterGroup) {
	g.GET("/list", a.list)
	g.POST("/add", a.add)
	g.POST("/del/:id", a.del)
	g.POST("/update/:id", a.update)
	g.POST("/enable/:id", a.enable)
	g.GET("/status/:id", a.status)
	g.POST("/test/:id", a.test)
	g.POST("/test-spray/:id", a.testSpray)
	g.POST("/parseConf", a.parseConf)
}

// awgOutboundRow is the list payload: the DB row plus a human-readable Status
// string derived from the live kernel interface. Status is one of:
//   - "up; handshake <dur> ago; rx=N tx=N"          — interface is up
//   - "down (fallback to default route active — WARNING)" — interface down,
//     traffic is bypassing the VPN via the so fallback. The WARNING is the
//     critical safety signal from the spec: a down outbound looks like an
//     open pipe, not a closed one.
//   - "disabled"                                     — row.Enable == false
type awgOutboundRow struct {
	*model.AwgOutbound
	Status string `json:"status"`
	// SprayLane is the fetch state of a lane taken from a subscription URL.
	SprayLane *service.SprayLaneStatus `json:"sprayLane,omitempty"`
	// SubscriptionRemark names the outbound subscription that manages this tunnel (see AwgOutbound.SubscriptionId).
	SubscriptionRemark string `json:"subscriptionRemark,omitempty"`
}

// list returns every AWG outbound row, augmented with a live status string.
func (a *AwgOutboundController) list(c *gin.Context) {
	outbounds, err := a.svc.GetOutbounds()
	if err != nil {
		jsonMsg(c, "awg-outbound: failed to list", err)
		return
	}
	rows := make([]awgOutboundRow, 0, len(outbounds))
	lanes := service.SprayLaneStatuses(outbounds, time.Now().Unix())
	subNames := service.SubscriptionRemarks(outbounds)
	m := awg.GetManager()
	for _, o := range outbounds {
		r := awgOutboundRow{AwgOutbound: o, SubscriptionRemark: subNames[o.SubscriptionId]}
		if st, ok := lanes[o.Id]; ok {
			r.SprayLane = &st
		}
		if o.Enable {
			ifname := "awgo-" + strconv.Itoa(o.Id)
			age, rx, tx, ok := m.CollectClientTraffic(ifname)
			if ok {
				r.Status = fmt.Sprintf("up; handshake %s ago; rx=%d tx=%d", age.Round(time.Second), rx, tx)
			} else {
				r.Status = "down (fallback to default route active — WARNING)"
			}
		} else {
			r.Status = "disabled"
		}
		rows = append(rows, r)
	}
	jsonObj(c, rows, nil)
}

// add persists a new AWG outbound row. Tag uniqueness + default Settings are
// filled in by the service.
func (a *AwgOutboundController) add(c *gin.Context) {
	var o model.AwgOutbound
	if err := c.ShouldBindJSON(&o); err != nil {
		jsonMsg(c, "awg-outbound: invalid body", err)
		return
	}
	out, err := a.svc.AddOutbound(&o)
	if err != nil {
		jsonMsg(c, "awg-outbound: add failed", err)
		return
	}
	// A new outbound means a new `freedom` outbound + `awgo-{Id}` interface
	// reference must be injected into the Xray config. Force-restart instead
	// of SetToNeedRestart: tryHotApply's core-API path silently failed to add
	// freedom outbounds bound to a kernel interface (sockopt.interface) in
	// live testing — config.json stayed stale and the running Xray never saw
	// the new outbound until a manual force-restart. A synchronous restart
	// guarantees the outbound is regenerated into config.json (caught live on
	// awgo-upstream: hot-apply said "no restart needed" but the outbound was
	// missing from running Xray for ~6 min until force-restart).
	if err := a.xrayService.RestartXray(true); err != nil {
		logger.Warning("awg-outbound: force-restart Xray after add failed:", err)
	}
	if out.SprayLaneUrl != "" {
		service.FetchSprayLaneAsync(out.Id)
	}
	jsonObj(c, out, nil)
}

// del removes a row and tears down the kernel interface immediately rather
// than waiting for the 10s reconcile tick — important so a deleted outbound
// stops carrying traffic right away.
func (a *AwgOutboundController) del(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "awg-outbound: bad id", err)
		return
	}
	if err := a.svc.DelOutbound(id); err != nil {
		jsonMsg(c, "awg-outbound: del failed", err)
		return
	}
	_ = awg.GetManager().RemoveClient("awgo-" + strconv.Itoa(id))
	// Removed outbounds must be dropped from the Xray config too, otherwise
	// the `freedom` outbound keeps referencing the now-deleted `awgo-{Id}`
	// interface and silently falls back to the default route. Force-restart
	// for the same reason as add — hot-apply does not reliably drop a
	// sockopt-bound freedom outbound (see add comment).
	if err := a.xrayService.RestartXray(true); err != nil {
		logger.Warning("awg-outbound: force-restart Xray after del failed:", err)
	}
	jsonObj(c, nil, nil)
}

// update overwrites a row. Tag uniqueness is re-checked by the service.
func (a *AwgOutboundController) update(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "awg-outbound: bad id", err)
		return
	}
	var o model.AwgOutbound
	if err := c.ShouldBindJSON(&o); err != nil {
		jsonMsg(c, "awg-outbound: invalid body", err)
		return
	}
	o.Id = id
	if err := a.svc.UpdateOutbound(&o); err != nil {
		jsonMsg(c, "awg-outbound: update failed", err)
		return
	}
	// Settings/Tag changes can alter the Xray outbound (e.g. tag rename, MTU,
	// interface binding). Force-restart — see add comment.
	if err := a.xrayService.RestartXray(true); err != nil {
		logger.Warning("awg-outbound: force-restart Xray after update failed:", err)
	}
	if o.SprayLaneUrl != "" {
		service.FetchSprayLaneAsync(o.Id)
	}
	jsonObj(c, o, nil)
}

// enable toggles row.Enable. Body: {"enable": bool}. The reconcile loop is
// what actually brings the kernel interface up/down in response.
func (a *AwgOutboundController) enable(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "awg-outbound: bad id", err)
		return
	}
	// Both json and form tags: ShouldBind picks the binder by Content-Type, so
	// the endpoint accepts the JSON body the frontend sends and still parses a
	// form-urlencoded fallback. The bind error is checked, not discarded — the
	// old `_ = ShouldBindJSON` silently left Enable=false on any parse failure,
	// which turned "enable" into "disable" when the body arrived form-encoded
	// (lucx.69).
	var body struct {
		Enable bool `json:"enable" form:"enable"`
	}
	if err := c.ShouldBind(&body); err != nil {
		jsonMsg(c, "awg-outbound: bad request body", err)
		return
	}
	if err := a.svc.SetOutboundEnable(id, body.Enable); err != nil {
		jsonMsg(c, "awg-outbound: enable failed", err)
		return
	}
	// Toggling enable adds/removes the `freedom` outbound (and its
	// `awgo-{Id}` sockopt binding) from the Xray config. Force-restart —
	// see add comment.
	if err := a.xrayService.RestartXray(true); err != nil {
		logger.Warning("awg-outbound: force-restart Xray after enable failed:", err)
	}
	jsonObj(c, nil, nil)
}

// status returns the live kernel state for one outbound. `up` is false when
// the interface is missing or has never completed a handshake — in that case
// rx/tx are zero and the operator should treat the outbound as down (traffic
// is bypassing the VPN via so fallback).
func (a *AwgOutboundController) status(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "awg-outbound: bad id", err)
		return
	}
	o, err := a.svc.GetOutbound(id)
	if err != nil {
		jsonMsg(c, "awg-outbound: not found", err)
		return
	}
	ifname := "awgo-" + strconv.Itoa(o.Id)
	age, rx, tx, ok := awg.GetManager().CollectClientTraffic(ifname)
	jsonObj(c, gin.H{
		"up":           ok,
		"handshakeAge": age.Round(time.Second).String(),
		"rx":           rx,
		"tx":           tx,
		"ifname":       ifname,
	}, nil)
}

// test proves the tunnel carries traffic with an HTTP request bound to the
// "awgo-{Id}" interface (the panel's connectivity-check URL, expecting 204/200):
// a successful handshake is necessary but not sufficient, and ICMP cannot be
// used because the server AWG inbound hands only TCP/UDP to Xray. Ping runs
// as an informational extra and never fails the test. A down interface
// short-circuits with a clear message.
func (a *AwgOutboundController) test(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "awg-outbound: bad id", err)
		return
	}
	o, err := a.svc.GetOutbound(id)
	if err != nil {
		jsonMsg(c, "awg-outbound: not found", err)
		return
	}
	ifname := "awgo-" + strconv.Itoa(o.Id)
	if _, _, _, ok := awg.GetManager().CollectClientTraffic(ifname); !ok {
		jsonMsg(c, "interface "+ifname+" is down — traffic bypasses VPN", nil)
		return
	}
	url, _ := (&service.SettingService{}).GetXrayOutboundTestUrl()
	if strings.TrimSpace(url) == "" {
		url = awgProbeURL
	}
	v6 := strings.Contains(o.Settings, "fd00::") || strings.Contains(o.Settings, "::/128")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	status, ms, err := awgHTTPProbe(ctx, ifname, url, bindToDevice)
	info := awgPingInfo(ctx, ifname, v6)
	if err != nil {
		jsonMsg(c, fmt.Sprintf("HTTP check failed through %s (%s): %v. %s", ifname, url, err, info), err)
		return
	}
	jsonObj(c, gin.H{
		"ok":         true,
		"latency_ms": ms,
		"status":     status,
		"raw":        fmt.Sprintf("GET %s via %s: HTTP %d in %d ms. %s", url, ifname, status, ms, info),
	}, nil)
}

// parsePingLatency extracts the avg latency (ms, integer-truncated) from a
// `ping` rtt summary line. Handles both the IPv4 form
//
//	"rtt min/avg/max/mdev = 12.345/14.567/16.789/1.234 ms"
//
// and the IPv6 "round-trip min/avg/max/mdev = ..." form — both contain the
// substring "avg" and use a "/"-separated quartet after "=". Returns 0 when
// no summary line is found (caller still has the raw output).
func parsePingLatency(out string) int {
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, "avg") {
			continue
		}
		parts := strings.Split(line, "=")
		if len(parts) < 2 {
			continue
		}
		vals := strings.TrimSpace(parts[1])
		i := strings.Index(vals, "/")
		if i < 0 {
			continue
		}
		rest := vals[i+1:]
		j := strings.Index(rest, "/")
		if j < 0 {
			continue
		}
		avg := rest[:j]
		var ms int
		_, _ = fmt.Sscanf(avg, "%d", &ms)
		return ms
	}
	return 0
}

// testSpray is the diagnostics self-test: N fresh HTTP requests through the tunnel, then the
// counters and the sizes of the dynamic sets of the client rules. It uses the same HTTP probe
// as test, because ICMP proves nothing about a working tunnel.
func (a *AwgOutboundController) testSpray(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "bad id", err)
		return
	}
	o, err := a.svc.GetOutbound(id)
	if err != nil {
		jsonMsg(c, "not found", err)
		return
	}
	ifname := "awgo-" + strconv.Itoa(o.Id)
	if _, _, _, ok := awg.GetManager().CollectClientTraffic(ifname); !ok {
		jsonMsg(c, "interface "+ifname+" is down — traffic bypasses VPN", nil)
		return
	}
	url, _ := (&service.SettingService{}).GetXrayOutboundTestUrl()
	if strings.TrimSpace(url) == "" {
		url = awgProbeURL
	}
	const n = 5
	succeeded := 0
	var lastErr string
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	for i := 0; i < n; i++ {
		if _, _, perr := awgHTTPProbe(ctx, ifname, url, bindToDevice); perr != nil {
			lastErr = perr.Error()
			continue
		}
		succeeded++
	}
	key := "awgo-" + strconv.Itoa(o.Id)
	d, loaded := sprayclient.GetManager().Diag(key)
	pool := sprayclient.GetManager().UsesClientPool(key)
	out := gin.H{
		"ok":         succeeded > 0,
		"requests":   n,
		"succeeded":  succeeded,
		"clientPool": pool,
		"stages":     d.Stages,
		"sets":       d.Sets,
		"rules":      loaded,
	}
	if lastErr != "" {
		out["error"] = lastErr
	}
	jsonObj(c, out, nil)
}

// parseConf parses a pasted awg-quick .conf and returns ClientSettings so the
// "Paste .conf" UI drawer can autofill the form. Thin HTTP wrapper around
// service.ParseConf (Task 4 exported it directly — no ParseConfExposed alias).
func (a *AwgOutboundController) parseConf(c *gin.Context) {
	var body struct {
		Conf string `json:"conf"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, "awg-outbound: invalid body", err)
		return
	}
	s, err := service.ParseConf(body.Conf)
	if err != nil {
		jsonMsg(c, "awg-outbound: parse failed", err)
		return
	}
	jsonObj(c, s, nil)
}
