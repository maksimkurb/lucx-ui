// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package model

// Ipv6Tunnel is a routed-prefix tunnel from any broker; Type says how it is brought up.
type Ipv6Tunnel struct {
	Id     int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement" example:"1"`
	Name   string `json:"name" form:"name" gorm:"uniqueIndex;not null" validate:"required,max=64" example:"broker-1"`
	Type   string `json:"type" form:"type" gorm:"not null;default:sit" validate:"oneof=sit gre ip6gre wireguard none" example:"sit"`
	Enable bool   `json:"enable" form:"enable" example:"true"`

	// Remote is the broker endpoint: an IPv4 address (sit/gre), IPv6 (ip6gre) or host:port (wireguard).
	Remote      string   `json:"remote" form:"remote" example:"203.0.113.10"`
	Local       string   `json:"local" form:"local" gorm:"default:auto" example:"auto"`
	InnerLocal  string   `json:"innerLocal" form:"innerLocal" example:"2001:db8:1::2/64"`
	InnerRemote string   `json:"innerRemote" form:"innerRemote" example:"2001:db8:1::1"`
	Prefixes    []string `json:"prefixes" form:"prefixes" gorm:"serializer:jsonlenient"`
	Mtu         int      `json:"mtu" form:"mtu" gorm:"default:1480" example:"1480"`
	Ttl         int      `json:"ttl" form:"ttl" gorm:"default:255" example:"255"`
	RouteTable  int      `json:"routeTable" form:"routeTable" example:"4600"`
	RulePrio    int      `json:"rulePriority" form:"rulePriority" gorm:"column:rule_priority" example:"4600"`

	// DefaultEgress routes this server's own IPv6 through the tunnel (main-table default route); one tunnel only.
	DefaultEgress bool `json:"defaultEgress" form:"defaultEgress" gorm:"column:default_egress" example:"false"`

	// The Wg fields are used by type wireguard only. The broker is the single peer, so its
	// preshared key, keepalive (0 = off) and our listen port (0 = random) live on the tunnel.
	WgPrivateKey    string `json:"wgPrivateKey,omitempty" form:"wgPrivateKey" gorm:"column:wg_private_key"`
	WgPeerPublicKey string `json:"wgPeerPublicKey" form:"wgPeerPublicKey" gorm:"column:wg_peer_public_key"`
	WgPresharedKey  string `json:"wgPresharedKey,omitempty" form:"wgPresharedKey" gorm:"column:wg_preshared_key"`
	WgKeepalive     int    `json:"wgKeepalive" form:"wgKeepalive" gorm:"column:wg_keepalive" example:"25"`
	WgListenPort    int    `json:"wgListenPort" form:"wgListenPort" gorm:"column:wg_listen_port" example:"0"`

	// UpdateUrl is requested when the local IPv4 changes; {ip} and {secret} are substituted.
	UpdateUrl       string `json:"updateUrl" form:"updateUrl" gorm:"column:update_url"`
	UpdateSecret    string `json:"updateSecret,omitempty" form:"updateSecret" gorm:"column:update_secret"`
	UpdateSecretSet bool   `json:"updateSecretSet" gorm:"-"`
	WgKeySet        bool   `json:"wgKeySet" gorm:"-"`
	WgPskSet        bool   `json:"wgPskSet" gorm:"-"`

	CreatedAt int64 `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt int64 `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (Ipv6Tunnel) TableName() string { return "ipv6_tunnels" }

// PoolItem is one pool member: a static prefix, or all prefixes of one tunnel.
type PoolItem struct {
	Source   string `json:"source" example:"static"`
	Prefix   string `json:"prefix,omitempty" example:"2001:db8:1::/48"`
	TunnelId int    `json:"tunnelId,omitempty" example:"0"`
}

// AddressPool is a set of prefixes a node answers on; NodeId nil means this panel.
type AddressPool struct {
	Id         int        `json:"id" form:"id" gorm:"primaryKey;autoIncrement" example:"1"`
	Name       string     `json:"name" form:"name" gorm:"uniqueIndex;not null" validate:"required,max=64" example:"main-pool"`
	NodeId     *int       `json:"nodeId,omitempty" form:"nodeId" gorm:"index"`
	Items      []PoolItem `json:"items" form:"items" gorm:"serializer:jsonlenient"`
	Ban6       int        `json:"ban6" form:"ban6" gorm:"default:64" example:"64"`
	Ban4       int        `json:"ban4" form:"ban4" gorm:"default:32" example:"32"`
	Canonical6 string     `json:"canonical6" form:"canonical6" example:"2001:db8:1::1"`
	Canonical4 string     `json:"canonical4" form:"canonical4" example:"203.0.113.1"`
	// NdpProxy makes the kernel answer neighbor solicitations for the IPv6 addresses the lanes and
	// AWG outbounds of this pool use, for a prefix the provider puts on the link instead of routing it.
	NdpProxy bool `json:"ndpProxy" form:"ndpProxy" gorm:"default:false" example:"false"`
	// NdpIface is the interface the provider's router asks on; empty is the interface of the IPv6 default route.
	NdpIface  string `json:"ndpIface" form:"ndpIface" validate:"max=15" example:""`
	CreatedAt int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (AddressPool) TableName() string { return "address_pools" }

// InboundLane binds an inbound to a pool lane with its own server port range.
// A zero sizing override means the size is derived from the pool.
type InboundLane struct {
	Id        int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement" example:"1"`
	InboundId int    `json:"inboundId" form:"inboundId" gorm:"not null;uniqueIndex:idx_inbound_lane,priority:1" validate:"required" example:"3"`
	Lane      string `json:"lane" form:"lane" gorm:"not null;uniqueIndex:idx_inbound_lane,priority:2" validate:"oneof=hop mirror canonical spray" example:"mirror"`
	PoolId    int    `json:"poolId" form:"poolId" gorm:"not null;index" validate:"required" example:"1"`
	Enable    bool   `json:"enable" form:"enable" example:"true"`
	PortStart int    `json:"portStart" form:"portStart" validate:"gte=1,lte=65535" example:"40000"`
	PortEnd   int    `json:"portEnd" form:"portEnd" validate:"gte=1,lte=65535" example:"49999"`

	// ClientPortStart/End is the client source-port range of mirror epochs (split into two halves).
	ClientPortStart int `json:"clientPortStart" form:"clientPortStart" gorm:"column:client_port_start" example:"20000"`
	ClientPortEnd   int `json:"clientPortEnd" form:"clientPortEnd" gorm:"column:client_port_end" example:"29999"`

	Addrs       int `json:"addrs" form:"addrs" gorm:"column:addrs" example:"0"`
	Ports       int `json:"ports" form:"ports" gorm:"column:ports" example:"0"`
	ClientPorts int `json:"clientPorts" form:"clientPorts" gorm:"column:client_ports" example:"0"`
	Clients     int `json:"clients" form:"clients" gorm:"column:clients" example:"0"`

	// Epoch advances when the pool or lane config changes; EpochPeriod (seconds, 0 = off) adds timed epochs.
	Epoch       int    `json:"epoch" form:"epoch" example:"1"`
	EpochStart  int64  `json:"epochStart" form:"epochStart" gorm:"column:epoch_start" example:"0"`
	EpochPeriod int    `json:"epochPeriod" form:"epochPeriod" gorm:"column:epoch_period" example:"0"`
	ConfigHash  string `json:"configHash" gorm:"column:config_hash" example:""`
	// CurSnapshot and PrevSnapshot hold the pool, lane config and sizing of this and the previous epoch,
	// so the server can keep serving what routers built before a change.
	CurSnapshot  string `json:"-" gorm:"column:cur_snapshot"`
	PrevSnapshot string `json:"-" gorm:"column:prev_snapshot"`

	CreatedAt int64 `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt int64 `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (InboundLane) TableName() string { return "inbound_lanes" }

// SprayProfile is the client-side path policy attached to a host, outbound or peer.
type SprayProfile struct {
	Id          int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement" example:"1"`
	Name        string `json:"name" form:"name" gorm:"uniqueIndex;not null" validate:"required,max=64" example:"router-mirror"`
	NodeId      *int   `json:"nodeId,omitempty" form:"nodeId"`
	InboundId   int    `json:"inboundId" form:"inboundId" example:"3"`
	PoolId      int    `json:"poolId" form:"poolId" example:"1"`
	Lane        string `json:"lane" form:"lane" validate:"oneof=hop mirror canonical spray" example:"mirror"`
	Pick        string `json:"pick" form:"pick" validate:"oneof=packet interval session mirror" example:"mirror"`
	IntervalSec string `json:"intervalSec" form:"intervalSec" gorm:"column:interval_sec" example:"60"`
	N           int    `json:"n" form:"n" gorm:"column:n" example:"3"`
	Addrs       int    `json:"addrs" form:"addrs" example:"0"`
	Ports       int    `json:"ports" form:"ports" example:"0"`
	ClientPorts int    `json:"clientPorts" form:"clientPorts" gorm:"column:client_ports" example:"0"`
	CreatedAt   int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt   int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (SprayProfile) TableName() string { return "spray_profiles" }
