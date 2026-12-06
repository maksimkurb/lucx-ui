// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
)

// SprayDocForSub builds the spray.json document of the class B lanes a subscription can reach;
// inboundId > 0 keeps the lanes of that inbound only.
func SprayDocForSub(subId string, inboundId int, now int64) (spraydoc.Doc, error) {
	lanes, err := subLanes(subId, 0)
	if err != nil {
		return spraydoc.Doc{}, err
	}
	doc := spraydoc.Doc{V: spraydoc.Version, GeneratedAt: now}
	for _, l := range lanes {
		if inboundId > 0 && l.InboundId != inboundId {
			continue
		}
		var ib model.Inbound
		if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil {
			return doc, fmt.Errorf("inbound %d does not exist", l.InboundId)
		}
		spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
		if err != nil {
			continue
		}
		// A canonical lane keeps the client port, so no default is minted for it.
		listen := subClientListen(subId, ib.Id, l.Lane != "canonical")
		ln := spraydoc.Lane{
			HelloLane: helloLane(l, &ib, spec), Pool: helloPool(l.PoolId, spec), S4: inboundS4(&ib), ListenPort: listen,
		}
		ln.ClientPool = ClientPoolForSub(subId, now)
		ln.Digest = ln.ComputeDigest()
		doc.Lanes = append(doc.Lanes, ln)
	}
	if len(doc.Lanes) == 0 {
		return doc, fmt.Errorf("no router rules for this subscription")
	}
	return doc, nil
}

// SprayLaneURL is the spray.json address an AWG outbound uses for inbound inboundId of subscription subId,
// or "" when the inbound has no lane an outbound can apply.
func SprayLaneURL(host, subId string, inboundId int) string {
	var n int64
	database.GetDB().Model(&model.InboundLane{}).
		Where("inbound_id = ? AND enable = ? AND lane <> ?", inboundId, true, "hop").Count(&n)
	if n == 0 || subId == "" {
		return ""
	}
	req := SprayRulesRequest{SubId: subId, Host: host}
	u := (&SprayRulesService{}).subURL(req, "spray.json", false)
	base, _, _ := strings.Cut(u, "?")
	return base + "?inbound=" + strconv.Itoa(inboundId)
}

// SprayLaneMainAddress is the main (canonical) pool address an AWG client of inbound ib must connect to
// for its enabled lane to apply: IPv6 when the pool has one, else IPv4; "" when the inbound has no such lane.
func SprayLaneMainAddress(ib *model.Inbound) string {
	if ib == nil || database.GetDB() == nil {
		return ""
	}
	if ib.NodeID != nil {
		rl, err := ResolveNodeLane(*ib.NodeID, func(l nodetype.HelloLane) bool {
			return l.Port == ib.Port && !addrpool.ClassALane(addrpool.Lane(l.Lane))
		})
		if err != nil {
			return ""
		}
		return mainAddress(rl.Spec)
	}
	var lanes []model.InboundLane
	database.GetDB().Where("inbound_id = ? AND enable = ? AND lane <> ?", ib.Id, true, string(addrpool.LaneHop)).
		Order("id").Find(&lanes)
	for _, l := range lanes {
		if spec, err := (&AddressPoolService{}).Resolve(l.PoolId); err == nil {
			if a := mainAddress(spec); a != "" {
				return a
			}
		}
	}
	return ""
}

func mainAddress(spec addrpool.Spec) string {
	switch {
	case spec.Canonical6.IsValid():
		return spec.Canonical6.String()
	case spec.Canonical4.IsValid():
		return spec.Canonical4.String()
	}
	return ""
}

// SprayLaneEndpointHost is the endpoint host an AWG client of ib must use for its lane to apply:
// the pool main address, unless the inbound sets its own share address. "" keeps the usual address.
func SprayLaneEndpointHost(ib *model.Inbound) string {
	if ib.ShareAddrStrategy == "custom" && strings.TrimSpace(ib.ShareAddr) != "" {
		return ""
	}
	return SprayLaneMainAddress(ib)
}
