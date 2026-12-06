// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraysnippet"
)

// SprayRulesRequest asks for the client rules of one inbound lane.
type SprayRulesRequest struct {
	LaneId      int    `json:"laneId" form:"laneId" validate:"required" example:"1"`
	Format      string `json:"format" form:"format" validate:"oneof=openwrt nft iptables" example:"openwrt"`
	V6          bool   `json:"v6" form:"v6" example:"true"`
	Pick        string `json:"pick" form:"pick" example:"packet"`
	IntervalSec int    `json:"intervalSec" form:"intervalSec" example:"30"`
	// IntervalMaxSec turns the interval into a range IntervalSec..IntervalMaxSec; 0 keeps it fixed.
	IntervalMaxSec int `json:"intervalMaxSec" form:"intervalMaxSec" example:"0"`
	// WanDev is optional: it only adds iifname to the reply rule (several WANs, policy routing).
	WanDev       string `json:"wanDev" form:"wanDev" example:"wan"`
	ClientListen int    `json:"clientListen" form:"clientListen" example:"51821"`
	// S4 overrides the S4 of the AWG inbound; 0 takes it from the inbound.
	S4       int    `json:"s4" form:"s4" example:"0"`
	FetchURL string `json:"fetchUrl" form:"fetchUrl" example:""`
	// SubId makes the server build the fetch URL of the subscription from the other fields.
	SubId string `json:"subId" form:"subId" example:""`
	// ClientPool is the client address pool of a spray lane: prefixes, comma or space separated.
	ClientPool string `json:"clientPool" form:"clientPool" example:"2001:db8:aa::/56"`
	// ClientMain is the client address replies are folded to; it must be of the pool family.
	ClientMain string `json:"clientMain" form:"clientMain" example:"2001:db8:aa::1"`
	// Host is the host the panel was reached on; it is only a fallback for the subscription base URL.
	Host string `json:"-" form:"-"`
	// scopeSub names the subscription whose client supplies the default listen port.
	scopeSub string
}

// SprayRulesService renders client rule bundles from the stored lanes.
type SprayRulesService struct{}

// Build renders the bundle for req at time now (unix seconds).
func (s *SprayRulesService) Build(req SprayRulesRequest, now int64) (spraysnippet.Bundle, error) {
	p, install, err := s.params(req, now)
	if err != nil {
		return spraysnippet.Bundle{}, err
	}
	b, err := spraysnippet.Render(p)
	if err != nil {
		return b, err
	}
	b.Install, b.InstallWget = install.curl, install.wget
	return b, nil
}

// BuildInstaller renders the one-file installer (spray.sh) for req.
func (s *SprayRulesService) BuildInstaller(req SprayRulesRequest, now int64) (string, error) {
	p, _, err := s.params(req, now)
	if err != nil {
		return "", err
	}
	return spraysnippet.RenderInstaller(p)
}

type installCmds struct{ curl, wget string }

