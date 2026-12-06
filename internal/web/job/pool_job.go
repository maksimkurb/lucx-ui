// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package job

import (
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/eventbus"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/ip6tunnel"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/ndproxy"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/sprayclient"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// PoolJob keeps IPv6 tunnels and inbound lane tables converged with the database.
type PoolJob struct {
	tunnels service.Ipv6TunnelService
	lanes   service.InboundLaneService
}

// NewPoolJob creates the job and routes tunnel state changes to the event bus.
func NewPoolJob() *PoolJob {
	ip6tunnel.GetManager().OnChange = publishTunnelChange
	sprayclient.GetManager().Start()
	return new(PoolJob)
}

func publishTunnelChange(c ip6tunnel.Change) {
	if EventBus == nil {
		return
	}
	typ := eventbus.EventIp6TunnelUp
	if c.To == ip6tunnel.StateError {
		typ = eventbus.EventIp6TunnelDown
	} else if c.To != ip6tunnel.StateUp {
		return
	}
	EventBus.Publish(eventbus.Event{Type: typ, Source: c.Name, Data: c.Detail, Timestamp: time.Now()})
}

// Run converges tunnels once.
func (j *PoolJob) Run() {
	cfgs, local, err := j.tunnels.ManagerConfigs()
	if err != nil {
		logger.Warning("pool job: load tunnels failed:", err)
		return
	}
	ip6tunnel.GetManager().Reconcile(cfgs, local)
	tables, err := j.lanes.NftTables(time.Now().Unix())
	if err != nil {
		logger.Warning("pool job: load lanes failed:", err)
		return
	}
	spraynft.GetManager().Reconcile(tables)
	service.RefreshSprayLanes(time.Now())
	entries := service.SprayClientEntries(time.Now().Unix())
	sprayclient.GetManager().Reconcile(entries)
	ndproxy.GetManager().Reconcile(service.NdpProxyWants(tables, entries))
}
