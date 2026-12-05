//go:build cgo

// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package database

import (
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// A DB written before address pools existed keeps its hosts and AWG outbounds
// untouched, gains the new columns at 0, and gets the four new tables.
func TestAddressPoolMigrationKeepsLegacyRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x-ui.db")
	if err := InitDB(path); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Inbound{Id: 1, Enable: true, Port: 443, Protocol: model.VLESS, Tag: "in-443"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`ALTER TABLE hosts DROP COLUMN spray_profile_id`,
		`ALTER TABLE awg_outbounds DROP COLUMN spray_profile_id`,
		`DROP TABLE ipv6_tunnels`,
		`DROP TABLE address_pools`,
		`DROP TABLE inbound_lanes`,
		`DROP TABLE spray_profiles`,
		`INSERT INTO hosts (inbound_id, remark, address, port) VALUES (1, 'legacy', 'a.example', 443)`,
		`INSERT INTO awg_outbounds (tag, remark, enable, settings) VALUES ('awgo-old', 'old', 1, '{}')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := CloseDB(); err != nil {
		t.Fatal(err)
	}

	if err := InitDB(path); err != nil {
		t.Fatalf("reopen legacy DB: %v", err)
	}
	t.Cleanup(func() { _ = CloseDB() })

	var h model.Host
	if err := db.Where("remark = ?", "legacy").First(&h).Error; err != nil {
		t.Fatal(err)
	}
	if h.Address != "a.example" || h.Port != 443 || h.SprayProfileId != 0 {
		t.Fatalf("legacy host changed: %+v", h)
	}
	var o model.AwgOutbound
	if err := db.Where("tag = ?", "awgo-old").First(&o).Error; err != nil {
		t.Fatal(err)
	}
	if o.Remark != "old" || !o.Enable || o.SprayProfileId != 0 {
		t.Fatalf("legacy outbound changed: %+v", o)
	}
	for _, mdl := range []any{&model.Ipv6Tunnel{}, &model.AddressPool{}, &model.InboundLane{}, &model.SprayProfile{}} {
		if !db.Migrator().HasTable(mdl) {
			t.Fatalf("table for %T missing", mdl)
		}
	}
}

func TestInboundLaneIsUniquePerInboundAndLane(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "x-ui.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	first := &model.InboundLane{InboundId: 5, Lane: "hop", PoolId: 1, PortStart: 40000, PortEnd: 40100}
	if err := db.Create(first).Error; err != nil {
		t.Fatal(err)
	}
	dup := &model.InboundLane{InboundId: 5, Lane: "hop", PoolId: 1, PortStart: 41000, PortEnd: 41100}
	if err := db.Create(dup).Error; err == nil {
		t.Fatal("a second hop lane on the same inbound must be rejected")
	}
	other := &model.InboundLane{InboundId: 5, Lane: "mirror", PoolId: 1, PortStart: 42000, PortEnd: 42100}
	if err := db.Create(other).Error; err != nil {
		t.Fatalf("a different lane on the same inbound must be allowed: %v", err)
	}
}
