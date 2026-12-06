// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
)

func TestSprayDocForSubCarriesEverythingTheClientNeeds(t *testing.T) {
	sprayRulesFixture(t)
	database.GetDB().Model(&model.Inbound{}).Where("id = 1").Update("settings", `{"s4":9}`)
	database.GetDB().Model(&model.InboundLane{}).Where("inbound_id = 1").Update("lane", "spray")
	database.GetDB().Model(&model.ClientRecord{}).Where("email = ?", "a@x").Update("awg_listen_port", 51777)
	doc, err := SprayDocForSub("sub1", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if doc.V != spraydoc.Version || len(doc.Lanes) != 1 {
		t.Fatalf("doc %+v", doc)
	}
	l := doc.Lanes[0]
	if l.Port != 10001 || l.S4 != 9 || l.ListenPort != 51777 || l.Lane != "spray" || l.Digest == "" || len(l.Pool.Prefixes) == 0 {
		t.Fatalf("lane %+v", l)
	}
	if err := l.Validate(); err != nil {
		t.Fatalf("the server must publish what a client accepts: %v", err)
	}
}

func TestSprayDocForSubRefusesAnUnknownSubscription(t *testing.T) {
	sprayRulesFixture(t)
	if _, err := SprayDocForSub("nope", 0, 0); err == nil {
		t.Fatal("unknown subscription served")
	}
}
