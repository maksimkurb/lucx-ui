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
