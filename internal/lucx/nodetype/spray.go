// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package nodetype

// HelloPool is an address pool as a node publishes it: the resolved prefixes and canonical addresses.
type HelloPool struct {
	Id         int      `json:"id" example:"1"`
	Name       string   `json:"name" example:"he-tunnel"`
	Prefixes   []string `json:"prefixes" example:"[\"2001:db8:1::/48\"]"`
	Ban6       int      `json:"ban6" example:"64"`
	Ban4       int      `json:"ban4" example:"32"`
	Canonical6 string   `json:"canonical6,omitempty" example:"2001:db8:1::1"`
	Canonical4 string   `json:"canonical4,omitempty" example:"198.51.100.1"`
}

// HelloLane is an enabled inbound lane of a node. Addrs/Ports/ClientPorts/Clients are the raw
// overrides (part of the config version); Plan is the effective sizing every client must use.
type HelloLane struct {
	InboundId       int    `json:"inboundId" example:"3"`
	Port            int    `json:"port" example:"51820"`
	Lane            string `json:"lane" example:"mirror"`
	PoolId          int    `json:"poolId" example:"1"`
	PortStart       int    `json:"portStart" example:"40000"`
	PortEnd         int    `json:"portEnd" example:"49999"`
	ClientPortStart int    `json:"clientPortStart" example:"20000"`
	ClientPortEnd   int    `json:"clientPortEnd" example:"29999"`
	Addrs           int    `json:"addrs" example:"0"`
	Ports           int    `json:"ports" example:"0"`
	ClientPorts     int    `json:"clientPorts" example:"0"`
	Clients         int    `json:"clients" example:"0"`
	PlanAddrs       int    `json:"planAddrs" example:"16"`
	PlanPorts       int    `json:"planPorts" example:"64"`
	PlanClientPorts int    `json:"planClientPorts" example:"32"`
	Epoch           int    `json:"epoch" example:"1"`
	EpochStart      int64  `json:"epochStart" example:"0"`
	EpochPeriod     int    `json:"epochPeriod" example:"0"`
	// Digest fingerprints the tables the node derives at Epoch; a master that derives another one warns.
	Digest string `json:"digest,omitempty" example:"3fa9c1d2b4e5f607"`
}

// HelloExtras fills the pools and lanes of the hello; the web layer sets it, so this package stays free of the database.
var HelloExtras func() ([]HelloPool, []HelloLane)
