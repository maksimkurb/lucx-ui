// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"fmt"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

// SprayRulesRequest asks for the client rules of one inbound lane.
type SprayRulesRequest struct {
	LaneId       int    `json:"laneId" form:"laneId" validate:"required" example:"1"`
	Format       string `json:"format" form:"format" validate:"oneof=openwrt nft iptables" example:"openwrt"`
	V6           bool   `json:"v6" form:"v6" example:"true"`
	Pick         string `json:"pick" form:"pick" example:"packet"`
	IntervalSec  int    `json:"intervalSec" form:"intervalSec" example:"30"`
	WanDev       string `json:"wanDev" form:"wanDev" example:"wan"`
	ClientListen int    `json:"clientListen" form:"clientListen" example:"51821"`
	S4           int    `json:"s4" form:"s4" example:"0"`
	FetchURL     string `json:"fetchUrl" form:"fetchUrl" example:""`
}

// SprayRulesService renders client rule bundles from the stored lanes.
type SprayRulesService struct{}

// Build renders the bundle for req at time now (unix seconds).
func (s *SprayRulesService) Build(req SprayRulesRequest, now int64) (spraysnippet.Bundle, error) {
	var l model.InboundLane
	if err := database.GetDB().First(&l, req.LaneId).Error; err != nil {
		return spraysnippet.Bundle{}, fmt.Errorf("lane %d does not exist", req.LaneId)
	}
	var ib model.Inbound
	if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil {
		return spraysnippet.Bundle{}, fmt.Errorf("inbound %d does not exist", l.InboundId)
	}
	spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
	if err != nil {
		return spraysnippet.Bundle{}, err
	}
	mode := addrpool.Mode(req.Pick)
	if mode == "" {
		mode = defaultPick(addrpool.Lane(l.Lane))
	}
	if req.IntervalSec == 0 {
		req.IntervalSec = 30
	}
	return spraysnippet.Render(spraysnippet.Params{
		Format: spraysnippet.Format(req.Format), Lane: addrpool.Lane(l.Lane), Pick: mode, V6: req.V6,
		Spec: spec, Cfg: laneConfig(&l), Plan: lanePlan(&l, spec),
		Epoch:      addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now),
		ServerPort: ib.Port, ClientListen: req.ClientListen, WanDev: req.WanDev,
		IntervalSec: req.IntervalSec, S4: req.S4, FetchURL: req.FetchURL,
	})
}

func defaultPick(l addrpool.Lane) addrpool.Mode {
	if l == addrpool.LaneMirror {
		return addrpool.PickMirror
	}
	return addrpool.PickPacket
}

// ForSubId finds the first enabled class B lane (optionally laneId) on the inbounds of the client with subId.
func (s *SprayRulesService) ForSubId(subId string, laneId int, req SprayRulesRequest) (spraysnippet.Bundle, error) {
	var ids []int
	err := database.GetDB().Table("client_inbounds").
		Joins("JOIN clients ON clients.id = client_inbounds.client_id").
		Where("clients.sub_id = ? AND clients.sub_id <> '' AND clients.enable = ? AND (clients.expiry_time <= 0 OR clients.expiry_time > ?)", subId, true, time.Now().UnixMilli()).Pluck("client_inbounds.inbound_id", &ids).Error
	if err != nil || len(ids) == 0 {
		return spraysnippet.Bundle{}, fmt.Errorf("subscription not found")
	}
	var lanes []*model.InboundLane
	q := database.GetDB().Where("enable = ? AND inbound_id IN ? AND lane <> ?", true, ids, string(addrpool.LaneHop)).Order("id")
	if laneId > 0 {
		q = q.Where("id = ?", laneId)
	}
	if err := q.Find(&lanes).Error; err != nil || len(lanes) == 0 {
		return spraysnippet.Bundle{}, fmt.Errorf("no router rules for this subscription")
	}
	req.LaneId = lanes[0].Id
	return s.Build(req, time.Now().Unix())
}
