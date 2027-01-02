// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0
package service

import (
	"errors"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraylive"
)

// LiveConfig says which packets belong to a lane: its pool, its server ports and its client pools.
func (s *InboundLaneService) LiveConfig(id int, now int64) (spraylive.Config, error) {
	var cfg spraylive.Config
	l, err := s.Get(id)
	if err != nil {
		return cfg, err
	}
	var ib model.Inbound
	if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil {
		return cfg, err
	}
	if !l.Enable || !ib.Enable || ib.NodeID != nil {
		return cfg, errors.New("the lane is off: enable the lane and its inbound")
	}
	spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
	if err != nil {
		return cfg, err
	}
	cfg.Prefixes, cfg.PortStart, cfg.PortEnd = spec.Prefixes, l.PortStart, l.PortEnd
	for _, p := range ClientPoolsForInbound(l.InboundId, now) {
		cfg.Clients = append(cfg.Clients, spraylive.Client{Key: p.Key, Name: p.Name, Prefixes: p.Prefixes})
	}
	return cfg, nil
}
