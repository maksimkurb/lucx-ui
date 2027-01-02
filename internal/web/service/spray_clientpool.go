// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraynft"
)

// ClientPoolTTL is how long an accepted announcement stays effective: three refresh periods.
const ClientPoolTTL = 15 * time.Minute

// explicitClientPools lists the clients of inbound with a pool set in their form.
func explicitClientPools(inboundId int) []model.ClientRecord {
	var recs []model.ClientRecord
	_ = database.GetDB().Joins("JOIN client_inbounds ON client_inbounds.client_id = clients.id").
		Where("client_inbounds.inbound_id = ?", inboundId).Order("clients.id").Find(&recs).Error
	out := recs[:0]
	for _, r := range recs {
		if len(r.ClientPool) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// clientPoolDoc turns stored prefixes into the spray.json form; nil when they do not parse.
func clientPoolDoc(prefixes []string, origin string, seenAt int64) *spraydoc.ClientPool {
	spec, err := addrpool.ParseClientPool(prefixes)
	if err != nil {
		return nil
	}
	cs := addrpool.ClientPoolSpec(spec)
	return &spraydoc.ClientPool{
		Prefixes: prefixes, Origin: origin, SeenAt: seenAt, Digest: addrpool.ClientPoolVersion(cs),
	}
}

// clientBySub finds one client record of a subscription.
func clientBySub(subId string) (*model.ClientRecord, error) {
	var rec model.ClientRecord
	if subId == "" {
		return nil, errors.New("the subscription id is empty")
	}
	if err := database.GetDB().Where("sub_id = ?", subId).Order("id").First(&rec).Error; err != nil {
		return nil, fmt.Errorf("subscription %q is unknown", subId)
	}
	return &rec, nil
}

// ClientPoolForSub is the effective pool of a subscription: the explicit server setting wins,
// then the last accepted announcement while it is fresh, then none.
func ClientPoolForSub(subId string, now int64) *spraydoc.ClientPool {
	rec, err := clientBySub(subId)
	if err != nil {
		return nil
	}
	if len(rec.ClientPool) > 0 {
		return clientPoolDoc(rec.ClientPool, "explicit", 0)
	}
	var a model.ClientPoolAnnouncement
	if err := database.GetDB().Where("sub_id = ? AND seen_at >= ?", subId, now-int64(ClientPoolTTL/time.Second)).First(&a).Error; err != nil {
		return nil
	}
	return clientPoolDoc(a.Prefixes, "announced", a.SeenAt)
}

// AnnounceClientPool stores the pool a client reports. A prefix is accepted only when the
// announcing request's source address lies inside it, so a subId cannot point the server at
// third-party addresses.
func AnnounceClientPool(subId string, prefixes []string, source string, now int64) (*spraydoc.ClientPool, error) {
	if _, err := clientBySub(subId); err != nil {
		return nil, err
	}
	if p := ClientPoolForSubExplicit(subId); p != nil {
		return p, nil
	}
	src, err := netip.ParseAddr(strings.TrimSpace(source))
	if err != nil {
		return nil, fmt.Errorf("the announcing address is unknown: %w", err)
	}
	src = src.Unmap()
	if _, err := addrpool.ParseClientPool(prefixes); err != nil {
		return nil, err
	}
	var accepted []string
	for _, s := range prefixes {
		p, err := addrpool.ParsePrefix(s)
		if err != nil {
			return nil, err
		}
		if p.Contains(src) {
			accepted = append(accepted, p.String())
		}
	}
	if len(accepted) == 0 {
		return nil, fmt.Errorf("the announcing address %s is outside every announced prefix: announce from inside the pool or set the pool in the client form on the server", src)
	}
	doc := clientPoolDoc(accepted, "announced", now)
	if doc == nil {
		return nil, errors.New("the announced prefixes are invalid")
	}
	a := model.ClientPoolAnnouncement{SubId: subId}
	_ = database.GetDB().Where("sub_id = ?", subId).First(&a).Error
	a.Prefixes, a.SourceAddr, a.SeenAt = accepted, src.String(), now
	if a.Id == 0 {
		if err := database.GetDB().Create(&a).Error; err != nil {
			return nil, err
		}
	} else if err := database.GetDB().Save(&a).Error; err != nil {
		return nil, err
	}
	return doc, nil
}

// ClientPoolForSubExplicit is the pool set in the client form of the subscription, if any.
func ClientPoolForSubExplicit(subId string) *spraydoc.ClientPool {
	rec, err := clientBySub(subId)
	if err != nil || len(rec.ClientPool) == 0 {
		return nil
	}
	return clientPoolDoc(rec.ClientPool, "explicit", 0)
}

// ClientPoolsForInbound lists the pools of every client of the inbound, explicit first, then
// fresh announcements, keyed deterministically for the nft sets.
func ClientPoolsForInbound(inboundId int, now int64) []spraynft.ClientPool {
	var out []spraynft.ClientPool
	explicit := map[string]bool{}
	for _, r := range explicitClientPools(inboundId) {
		spec, err := addrpool.ParseClientPool(r.ClientPool)
		if err != nil {
			continue
		}
		explicit[r.SubID] = true
		out = append(out, spraynft.ClientPool{Key: "x" + strconv.Itoa(r.Id), Name: r.Email, Prefixes: spec})
	}
	var anns []model.ClientPoolAnnouncement
	if err := database.GetDB().Where("seen_at >= ?", now-int64(ClientPoolTTL/time.Second)).Order("id").Find(&anns).Error; err != nil {
		return out
	}
	var subs []struct{ SubId, Email string }
	_ = database.GetDB().Table("clients").Joins("JOIN client_inbounds ON client_inbounds.client_id = clients.id").
		Where("client_inbounds.inbound_id = ? AND clients.sub_id <> ''", inboundId).
		Order("clients.id DESC").Select("clients.sub_id, clients.email").Scan(&subs).Error
	emails := map[string]string{}
	for _, s := range subs {
		emails[s.SubId] = s.Email
	}
	for _, a := range anns {
		email, onInbound := emails[a.SubId]
		if explicit[a.SubId] || !onInbound {
			continue
		}
		spec, err := addrpool.ParseClientPool(a.Prefixes)
		if err != nil {
			continue
		}
		out = append(out, spraynft.ClientPool{Key: "a" + strconv.Itoa(a.Id), Name: email, Prefixes: spec})
	}
	return out
}

// SourcePoolPrefixes resolves the panel pool an AWG outbound sends from.
func SourcePoolPrefixes(poolId int) ([]netip.Prefix, error) {
	if poolId <= 0 {
		return nil, nil
	}
	spec, err := (&AddressPoolService{}).Resolve(poolId)
	if err != nil {
		return nil, fmt.Errorf("source pool %d: %w", poolId, err)
	}
	var list []string
	for _, p := range spec.Prefixes {
		list = append(list, p.String())
	}
	return addrpool.ParseClientPool(list)
}

// routeSourceAddr is the source address the kernel picks for UDP to server:port. Connecting a UDP
// socket sends nothing. It is a variable so tests do not depend on the routes of the host.
var routeSourceAddr = func(server netip.Addr, port int) netip.Addr {
	if !server.IsValid() || port <= 0 {
		return netip.Addr{}
	}
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(server, uint16(port))))
	if err != nil {
		return netip.Addr{}
	}
	defer c.Close()
	a, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok {
		return netip.Addr{}
	}
	ip, _ := netip.AddrFromSlice(a.IP)
	return ip.Unmap()
}

// clientMainAddr is the address a reply is folded back to: the first address of the family
// assigned to the client interface.
func clientMainAddr(address string, v6 bool) netip.Addr {
	for _, part := range strings.Split(address, ",") {
		part = strings.TrimSpace(part)
		if i := strings.IndexByte(part, '/'); i >= 0 {
			part = part[:i]
		}
		a, err := netip.ParseAddr(part)
		if err == nil && a.Is6() == v6 {
			return a
		}
	}
	return netip.Addr{}
}
