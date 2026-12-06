// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func addSubClient(t *testing.T, inboundId int, subId string, pool []string) *model.ClientRecord {
	t.Helper()
	rec := &model.ClientRecord{Email: subId + "@example", SubID: subId, Enable: true, ClientPool: pool}
	if err := database.GetDB().Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ClientInbound{ClientId: rec.Id, InboundId: inboundId}).Error; err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestAnnounceClientPoolAcceptsOnlySourceInside(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addSubClient(t, 1, "sub1", nil)
	now := time.Now().Unix()

	doc, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56", "2001:db8:bb::/56"}, "2001:db8:aa::2", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Prefixes) != 1 || doc.Prefixes[0] != "2001:db8:aa::/56" {
		t.Fatalf("only the prefix that holds the source may be accepted: %+v", doc)
	}
	if doc.Origin != "announced" {
		t.Fatalf("origin = %q", doc.Origin)
	}

	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:cc::/56"}, "2001:db8:aa::2", now); err == nil {
		t.Fatal("a prefix that does not contain the source must be refused")
	}
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8::/8"}, "2001:db8:aa::2", now); err == nil {
		t.Fatal("a too wide prefix must be refused")
	}
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "not-an-ip", now); err == nil {
		t.Fatal("a bad source must be refused")
	}
	if _, err := AnnounceClientPool("unknown", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err == nil {
		t.Fatal("an unknown subscription must be refused")
	}
}

func TestAnnounceClientPoolExpires(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addSubClient(t, 1, "sub1", nil)
	now := time.Now().Unix()
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err != nil {
		t.Fatal(err)
	}
	if p := ClientPoolForSub("sub1", now+60); p == nil || p.Origin != "announced" {
		t.Fatalf("a fresh announcement must be effective: %+v", p)
	}
	late := now + int64(ClientPoolTTL/time.Second) + 1
	if p := ClientPoolForSub("sub1", late); p != nil {
		t.Fatalf("an expired announcement must stop applying: %+v", p)
	}
	if pools := ClientPoolsForInbound(1, late); len(pools) != 0 {
		t.Fatalf("the server must stop rewriting replies to an expired pool: %+v", pools)
	}
}

func TestExplicitClientPoolWinsOverAnnouncement(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addSubClient(t, 1, "sub1", []string{"2001:db8:dd::/56"})
	now := time.Now().Unix()
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err != nil {
		t.Fatal(err)
	}
	doc := ClientPoolForSub("sub1", now)
	if doc == nil || doc.Origin != "explicit" || strings.Join(doc.Prefixes, ",") != "2001:db8:dd::/56" {
		t.Fatalf("the explicit pool must win: %+v", doc)
	}
	pools := ClientPoolsForInbound(1, now)
	if len(pools) != 1 || pools[0].Prefixes[0].String() != "2001:db8:dd::/56" {
		t.Fatalf("the server must hold only the explicit pool: %+v", pools)
	}
}

func TestClientPoolsForInboundAddsAnnouncementOfItsClientsOnly(t *testing.T) {
	poolTestDB(t)
	addTestInbound(t, 1)
	addTestInbound(t, 2)
	addSubClient(t, 1, "sub1", nil)
	addSubClient(t, 2, "sub2", nil)
	now := time.Now().Unix()
	if _, err := AnnounceClientPool("sub1", []string{"2001:db8:aa::/56"}, "2001:db8:aa::2", now); err != nil {
		t.Fatal(err)
	}
	if _, err := AnnounceClientPool("sub2", []string{"2001:db8:bb::/56"}, "2001:db8:bb::2", now); err != nil {
		t.Fatal(err)
	}
	if got := ClientPoolsForInbound(1, now); len(got) != 1 || got[0].Prefixes[0].String() != "2001:db8:aa::/56" {
		t.Fatalf("inbound 1 must see only its own client pool: %+v", got)
	}
}

func TestOutboundClientPool(t *testing.T) {
	poolTestDB(t)
	pool := staticPool(t, "client")
	o := &model.AwgOutbound{SourcePoolId: pool.Id}
	cp, err := outboundClientPool(o, "spray", nil, true, "fd00::5/128")
	if err != nil {
		t.Fatal(err)
	}
	if cp == nil || cp.Main.String() != "fd00::5" || len(cp.Prefixes) != 1 {
		t.Fatalf("unexpected client pool %+v", cp)
	}
	if cp, err := outboundClientPool(o, "canonical", nil, true, "fd00::5/128"); err != nil || cp != nil {
		t.Fatalf("a non-spray lane must get no client pool: %+v %v", cp, err)
	}
	if _, err := outboundClientPool(o, "spray", nil, false, "fd00::5/128"); err == nil {
		t.Fatal("an explicit pool without a local address of the family must be refused")
	}
}
