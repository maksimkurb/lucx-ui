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
		doc.Lanes = append(doc.Lanes, spraydoc.Lane{
			HelloLane: helloLane(l, &ib, spec), Pool: helloPool(l.PoolId, spec), S4: inboundS4(&ib), ListenPort: listen,
		})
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
