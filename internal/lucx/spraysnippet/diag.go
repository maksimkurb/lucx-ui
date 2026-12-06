// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"encoding/json"
	"strings"
)

// Counter is what the rules of one stage have matched since the table was loaded.
type Counter struct {
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
}

// Diag is the per-stage counters and the sizes of the diagnostics sets of a client table.
type Diag struct {
	Stages map[string]Counter `json:"stages"`
	Sets   map[string]int     `json:"sets"`
}

// ParseDiag reads `nft -j list table` output: comments name the lane and stage
// ("lucx spray output"), and the dynamic sets hold distinct addresses and ports.
func ParseDiag(out string) (Diag, bool) {
	var doc struct {
		Nftables []struct {
			Rule *struct {
				Chain   string `json:"chain"`
				Comment string `json:"comment"`
				Expr    []struct {
					Counter *Counter `json:"counter"`
				} `json:"expr"`
			} `json:"rule"`
			Set *struct {
				Name string `json:"name"`
				Elem []any  `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	d := Diag{Stages: map[string]Counter{}, Sets: map[string]int{}}
	if json.Unmarshal([]byte(out), &doc) != nil {
		return d, false
	}
	for _, it := range doc.Nftables {
		if it.Set != nil {
			d.Sets[it.Set.Name] = len(it.Set.Elem)
			continue
		}
		if it.Rule == nil {
			continue
		}
		f := strings.Fields(it.Rule.Comment)
		if len(f) < 2 || f[0] != "lucx" {
			continue
		}
		key := f[1]
		if len(f) > 2 {
			key += "/" + f[2]
		}
		for _, e := range it.Rule.Expr {
			if e.Counter == nil {
				continue
			}
			c := d.Stages[key]
			c.Packets += e.Counter.Packets
			c.Bytes += e.Counter.Bytes
			d.Stages[key] = c
		}
	}
	return d, true
}
