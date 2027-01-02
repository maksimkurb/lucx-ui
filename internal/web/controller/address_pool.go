// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package controller

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/ip6tunnel"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraylive"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// PoolController serves IPv6 tunnels, address pools, inbound lanes and spray profiles.
type PoolController struct {
	tunnels  service.Ipv6TunnelService
	pools    service.AddressPoolService
	lanes    service.InboundLaneService
	profiles service.SprayProfileService
	rules    service.SprayRulesService
}

// NewPoolController registers the four route groups under api.
func NewPoolController(api *gin.RouterGroup) *PoolController {
	p := &PoolController{}
	t := api.Group("/ip6tunnels")
	t.GET("/list", p.tunnelList)
	t.POST("/add", p.tunnelAdd)
	t.POST("/update/:id", p.tunnelUpdate)
	t.POST("/del/:id", p.tunnelDel)
	t.GET("/status", p.tunnelStatus)
	g := api.Group("/address-pools")
	g.GET("/list", p.poolList)
	g.POST("/add", p.poolAdd)
	g.POST("/update/:id", p.poolUpdate)
	g.POST("/del/:id", p.poolDel)
	l := api.Group("/inbound-lanes")
	l.GET("/list", p.laneList)
	l.POST("/add", p.laneAdd)
	l.POST("/update/:id", p.laneUpdate)
	l.POST("/del/:id", p.laneDel)
	l.POST("/rotate/:id", p.laneRotate)
	l.GET("/status", p.laneStatus)
	l.GET("/stats", p.laneStats)
	l.GET("/live/:id", p.laneLive)
	l.GET("/targets", p.laneTargets)
	s := api.Group("/spray-profiles")
	s.GET("/list", p.profileList)
	s.GET("/host-plans", p.profileHostPlans)
	s.POST("/add", p.profileAdd)
	s.POST("/update/:id", p.profileUpdate)
	s.POST("/del/:id", p.profileDel)
	api.POST("/spray/rules", p.sprayRules)
	return p
}

func pathId(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid id", err)
		return 0, false
	}
	return id, true
}

func bodyOf[T any](c *gin.Context) (*T, bool) {
	var v T
	if err := c.ShouldBindJSON(&v); err != nil {
		jsonMsg(c, "invalid body", err)
		return nil, false
	}
	return &v, true
}

func (p *PoolController) tunnelList(c *gin.Context) {
	rows, err := p.tunnels.List()
	jsonObj(c, rows, err)
}

func (p *PoolController) tunnelAdd(c *gin.Context) {
	if v, ok := bodyOf[model.Ipv6Tunnel](c); ok {
		out, err := p.tunnels.Add(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) tunnelUpdate(c *gin.Context) {
	id, ok := pathId(c)
	if !ok {
		return
	}
	if v, ok := bodyOf[model.Ipv6Tunnel](c); ok {
		v.Id = id
		out, err := p.tunnels.Update(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) tunnelDel(c *gin.Context) {
	if id, ok := pathId(c); ok {
		jsonObj(c, nil, p.tunnels.Del(id))
	}
}

func (p *PoolController) tunnelStatus(c *gin.Context) {
	rows, err := p.tunnels.List()
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	out := make(map[int]ip6tunnel.Status, len(rows))
	for _, r := range rows {
		if st, ok := ip6tunnel.GetManager().Status(r.Id); ok {
			out[r.Id] = st
		}
	}
	jsonObj(c, out, nil)
}

func (p *PoolController) poolList(c *gin.Context) {
	rows, err := p.pools.List()
	jsonObj(c, rows, err)
}

func (p *PoolController) poolAdd(c *gin.Context) {
	if v, ok := bodyOf[model.AddressPool](c); ok {
		out, err := p.pools.Add(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) poolUpdate(c *gin.Context) {
	id, ok := pathId(c)
	if !ok {
		return
	}
	if v, ok := bodyOf[model.AddressPool](c); ok {
		v.Id = id
		out, err := p.pools.Update(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) poolDel(c *gin.Context) {
	if id, ok := pathId(c); ok {
		jsonObj(c, nil, p.pools.Del(id))
	}
}

func (p *PoolController) laneList(c *gin.Context) {
	inboundId, _ := strconv.Atoi(c.Query("inboundId"))
	rows, err := p.lanes.List(inboundId)
	jsonObj(c, rows, err)
}

func (p *PoolController) laneAdd(c *gin.Context) {
	if v, ok := bodyOf[model.InboundLane](c); ok {
		out, err := p.lanes.Add(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) laneUpdate(c *gin.Context) {
	id, ok := pathId(c)
	if !ok {
		return
	}
	if v, ok := bodyOf[model.InboundLane](c); ok {
		v.Id = id
		out, err := p.lanes.Update(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) laneDel(c *gin.Context) {
	if id, ok := pathId(c); ok {
		jsonObj(c, nil, p.lanes.Del(id))
	}
}

func (p *PoolController) laneRotate(c *gin.Context) {
	if id, ok := pathId(c); ok {
		out, err := p.lanes.Rotate(id)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) laneStatus(c *gin.Context) {
	jsonObj(c, spraynft.GetManager().LastErrors(), nil)
}

func (p *PoolController) laneStats(c *gin.Context) {
	m := spraynft.GetManager()
	out, err := p.lanes.Stats(m.LastErrors(), m.Counters, m.Diag, time.Now().Unix())
	jsonObj(c, out, err)
}

func (p *PoolController) laneLive(c *gin.Context) {
	id, ok := pathId(c)
	if !ok {
		return
	}
	since, _ := strconv.ParseUint(c.Query("since"), 10, 64)
	cfg, err := p.lanes.LiveConfig(id, time.Now().Unix())
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	out, err := spraylive.GetManager().Snapshot(id, cfg, since)
	jsonObj(c, out, err)
}

func (p *PoolController) laneTargets(c *gin.Context) {
	out, err := p.lanes.Targets()
	jsonObj(c, out, err)
}

func (p *PoolController) profileList(c *gin.Context) {
	rows, err := p.profiles.List()
	jsonObj(c, rows, err)
}

func (p *PoolController) profileAdd(c *gin.Context) {
	if v, ok := bodyOf[model.SprayProfile](c); ok {
		out, err := p.profiles.Add(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) profileUpdate(c *gin.Context) {
	id, ok := pathId(c)
	if !ok {
		return
	}
	if v, ok := bodyOf[model.SprayProfile](c); ok {
		v.Id = id
		out, err := p.profiles.Update(v)
		jsonObj(c, out, err)
	}
}

func (p *PoolController) profileDel(c *gin.Context) {
	if id, ok := pathId(c); ok {
		jsonObj(c, nil, p.profiles.Del(id))
	}
}

func (p *PoolController) sprayRules(c *gin.Context) {
	if v, ok := bodyOf[service.SprayRulesRequest](c); ok {
		v.Host = c.Request.Host
		out, err := p.rules.Build(*v, time.Now().Unix())
		jsonObj(c, out, err)
	}
}

func (p *PoolController) profileHostPlans(c *gin.Context) {
	rows, err := p.profiles.HostPlans()
	jsonObj(c, rows, err)
}
