// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package model

// AwgOutbound is a client-mode AmneziaWG connection to an upstream VPN server.
// Mirrors the Inbound shape (Tag/Remark/Enable/Settings JSON) but represents an
// egress: the panel brings up a kernel interface awgo-{Id} and injects a
// freedom outbound (bound to that interface) into the Xray config so routing
// rules can send traffic through the upstream VPN.
type AwgOutbound struct {
	Id       int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement"`
	Tag      string `json:"tag" form:"tag" gorm:"uniqueIndex;not null"`
	Remark   string `json:"remark" form:"remark"`
	Enable   bool   `json:"enable" form:"enable" gorm:"default:true"`
	Settings string `json:"settings" form:"settings"`
	// SprayProfileId selects the client path rules applied on this outbound (0 = none).
	SprayProfileId int `json:"sprayProfileId" form:"sprayProfileId" gorm:"column:spray_profile_id;default:0"`
	// SprayLaneUrl is the spray.json of a subscription: the outbound takes its lane from there instead of a profile.
	SprayLaneUrl string `json:"sprayLaneUrl" form:"sprayLaneUrl" gorm:"column:spray_lane_url;default:''"`
	// SprayPick and SprayIntervalSec choose the path pick of a lane taken from SprayLaneUrl ("" = the lane default).
	SprayPick        string `json:"sprayPick" form:"sprayPick" gorm:"column:spray_pick;default:''"`
	SprayIntervalSec int    `json:"sprayIntervalSec" form:"sprayIntervalSec" gorm:"column:spray_interval_sec;default:0"`
	// SprayIntervalMaxSec turns the interval into the range SprayIntervalSec..SprayIntervalMaxSec (0 = a fixed interval).
	SprayIntervalMaxSec int `json:"sprayIntervalMaxSec" form:"sprayIntervalMaxSec" gorm:"column:spray_interval_max_sec;default:0"`
	// SourcePoolId is the panel pool this outbound sends from (0 = none): a client address pool.
	SourcePoolId int `json:"sourcePoolId" form:"sourcePoolId" gorm:"column:source_pool_id;default:0"`
	// SubscriptionId is the outbound subscription that owns this tunnel and rewrites it on refresh (0 = made by hand).
	SubscriptionId int `json:"subscriptionId" gorm:"column:subscription_id;default:0;index"`
	// SubscriptionKey is the identity of the entry inside that subscription; never sent out, it embeds the client key.
	SubscriptionKey string `json:"-" gorm:"column:subscription_key;default:''"`
	CreatedAt       int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

// AwgOutboundLane keeps the last good spray.json of an outbound and the state of its fetches,
// so a restart without the server still applies the rules.
type AwgOutboundLane struct {
	OutboundId int    `json:"outboundId" gorm:"primaryKey;autoIncrement:false"`
	Doc        string `json:"-" gorm:"type:text"`
	FetchedAt  int64  `json:"fetchedAt"`
	CheckedAt  int64  `json:"checkedAt"`
	Error      string `json:"error"`
	// PoolError is why the server refused the announced client pool, if it did.
	PoolError string `json:"poolError" gorm:"column:pool_error"`
	Fails     int    `json:"fails"`
}

func (AwgOutboundLane) TableName() string { return "awg_outbound_lanes" }

// ClientPoolAnnouncement is a client address pool a subscription reported to the server.
// It expires when not refreshed; the explicit pool in the client form always wins.
type ClientPoolAnnouncement struct {
	Id         int      `json:"id" gorm:"primaryKey;autoIncrement"`
	SubId      string   `json:"subId" gorm:"uniqueIndex;not null"`
	Prefixes   []string `json:"prefixes" gorm:"serializer:json"`
	SourceAddr string   `json:"sourceAddr"`
	SeenAt     int64    `json:"seenAt" gorm:"index"`
}

func (ClientPoolAnnouncement) TableName() string { return "client_pool_announcements" }
