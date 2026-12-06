// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"os"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
)

// hopFlowsPerClient is the assumed number of live hop connections one client keeps in conntrack.
const hopFlowsPerClient = 4

// LaneStat is what the lanes table shows per lane: state, error, counters and the epoch in force.
type LaneStat struct {
	State   string `json:"state"` // up, error or off
	Error   string `json:"error,omitempty"`
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
	Epoch   int    `json:"epoch"`
	// ConntrackEstimate is set for hop lanes: entries the lane may hold, with the host limit when known.
	ConntrackEstimate int `json:"conntrackEstimate,omitempty"`
	ConntrackMax      int `json:"conntrackMax,omitempty"`
	// Stages and Sets are the diagnostics of a spray lane: counters per stage and
	// the number of distinct addresses and ports seen in the last ten minutes.
	Stages map[string]spraynft.Counter `json:"stages,omitempty"`
	Sets   map[string]int              `json:"sets,omitempty"`
}

// Stats builds the status of every lane from the manager's errors and counters.
func (s *InboundLaneService) Stats(errs map[int]string, counters func(inboundId int) (map[string]spraynft.Counter, bool), diag func(inboundId int) (spraynft.Diag, bool), now int64) (map[int]LaneStat, error) {
	lanes, err := s.List(0)
	if err != nil {
		return nil, err
	}
	out := make(map[int]LaneStat, len(lanes))
	type loaded struct {
		c  map[string]spraynft.Counter
		d  spraynft.Diag
		ok bool
	}
	cache := map[int]loaded{}
	for _, l := range lanes {
		st := LaneStat{State: "off", Epoch: addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now)}
		if l.Enable {
			st.State = "up"
			if e, bad := errs[l.InboundId]; bad {
				st.State, st.Error = "error", e
			}
			c, seen := cache[l.InboundId]
			if !seen {
				c.c, c.ok = counters(l.InboundId)
				if diag != nil {
					c.d, _ = diag(l.InboundId)
				}
				cache[l.InboundId] = c
			}
			if !c.ok && st.State == "up" {
				// No table in the kernel: the inbound is disabled, on a node, or not applied yet.
				st.State = "off"
			}
			st.Packets, st.Bytes = c.c[l.Lane].Packets, c.c[l.Lane].Bytes
			if l.Lane == string(addrpool.LaneSpray) {
				st.Stages, st.Sets = map[string]spraynft.Counter{}, map[string]int{}
				for k, v := range c.d.Stages {
					if strings.HasPrefix(k, "spray/") {
						st.Stages[k] = v
					}
				}
				for k, v := range c.d.Sets {
					st.Sets[k] = v
				}
			}
		}
		if l.Lane == string(addrpool.LaneHop) {
			st.ConntrackEstimate = laneClients(l) * hopFlowsPerClient
			st.ConntrackMax = conntrackMax()
		}
		out[l.Id] = st
	}
	return out, nil
}

func laneClients(l *model.InboundLane) int {
	if l.Clients > 0 {
		return l.Clients
	}
	var n int64
	database.GetDB().Model(&model.ClientInbound{}).Where("inbound_id = ?", l.InboundId).Count(&n)
	return int(n)
}

func conntrackMax() int {
	b, err := os.ReadFile("/proc/sys/net/netfilter/nf_conntrack_max")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}
