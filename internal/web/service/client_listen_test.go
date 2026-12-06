// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestDefaultClientListenPortIsStableAndInRange(t *testing.T) {
	a := defaultClientListenPort("Alice@x", func(int) bool { return false })
	if a < 40000 || a > 60000 {
		t.Fatalf("port %d is outside 40000-60000", a)
	}
	if b := defaultClientListenPort("alice@x ", func(int) bool { return false }); a != b {
		t.Fatalf("the hash must ignore case and spaces: %d vs %d", a, b)
	}
}

func TestDefaultClientListenPortSkipsBlockedPorts(t *testing.T) {
	first := defaultClientListenPort("bob", func(int) bool { return false })
	got := defaultClientListenPort("bob", func(p int) bool { return p == first || p == first+1 })
	if got == first || got == first+1 || got < 40000 || got > 60000 {
		t.Fatalf("got %d with %d and %d blocked", got, first, first+1)
	}
	if p := defaultClientListenPort("bob", func(p int) bool { return p != 55555 }); p != 55555 {
		t.Fatalf("the only free port is 55555, got %d", p)
	}
}

func TestEffectiveClientListenStoresTheDefault(t *testing.T) {
	sprayRulesFixture(t)
	var rec model.ClientRecord
	database.GetDB().Where("email = ?", "a@x").First(&rec)
	got, err := EffectiveClientListen(&rec)
	if err != nil || got < 40000 || got > 60000 {
		t.Fatalf("got %d, %v", got, err)
	}
	var again model.ClientRecord
	database.GetDB().First(&again, rec.Id)
	if again.ListenPort != got {
		t.Fatalf("the default was not stored: %d", again.ListenPort)
	}
}

func TestValidateClientListenPort(t *testing.T) {
	sprayRulesFixture(t)
	var rec model.ClientRecord
	database.GetDB().Where("email = ?", "a@x").First(&rec)
	for _, bad := range []int{-1, 70000} {
		if err := validateClientListenPort(rec.Id, bad); err == nil {
			t.Fatalf("%d must be refused", bad)
		}
	}
	err := validateClientListenPort(rec.Id, 41500)
	if err == nil || !strings.Contains(err.Error(), "lane") {
		t.Fatalf("a port inside the lane range must be refused, got %v", err)
	}
	if err := validateClientListenPort(rec.Id, 0); err != nil {
		t.Fatalf("0 means the default: %v", err)
	}
	if err := validateClientListenPort(rec.Id, 51821); err != nil {
		t.Fatal(err)
	}
	if err := validateClientListenPort(rec.Id, 10001); err == nil {
		t.Fatal("the inbound's own port must be refused")
	}
}
