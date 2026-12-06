// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sub

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// defaultPoolN is how many addresses of the primary family a host entry expands to.
const defaultPoolN = 3

// fallbackPoolN is the number of addresses of the other family, kept as a fallback.
const fallbackPoolN = 2

// hostPool is a host's spray profile resolved against its lane and pool.
type hostPool struct {
	spec    addrpool.Spec
	lane    *model.InboundLane
	profile *model.SprayProfile
	udp     bool
}

func randomSeed() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint64(b[:])
}

func (s *SubService) hostPoolFor(h *model.Host) *hostPool {
	if h.SprayProfileId == 0 {
		return nil
	}
	if hp, ok := s.poolByHost[h.Id]; ok {
		return hp
	}
	hp := loadHostPool(h)
	if s.poolByHost == nil {
		s.poolByHost = map[int]*hostPool{}
	}
	s.poolByHost[h.Id] = hp
	return hp
}

func loadHostPool(h *model.Host) *hostPool {
	profile, err := (&service.SprayProfileService{}).Get(h.SprayProfileId)
	if err != nil || addrpool.ValidatePickLane(addrpool.Lane(profile.Lane), addrpool.Mode(profile.Pick)) != nil || !addrpool.ClassALane(addrpool.Lane(profile.Lane)) {
		return nil
	}
	var ib model.Inbound
	if err := database.GetDB().First(&ib, h.InboundId).Error; err != nil {
		return nil
	}
	if ib.NodeID != nil {
		// The lane lives on the node: its pool and lane come from the node's hello.
		rl, err := service.ResolveNodeLane(*ib.NodeID, func(l nodetype.HelloLane) bool { return l.Port == ib.Port && l.Lane == profile.Lane })
		if err != nil || len(rl.Spec.Prefixes) == 0 {
			return nil
		}
		return &hostPool{spec: rl.Spec, lane: rl.Lane, profile: profile, udp: inboundUsesUDP(&ib)}
	}
	lanes, err := (&service.InboundLaneService{}).List(h.InboundId)
	if err != nil {
		return nil
	}
	var lane *model.InboundLane
	for _, l := range lanes {
		if l.Enable && l.Lane == profile.Lane {
			lane = l
		}
	}
	if lane == nil {
		return nil
	}
	spec, err := (&service.AddressPoolService{}).Resolve(lane.PoolId)
	if err != nil || len(spec.Prefixes) == 0 {
		return nil
	}
	return &hostPool{spec: spec, lane: lane, profile: profile, udp: inboundUsesUDP(&ib)}
}

// inboundUsesUDP reports whether the client side of ib is a UDP transport that finalmask udphop can hop.
func inboundUsesUDP(ib *model.Inbound) bool {
	if ib.Protocol == model.Hysteria {
		return true
	}
	var stream struct {
		Network       string `json:"network"`
		XhttpSettings any    `json:"xhttpSettings"`
		TLSSettings   struct {
			Alpn []string `json:"alpn"`
		} `json:"tlsSettings"`
	}
	if json.Unmarshal([]byte(ib.StreamSettings), &stream) != nil {
		return false
	}
	switch stream.Network {
	case "kcp", "hysteria":
		return true
	case "xhttp":
		return slices.Contains(stream.TLSSettings.Alpn, "h3")
	}
	return false
}

// poolHostEndpoints expands a host with a spray profile into entries over pool addresses:
// the requester's own family first, the other as a fallback, each with a lane port.
func (s *SubService) poolHostEndpoints(h *model.Host, defaultDest string, defaultPort int) ([]map[string]any, bool) {
	hp := s.hostPoolFor(h)
	if hp == nil {
		return nil, false
	}
	n := hp.profile.N
	if n <= 0 {
		n = defaultPoolN
	}
	order := []bool{true, false}
	if s.poolV4First {
		order = []bool{false, true}
	}
	shared := s.sharedHostSni(h)
	var eps []map[string]any
	for i, v6 := range order {
		count := n
		if i > 0 {
			count = min(n, fallbackPoolN)
		}
		fam := hp.spec.Family(v6)
		if len(fam.Prefixes) == 0 {
			continue
		}
		fam.Canonical6, fam.Canonical4 = hp.spec.Canonical6, hp.spec.Canonical4
		addrs := addrpool.Pick(fam, count, randomSeed())
		for _, a := range addrs {
			hCopy := *h
			hCopy.Address = a.String()
			hCopy.Port = hp.lanePort(len(eps))
			hCopy.Sni = endpointSni(h, shared)
			if hp.udp {
				hCopy.FinalMask = hp.hopMask(h.FinalMask, fam, addrs)
			}
			if len(addrs)*len(order) > 1 {
				hCopy.Remark = fmt.Sprintf("%s - %d", h.Remark, len(eps)+1)
			}
			eps = append(eps, hostToExternalProxyMap(&hCopy, defaultDest, defaultPort))
		}
	}
	return eps, len(eps) > 0
}

// lanePort spreads entries over the lane range so each one starts on a different port.
func (hp *hostPool) lanePort(i int) int {
	span := hp.lane.PortEnd - hp.lane.PortStart + 1
	return hp.lane.PortStart + int((randomSeed()+uint64(i))%uint64(span))
}

// hopMask merges a udphop mask over the picked subnets into the host's own finalmask.
func (hp *hostPool) hopMask(base string, fam addrpool.Spec, addrs []netip.Addr) string {
	seen := map[string]bool{}
	var subnets []string
	for _, a := range addrs {
		u := fam.UnitPrefix(a).String()
		if !seen[u] {
			seen[u] = true
			subnets = append(subnets, u)
		}
	}
	settings := map[string]any{
		"mode": "perconnremote", "remoteIPs": subnets,
		"remotePorts": fmt.Sprintf("%d-%d", hp.lane.PortStart, hp.lane.PortEnd),
	}
	if hp.profile.Pick == string(addrpool.PickInterval) {
		settings["mode"] = "intervalremote"
		settings["interval"] = strings.TrimSpace(hp.profile.IntervalSec)
	}
	masks := map[string]any{"udp": []any{map[string]any{"type": "udphop", "settings": settings}}}
	var baseMap any
	if base != "" {
		var m map[string]any
		if json.Unmarshal([]byte(base), &m) == nil {
			baseMap = m
		}
	}
	if merged, ok := marshalFinalMask(mergeFinalMask(baseMap, masks)); ok {
		return merged
	}
	return base
}

// setRequester remembers the family of the requesting address, so a pool host lists that family first.
func (s *SubService) setRequester(c *gin.Context) {
	a, err := netip.ParseAddr(subscriptionClientIP(c))
	s.poolV4First = err == nil && a.Unmap().Is4()
}
