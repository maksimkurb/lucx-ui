// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

const (
	clientListenLo = 40000
	clientListenHi = 60000
)

// defaultClientListenPort hashes key into 40000-60000 and walks on past blocked ports.
func defaultClientListenPort(key string, blocked func(int) bool) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(key))))
	const span = clientListenHi - clientListenLo + 1
	start := int(h.Sum32() % span)
	for i := 0; i < span; i++ {
		p := clientListenLo + (start+i)%span
		if !blocked(p) {
			return p
		}
	}
	return clientListenLo + start
}

// listenBlocked reports the ports a client of these inbounds cannot bind: the inbound ports and every lane range.
func listenBlocked(inboundIds []int) func(int) bool {
	db := database.GetDB()
	var ports []int
	var lanes []model.InboundLane
	if len(inboundIds) > 0 {
		db.Model(&model.Inbound{}).Where("id IN ?", inboundIds).Pluck("port", &ports)
		db.Where("inbound_id IN ?", inboundIds).Find(&lanes)
	}
	return func(p int) bool {
		for _, v := range ports {
			if v == p {
				return true
			}
		}
		for _, l := range lanes {
			if (p >= l.PortStart && p <= l.PortEnd) || (l.ClientPortEnd > 0 && p >= l.ClientPortStart && p <= l.ClientPortEnd) {
				return true
			}
		}
		return false
	}
}

func clientInboundIds(clientId int) []int {
	var ids []int
	database.GetDB().Model(&model.ClientInbound{}).Where("client_id = ?", clientId).Pluck("inbound_id", &ids)
	return ids
}

func checkListenPort(inboundIds []int, port int) error {
	if port == 0 {
		return nil
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("client listen port %d must be between 1 and 65535", port)
	}
	if listenBlocked(inboundIds)(port) {
		return fmt.Errorf("client listen port %d is the port of an inbound or inside a lane range of it: pick another", port)
	}
	return nil
}

// validateClientListenPort checks a listen port for a client that is already attached to inbounds; 0 means the default.
func validateClientListenPort(clientId, port int) error {
	return checkListenPort(clientInboundIds(clientId), port)
}

// EffectiveClientListen is the stored listen port of a client, or the hashed default, which it then stores.
func EffectiveClientListen(rec *model.ClientRecord) (int, error) {
	if rec.ListenPort > 0 {
		return rec.ListenPort, nil
	}
	p := defaultClientListenPort(rec.Email, listenBlocked(clientInboundIds(rec.Id)))
	if err := database.GetDB().Model(&model.ClientRecord{}).Where("id = ? AND awg_listen_port = 0", rec.Id).UpdateColumn("awg_listen_port", p).Error; err != nil {
		return 0, err
	}
	rec.ListenPort = p
	return p, nil
}

// ensureInboundListenPorts stores the default for every client of an inbound that has none.
func ensureInboundListenPorts(inboundId int) {
	var recs []model.ClientRecord
	database.GetDB().Joins("JOIN client_inbounds ON client_inbounds.client_id = clients.id").
		Where("client_inbounds.inbound_id = ? AND clients.awg_listen_port = 0", inboundId).Find(&recs)
	for i := range recs {
		_, _ = EffectiveClientListen(&recs[i])
	}
}

// inboundHasSprayLane reports an enabled spray or mirror lane on the inbound: only those rewrite the client port.
func inboundHasSprayLane(inboundId int) bool {
	var n int64
	database.GetDB().Model(&model.InboundLane{}).
		Where("inbound_id = ? AND enable = ? AND lane IN ?", inboundId, true, []string{"spray", "mirror"}).Count(&n)
	return n > 0
}

// AwgClientListenPort is the ListenPort an exported AWG config of the client carries: the stored or default
// port when the inbound has a spray or mirror lane, an explicit one otherwise, else 0 (no line).
func AwgClientListenPort(inbound *model.Inbound, email string, explicit int) int {
	if inbound == nil || inbound.NodeID != nil || inbound.Id == 0 {
		return explicit
	}
	if !inboundHasSprayLane(inbound.Id) {
		return explicit
	}
	var rec model.ClientRecord
	if database.GetDB().Where("email = ?", email).First(&rec).Error != nil {
		return explicit
	}
	if explicit > 0 {
		rec.ListenPort = explicit
	}
	p, err := EffectiveClientListen(&rec)
	if err != nil {
		return explicit
	}
	return p
}

// ensureLaneListenPorts gives the clients of a spray or mirror lane inbound their default listen port.
func ensureLaneListenPorts(l *model.InboundLane) {
	if l.Enable && (l.Lane == "spray" || l.Lane == "mirror") {
		ensureInboundListenPorts(l.InboundId)
	}
}
