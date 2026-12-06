package service

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// The clients page builds QR codes and links in the browser; it needs the pool main address of a lane inbound.
func TestGetInboundOptionsCarriesTheSprayMainAddress(t *testing.T) {
	poolTestDB(t)
	pool, err := (&AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::10"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(tag string, port int, extra func(*model.Inbound)) *model.Inbound {
		ib := &model.Inbound{UserId: 1, Tag: tag, Enable: true, Port: port, Protocol: model.AWG, Settings: `{}`}
		if extra != nil {
			extra(ib)
		}
		if err := database.GetDB().Create(ib).Error; err != nil {
			t.Fatal(err)
		}
		return ib
	}
	lane := mk("lane", 51820, nil)
	plain := mk("plain", 51821, nil)
	custom := mk("custom", 51822, func(ib *model.Inbound) { ib.ShareAddrStrategy, ib.ShareAddr = "custom", "vpn.example.com" })
	for i, ib := range []*model.Inbound{lane, custom} {
		start := 41000 + i*2000
		if _, err := (&InboundLaneService{}).Add(&model.InboundLane{InboundId: ib.Id, Lane: "spray", PoolId: pool.Id, PortStart: start, PortEnd: start + 999, Enable: true}); err != nil {
			t.Fatal(err)
		}
	}
	options, err := (&InboundService{}).GetInboundOptions(1)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]string{}
	for _, o := range options {
		got[o.Id] = o.SprayMainAddress
	}
	if got[lane.Id] != "2001:db8::10" || got[plain.Id] != "" || got[custom.Id] != "" {
		t.Fatalf("main addresses %v", got)
	}
}
