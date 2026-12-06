// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/awg"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
	"github.com/mhsanaei/3x-ui/v3/internal/util/link"
)

// Seams for tests: the kernel probe, the first lane fetch of a created tunnel and the interface teardown.
var (
	kernelAwgAvailable = awg.KernelAvailable
	fetchManagedLane   = FetchSprayLaneAsync
	removeAwgClient    = func(ifname string) {
		if awg.KernelAvailable() {
			_ = awg.GetManager().RemoveClient(ifname)
		}
	}
)

// kernelAwgEntry is a subscription entry that runs as a kernel AWG outbound instead of an Xray one.
type kernelAwgEntry struct {
	identity, tag, name, conf, laneURL string
}

// detectKernelAwg picks the AWG entries that need a kernel tunnel: those with a lane (conf comment or
// link parameter), else those whose endpoint a lane of the spray.json of the subscription serves.
// noKernel is true when such an entry exists but this host has no kernel module.
func detectKernelAwg(subURL string, res link.SubscriptionResult, identities []string) (lanes map[string]string, noKernel bool) {
	lanes = map[string]string{}
	kernel := kernelAwgAvailable()
	var doc *spraydoc.Doc
	docURL, docTried := "", false
	for _, id := range identities {
		conf := res.Confs[id]
		if conf == "" {
			continue
		}
		lane := ""
		if raw := res.Lanes[id]; raw != "" {
			if u, err := NormalizeLaneURL(raw); err == nil {
				lane = u
			}
		}
		if lane == "" && kernel {
			if !docTried {
				docTried = true
				doc, docURL = fetchSubscriptionLaneDoc(subURL)
			}
			if doc != nil {
				if st, err := ParseConf(conf); err == nil {
					if _, err := pickDocLane(*doc, st.Endpoint); err == nil {
						lane = docURL
					}
				}
			}
		}
		switch {
		case lane == "":
		case kernel:
			lanes[id] = lane
		default:
			noKernel = true
		}
	}
	return lanes, noKernel
}

// fetchSubscriptionLaneDoc reads the spray.json next to the subscription; an older server has none, which is no error.
func fetchSubscriptionLaneDoc(subURL string) (*spraydoc.Doc, string) {
	u, err := NormalizeLaneURL(subURL)
	if err != nil {
		return nil, ""
	}
	body, err := fetchLaneBody(u)
	if err != nil {
		return nil, ""
	}
	doc, err := spraydoc.Parse(body)
	if err != nil {
		return nil, ""
	}
	return &doc, u
}

// syncKernelAwg makes the AWG outbounds owned by sub match the entries: creates, updates, and deletes the
// ones whose entry is gone. It returns one line per entry that could not be applied.
func (s *OutboundSubscriptionService) syncKernelAwg(sub *model.OutboundSubscription, entries []kernelAwgEntry) []string {
	var rows []*model.AwgOutbound
	if err := database.GetDB().Where("subscription_id = ?", sub.Id).Find(&rows).Error; err != nil {
		return []string{err.Error()}
	}
	byKey := map[string]*model.AwgOutbound{}
	for _, r := range rows {
		byKey[r.SubscriptionKey] = r
	}
	var problems []string
	docs := map[string]*spraydoc.Doc{}
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.identity] = true
	}
	// Stale tunnels go first: a re-keyed entry would otherwise find its old port and tag taken by its own ghost.
	for key, r := range byKey {
		if !seen[key] {
			deleteManagedAwg(r.Id)
		}
	}
	for _, e := range entries {
		if err := upsertKernelAwg(sub, e, byKey[e.identity], docs); err != nil {
			problems = append(problems, fmt.Sprintf("AWG entry %.64q: %v", e.name, err))
		}
	}
	return problems
}