func (s *SprayRulesService) params(req SprayRulesRequest, now int64) (spraysnippet.Params, installCmds, error) {
	var none installCmds
	var zero spraysnippet.Params
	if req.SubId != "" {
		if err := s.checkSubLane(&req); err != nil {
			return zero, none, err
		}
	}
	var l model.InboundLane
	if err := database.GetDB().First(&l, req.LaneId).Error; err != nil {
		return zero, none, fmt.Errorf("lane %d does not exist", req.LaneId)
	}
	var ib model.Inbound
	if err := database.GetDB().First(&ib, l.InboundId).Error; err != nil {
		return zero, none, fmt.Errorf("inbound %d does not exist", l.InboundId)
	}
	spec, err := (&AddressPoolService{}).Resolve(l.PoolId)
	if err != nil {
		return zero, none, err
	}
	explicitS4, explicitListen := req.S4, req.ClientListen
	mode := addrpool.Mode(req.Pick)
	if mode == "" {
		mode = defaultPick(addrpool.Lane(l.Lane))
	}
	if req.IntervalSec == 0 {
		req.IntervalSec = 30
	}
	if req.IntervalMaxSec != 0 && (req.IntervalMaxSec < req.IntervalSec || req.IntervalMaxSec > 86400) {
		return zero, none, fmt.Errorf("the interval range %d-%d must not end before it starts or after 86400 seconds", req.IntervalSec, req.IntervalMaxSec)
	}
	if req.IntervalMaxSec == req.IntervalSec {
		req.IntervalMaxSec = 0
	}
	var install installCmds
	if req.SubId != "" {
		fetch := req
		fetch.ClientListen, fetch.S4 = explicitListen, explicitS4
		if req.FetchURL == "" {
			req.FetchURL = s.fetchURL(fetch)
		}
		u := s.subURL(fetch, "spray.sh", false)
		install = installCmds{curl: "curl -fsSL '" + u + "' | sh", wget: "wget -qO- '" + u + "' | sh"}
	}
	if req.S4 <= 0 {
		req.S4 = inboundS4(&ib)
	}
	if req.ClientListen <= 0 {
		req.ClientListen = subClientListen(firstNonEmpty(req.SubId, req.scopeSub), ib.Id, l.Lane != string(addrpool.LaneCanonical))
	}
	cp, err := requestClientPool(req)
	if err != nil {
		return zero, none, err
	}
	return spraysnippet.Params{
		Format: spraysnippet.Format(req.Format), Lane: addrpool.Lane(l.Lane), Pick: mode, V6: req.V6,
		Spec: spec, Cfg: laneConfig(&l), Plan: lanePlan(&l, spec),
		Epoch:      addrpool.EffectiveEpoch(l.Epoch, l.EpochStart, l.EpochPeriod, now),
		ServerPort: ib.Port, ClientListen: req.ClientListen, WanDev: req.WanDev,
		IntervalSec: req.IntervalSec, IntervalMaxSec: req.IntervalMaxSec, S4: req.S4, FetchURL: req.FetchURL, ClientPool: cp,
	}, install, nil
}

