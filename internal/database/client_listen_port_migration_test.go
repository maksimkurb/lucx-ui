package database

import (
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestClientListenPortColumnIsAddedAndBackfilled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x-ui.db")
	legacy, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		"CREATE TABLE clients (id INTEGER PRIMARY KEY, email TEXT, awg_listen_port INTEGER)",
		"INSERT INTO clients (id,email) VALUES (1,'null-port')",
		"INSERT INTO clients (id,email,awg_listen_port) VALUES (2,'set-port',51234)",
	} {
		if err := legacy.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	handle, _ := legacy.DB()
	_ = handle.Close()
	if err := InitDB(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	var got []model.ClientRecord
	if err := GetDB().Order("id").Find(&got).Error; err != nil {
		t.Fatalf("a NULL listen port must not break the scan: %v", err)
	}
	if len(got) != 2 || got[0].ListenPort != 0 || got[1].ListenPort != 51234 {
		t.Fatalf("got %+v", got)
	}
}

func TestAwgOutboundLaneColumnsAreAddedToAnOldTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x-ui.db")
	legacy, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		"CREATE TABLE awg_outbounds (id INTEGER PRIMARY KEY, tag TEXT, remark TEXT, enable NUMERIC, settings TEXT, spray_profile_id INTEGER, created_at INTEGER, updated_at INTEGER, spray_lane_url TEXT)",
		"INSERT INTO awg_outbounds (id,tag,enable,settings) VALUES (1,'awgo-1',1,'{}')",
	} {
		if err := legacy.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	handle, _ := legacy.DB()
	_ = handle.Close()
	if err := InitDB(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	var o model.AwgOutbound
	if err := GetDB().First(&o, 1).Error; err != nil {
		t.Fatal(err)
	}
	var n int64
	GetDB().Raw("SELECT COUNT(*) FROM awg_outbounds WHERE spray_lane_url IS NULL OR spray_pick IS NULL OR spray_interval_sec IS NULL").Scan(&n)
	if n != 0 || o.SprayLaneUrl != "" || o.SprayPick != "" || o.SprayIntervalSec != 0 {
		t.Fatalf("NULL lane columns left behind: %d %+v", n, o)
	}
	if !GetDB().Migrator().HasTable(&model.AwgOutboundLane{}) {
		t.Fatal("the lane cache table was not created")
	}
}

func TestAwgOutboundSubscriptionColumnsAreAddedToAnOldTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x-ui.db")
	legacy, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		"CREATE TABLE awg_outbounds (id INTEGER PRIMARY KEY, tag TEXT, remark TEXT, enable NUMERIC, settings TEXT, spray_profile_id INTEGER, created_at INTEGER, updated_at INTEGER, spray_lane_url TEXT, spray_pick TEXT, spray_interval_sec INTEGER)",
		"INSERT INTO awg_outbounds (id,tag,enable,settings) VALUES (1,'awgo-1',1,'{}')",
	} {
		if err := legacy.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	handle, _ := legacy.DB()
	_ = handle.Close()
	if err := InitDB(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	var o model.AwgOutbound
	if err := GetDB().First(&o, 1).Error; err != nil {
		t.Fatalf("a row made before the columns must scan: %v", err)
	}
	var n int64
	GetDB().Raw("SELECT COUNT(*) FROM awg_outbounds WHERE subscription_id IS NULL OR subscription_key IS NULL").Scan(&n)
	if n != 0 || o.SubscriptionId != 0 || o.SubscriptionKey != "" {
		t.Fatalf("NULL subscription columns left behind: %d %+v", n, o)
	}
}