func upsertKernelAwg(sub *model.OutboundSubscription, e kernelAwgEntry, cur *model.AwgOutbound, docs map[string]*spraydoc.Doc) error {
	cs, err := ParseConf(e.conf)
	if err != nil {
		return err
	}
	cs.SprayLaneUrl = ""
	curId := 0
	var prevSt map[string]any
	if cur != nil {
		curId = cur.Id
		_ = json.Unmarshal([]byte(cur.Settings), &prevSt)
		if v, _ := prevSt["listenPort"].(float64); cs.ListenPort == 0 && v > 0 {
			cs.ListenPort = int(v)
		}
	}
	// The port a server panel gives this client wins over the one of the conf, as in FetchSprayLane.
	port := cs.ListenPort
	doc, ok := docs[e.laneURL]
	if !ok {
		if body, err := fetchLaneBody(e.laneURL); err == nil {
			if d, err := spraydoc.Parse(body); err == nil {
				doc = &d
			}
		}
		docs[e.laneURL] = doc
	}
	if doc != nil {
		if l, err := pickDocLane(*doc, cs.Endpoint); err == nil && l.ListenPort > 0 {
			port = l.ListenPort
		}
	}
	if port > 0 && takenPorts(curId)(port) {
		return fmt.Errorf("listen port %d is already used on this panel by an inbound, a lane range or another outbound: change the port of the client in the server panel", port)
	}
	raw, _ := json.Marshal(cs)
	var st map[string]any
	_ = json.Unmarshal(raw, &st)
	if le, _ := prevSt["laneEndpoint"].(string); le != "" && prevSt["endpoint"] == st["endpoint"] {
		st["laneEndpoint"] = le
	}
	settings, _ := json.Marshal(st)
	row := &model.AwgOutbound{
		Tag: e.tag, Remark: e.name, Enable: sub.Enabled, Settings: string(settings), SprayLaneUrl: e.laneURL,
		SubscriptionId: sub.Id, SubscriptionKey: e.identity,
	}
	changed := true
	if cur != nil {
		row.Id, row.Enable, row.CreatedAt = cur.Id, cur.Enable, cur.CreatedAt
		row.SprayPick, row.SprayIntervalSec, row.SprayIntervalMaxSec = cur.SprayPick, cur.SprayIntervalSec, cur.SprayIntervalMaxSec
		changed = cur.Tag != row.Tag || cur.Remark != row.Remark || cur.Settings != row.Settings || cur.SprayLaneUrl != e.laneURL
	}
	if err := (&AwgOutboundService{}).saveManaged(row); err != nil {
		return err
	}
	if changed {
		fetchManagedLane(row.Id)
	}
	return nil
}

func deleteManagedAwg(id int) {
	db := database.GetDB()
	if err := db.Delete(&model.AwgOutboundLane{}, id).Error; err != nil {
		logger.Warningf("outbound sub: drop the lane cache of awg outbound %d: %v", id, err)
	}
	if err := db.Delete(&model.AwgOutbound{}, id).Error; err != nil {
		logger.Warningf("outbound sub: delete awg outbound %d: %v", id, err)
		return
	}
	removeAwgClient("awgo-" + strconv.Itoa(id))
}

// deleteManagedAwgOf removes every AWG outbound a subscription owns.
func deleteManagedAwgOf(subID int) {
	var ids []int
	database.GetDB().Model(&model.AwgOutbound{}).Where("subscription_id = ?", subID).Pluck("id", &ids)
	for _, id := range ids {
		deleteManagedAwg(id)
	}
}

// managedAwgTags is the set of tags AWG and sidecar outbounds hold, except those a subscription owns itself.
func managedAwgTags(excludeSubID int) map[string]bool {
	used := map[string]bool{}
	db := database.GetDB()
	if db == nil {
		return used
	}
	var tags []string
	db.Model(&model.AwgOutbound{}).Where("subscription_id <> ?", excludeSubID).Pluck("tag", &tags)
	for _, t := range tags {
		used[t] = true
	}
	tags = nil
	db.Model(&model.SidecarOutbound{}).Pluck("tag", &tags)
	for _, t := range tags {
		used[t] = true
	}
	return used
}

// renameManagedAwgTags follows a prefix edit: identity -> new tag.
func renameManagedAwgTags(subID int, tags map[string]string) {
	var rows []*model.AwgOutbound
	if database.GetDB().Where("subscription_id = ?", subID).Find(&rows).Error != nil {
		return
	}
	for _, r := range rows {
		if t := tags[r.SubscriptionKey]; t != "" && t != r.Tag {
			database.GetDB().Model(&model.AwgOutbound{}).Where("id = ?", r.Id).Update("tag", t)
		}
	}
}

// SubscriptionRemarks names the subscription behind each managed AWG outbound, keyed by subscription id.
func SubscriptionRemarks(outs []*model.AwgOutbound) map[int]string {
	ids := map[int]bool{}
	for _, o := range outs {
		if o.SubscriptionId > 0 {
			ids[o.SubscriptionId] = true
		}
	}
	names := map[int]string{}
	for id := range ids {
		var sub model.OutboundSubscription
		if database.GetDB().Select("id", "remark", "url").First(&sub, id).Error == nil {
			names[id] = strings.TrimSpace(sub.Remark)
		}
	}
	return names
}