// requestClientPool parses the optional client address pool of a router request.
func requestClientPool(req SprayRulesRequest) (*spraysnippet.ClientPool, error) {
	list := strings.FieldsFunc(req.ClientPool, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
	if len(list) == 0 {
		return nil, nil
	}
	prefixes, err := addrpool.ParseClientPool(list)
	if err != nil {
		return nil, err
	}
	main, err := netip.ParseAddr(strings.TrimSpace(req.ClientMain))
	if err != nil {
		return nil, fmt.Errorf("clientMain %q: %w", req.ClientMain, err)
	}
	return &spraysnippet.ClientPool{Prefixes: prefixes, Main: main}, nil
}

// inboundS4 is the S4 pad of an AWG inbound: the client and the server must use the same one.
func inboundS4(ib *model.Inbound) int {
	var st struct {
		S4 int `json:"s4"`
	}
	if ib.Protocol != model.AWG || json.Unmarshal([]byte(ib.Settings), &st) != nil || st.S4 < 0 {
		return 0
	}
	return st.S4
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// subClientListen is the listen port of the client of subId on inbound ib (0 when the subscription is unknown); mint stores the default of a client without one.
func subClientListen(subId string, ibId int, mint bool) int {
	if subId == "" {
		return 0
	}
	var rec model.ClientRecord
	if err := database.GetDB().Joins("JOIN client_inbounds ON client_inbounds.client_id = clients.id").
		Where("clients.sub_id = ? AND client_inbounds.inbound_id = ?", subId, ibId).Order("clients.id").First(&rec).Error; err != nil {
		return 0
	}
	if !mint {
		return rec.ListenPort
	}
	p, err := EffectiveClientListen(&rec)
	if err != nil {
		return 0
	}
	return p
}

func defaultPick(l addrpool.Lane) addrpool.Mode {
	if l == addrpool.LaneMirror {
		return addrpool.PickMirror
	}
	return addrpool.PickPacket
}

// subInbounds lists the inbounds of the enabled, unexpired clients that share subId.
func subInbounds(subId string) ([]int, error) {
	var ids []int
	err := database.GetDB().Table("client_inbounds").
		Joins("JOIN clients ON clients.id = client_inbounds.client_id").
		Where("clients.sub_id = ? AND clients.sub_id <> '' AND clients.enable = ? AND (clients.expiry_time <= 0 OR clients.expiry_time > ?)", subId, true, time.Now().UnixMilli()).Pluck("client_inbounds.inbound_id", &ids).Error
	if err != nil || len(ids) == 0 {
		return nil, fmt.Errorf("subscription not found")
	}
	return ids, nil
}

// subLanes lists the enabled class B lanes on the inbounds of subId, narrowed to laneId when set.
func subLanes(subId string, laneId int) ([]*model.InboundLane, error) {
	ids, err := subInbounds(subId)
	if err != nil {
		return nil, err
	}
	var lanes []*model.InboundLane
	q := database.GetDB().Where("enable = ? AND inbound_id IN ? AND lane <> ?", true, ids, string(addrpool.LaneHop)).Order("id")
	if laneId > 0 {
		q = q.Where("id = ?", laneId)
	}
	if err := q.Find(&lanes).Error; err != nil || len(lanes) == 0 {
		return nil, fmt.Errorf("no router rules for this subscription")
	}
	return lanes, nil
}

// checkSubLane picks the lane of the subscription when none is named and refuses a lane it does not own.
func (s *SprayRulesService) checkSubLane(req *SprayRulesRequest) error {
	lanes, err := subLanes(req.SubId, req.LaneId)
	if err != nil {
		return err
	}
	req.LaneId = lanes[0].Id
	return nil
}

// fetchURL is the address a router refetches its rules from: the subscription of subId with every parameter.
func (s *SprayRulesService) fetchURL(req SprayRulesRequest) string {
	return s.subURL(req, "spray.nft", true)
}

// subURL is the address of a file of the subscription of req.SubId with the parameters of the request.
func (s *SprayRulesService) subURL(req SprayRulesRequest, file string, withFormat bool) string {
	ss := &SettingService{}
	base, _ := ss.GetSubURI()
	if base == "" {
		path, _ := ss.GetSubPath()
		base = ss.BuildSubURIBase(req.Host) + path
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	v := url.Values{}
	if withFormat {
		v.Set("format", req.Format)
	}
	if !req.V6 {
		v.Set("v6", "0")
	}
	v.Set("lane", strconv.Itoa(req.LaneId))
	if req.Pick != "" {
		v.Set("pick", req.Pick)
	}
	if req.IntervalSec > 0 {
		v.Set("interval", strconv.Itoa(req.IntervalSec))
	}
	if req.IntervalMaxSec > req.IntervalSec {
		v.Set("intervalMax", strconv.Itoa(req.IntervalMaxSec))
	}
	if req.WanDev != "" {
		v.Set("wan", req.WanDev)
	}
	if req.ClientListen > 0 {
		v.Set("listen", strconv.Itoa(req.ClientListen))
	}
	if req.S4 > 0 {
		v.Set("s4", strconv.Itoa(req.S4))
	}
	if req.ClientPool != "" {
		v.Set("clientPool", req.ClientPool)
	}
	if req.ClientMain != "" {
		v.Set("clientMain", req.ClientMain)
	}
	return base + url.PathEscape(req.SubId) + "/" + file + "?" + v.Encode()
}

// ForSubId finds the first enabled class B lane (optionally laneId) on the inbounds of the client with subId.
func (s *SprayRulesService) ForSubId(subId string, laneId int, req SprayRulesRequest) (spraysnippet.Bundle, error) {
	lanes, err := subLanes(subId, laneId)
	if err != nil {
		return spraysnippet.Bundle{}, err
	}
	req.LaneId = lanes[0].Id
	req.scopeSub = subId
	return s.Build(req, time.Now().Unix())
}
