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

// Tunnels made before wg_keepalive existed always ran with a 25s keepalive; the new column
// must not silently switch it off for them.
func TestWireguardTunnelsKeepTheirKeepaliveWhenTheColumnIsAdded(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	t.Setenv("XUI_DB_TYPE", "sqlite")
	dbPath := filepath.Join(dbDir, "x-ui.db")
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	db := GetDB()
	for _, tn := range []model.Ipv6Tunnel{
		{Name: "wg", Type: "wireguard", WgKeepalive: 0},
		{Name: "sit", Type: "sit"},
	} {
		if err := db.Create(&tn).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("ALTER TABLE ipv6_tunnels DROP COLUMN wg_keepalive").Error; err != nil {
		t.Fatal(err)
	}
	if err := CloseDB(); err != nil {
		t.Fatal(err)
	}
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	got := map[string]int{}
	var rows []model.Ipv6Tunnel
	if err := GetDB().Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		got[r.Name] = r.WgKeepalive
	}
	if got["wg"] != 25 || got["sit"] != 0 {
		t.Fatalf("keepalive after migration = %v, want wg=25 sit=0", got)
	}
	if err := GetDB().Model(&model.Ipv6Tunnel{}).Where("name = ?", "wg").Update("wg_keepalive", 0).Error; err != nil {
		t.Fatal(err)
	}
	if err := CloseDB(); err != nil {
		t.Fatal(err)
	}
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	var off model.Ipv6Tunnel
	if err := GetDB().Where("name = ?", "wg").First(&off).Error; err != nil || off.WgKeepalive != 0 {
		t.Fatalf("a keepalive the owner turned off must stay off on restart: %v %d", err, off.WgKeepalive)
	}
}
