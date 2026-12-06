// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// HostPlan is what the panel needs to expand a host with a spray profile into pool addresses.
type HostPlan struct {
	ProfileId  int      `json:"profileId"`
	InboundId  int      `json:"inboundId"`
	Prefixes   []string `json:"prefixes"`
	Ban6       int      `json:"ban6"`
	Ban4       int      `json:"ban4"`
	Canonical6 string   `json:"canonical6"`
	Canonical4 string   `json:"canonical4"`
	PortStart  int      `json:"portStart"`
	PortEnd    int      `json:"portEnd"`
	N          int      `json:"n"`
}

// HostPlans lists every class A profile against every enabled local hop lane, the same pairing the
// subscription server uses. Lanes that live on a node are not listed: their pools come from the node.
func (s *SprayProfileService) HostPlans() ([]HostPlan, error) {
	profiles, err := s.List()
	if err != nil {
		return nil, err
	}
	lanes, err := (&InboundLaneService{}).List(0)
	if err != nil {
		return nil, err
	}
	out := []HostPlan{}
	for _, p := range profiles {
		if !addrpool.ClassALane(addrpool.Lane(p.Lane)) {
			continue
		}
		for _, l := range lanes {
			if !l.Enable || l.Lane != p.Lane {
				continue
			}
			spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
			if err != nil || len(spec.Prefixes) == 0 {
				continue
			}
			plan := HostPlan{
				ProfileId: p.Id, InboundId: l.InboundId, Ban6: spec.Ban6, Ban4: spec.Ban4,
				PortStart: l.PortStart, PortEnd: l.PortEnd, N: p.N,
			}
			for _, pf := range spec.Prefixes {
				plan.Prefixes = append(plan.Prefixes, pf.String())
			}
			if spec.Canonical6.IsValid() {
				plan.Canonical6 = spec.Canonical6.String()
			}
			if spec.Canonical4.IsValid() {
				plan.Canonical4 = spec.Canonical4.String()
			}
			out = append(out, plan)
		}
	}
	return out, nil
}
