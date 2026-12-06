// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/awg"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
)

func TestNormalizeLaneURL(t *testing.T) {
	ok := map[string]string{
		"https://d.example.com/sub/abc/spray.json":       "https://d.example.com/sub/abc/spray.json",
		"https://d.example.com/sub/abc":                  "https://d.example.com/sub/abc/spray.json",
		"https://d.example.com/sub/abc/":                 "https://d.example.com/sub/abc/spray.json",
		"https://d.example.com/sub/abc/spray.nft?lane=1": "https://d.example.com/sub/abc/spray.json",
		" http://10.0.0.5:2096/s/x/spray.json?inbound=3": "http://10.0.0.5:2096/s/x/spray.json?inbound=3",
	}
	for in, want := range ok {
		got, err := NormalizeLaneURL(in)
		if err != nil || got != want {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://x/y", "https://", "https://u:p@d.example.com/sub/a", "not a url", "file:///etc/passwd"} {
		if _, err := NormalizeLaneURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLaneBackoffGrowsAndCaps(t *testing.T) {
	prev := time.Duration(0)
	for f := 1; f <= 8; f++ {
		d := laneBackoff(f)
		if d < prev || d > 5*time.Minute || d < 30*time.Second {
			t.Fatalf("fails %d: %s", f, d)
		}
		prev = d
	}
	if laneBackoff(20) != 5*time.Minute {
		t.Fatal("the backoff must cap at the refresh interval")
	}
}

func TestLaneIsDue(t *testing.T) {
	base := time.Unix(10000, 0)
	if !laneDue(laneState{}, base, 1) {
		t.Fatal("a never fetched lane is due")
	}
	st := laneState{fetchedAt: base, epoch: 3}
	if laneDue(st, base.Add(time.Minute), 3) {
		t.Fatal("not due within 5 minutes of the same epoch")
	}
	if !laneDue(st, base.Add(5*time.Minute+time.Second), 3) {
		t.Fatal("due after 5 minutes")
	}
	if !laneDue(st, base.Add(time.Minute), 4) {
		t.Fatal("due right after an epoch boundary")
	}
	failing := laneState{fetchedAt: base, checkedAt: base.Add(10 * time.Minute), fails: 1, epoch: 3}
	if laneDue(failing, base.Add(10*time.Minute+10*time.Second), 3) {
		t.Fatal("a failing lane waits out the backoff")
	}
	if !laneDue(failing, base.Add(10*time.Minute+31*time.Second), 3) {
		t.Fatal("a failing lane retries after the backoff")
	}
}

type laneFixture struct {
	srv   *httptest.Server
	doc   *spraydoc.Doc
	calls int
	fail  bool
}

func (f *laneFixture) lane() *spraydoc.Lane { return &f.doc.Lanes[0] }

func newLaneFixture(t *testing.T) *laneFixture {
	t.Helper()
	poolTestDB(t)
	l := spraydoc.Lane{}
	l.InboundId, l.Port, l.Lane, l.PoolId = 3, 51820, "spray", 1
	l.PortStart, l.PortEnd = 41000, 41999
	l.PlanAddrs, l.PlanPorts, l.PlanClientPorts, l.Epoch = 16, 64, 16, 2
	l.Pool.Id, l.Pool.Prefixes, l.Pool.Ban6, l.Pool.Ban4, l.Pool.Canonical6 = 1, []string{"2001:db8::/48"}, 64, 32, "2001:db8::1"
	l.S4, l.ListenPort = 0, 51821
	l.Digest = l.ComputeDigest()
	f := &laneFixture{doc: &spraydoc.Doc{V: 1, Lanes: []spraydoc.Lane{l}}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		if f.fail {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(f.doc)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *laneFixture) outbound(t *testing.T, extra string) *model.AwgOutbound {
	t.Helper()
	o := &model.AwgOutbound{
		Tag: "awgo-t", Enable: true, SprayLaneUrl: f.srv.URL + "/sub/abc/spray.json", SprayPick: "packet",
		Settings: fmt.Sprintf(`{"endpoint":"[2001:db8::1]:51820","s4":0%s}`, extra),
	}
	if err := database.GetDB().Create(o).Error; err != nil {
		t.Fatal(err)
	}
	return o
}

func TestFetchSprayLaneStoresTheDocAndTakesThePortFromIt(t *testing.T) {
	f := newLaneFixture(t)
	o := f.outbound(t, "")
	if err := FetchSprayLane(o.Id, time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	var row model.AwgOutbound
	database.GetDB().First(&row, o.Id)
	if !strings.Contains(row.Settings, `"listenPort":51821`) {
		t.Fatalf("the listen port of the server was not taken: %s", row.Settings)
	}
	entries := SprayClientEntries(1000)
	if len(entries) != 1 {
		t.Fatalf("entries: %+v", entries)
	}
	e := entries[0]
	if e.Params.Lane != "spray" || e.Params.ClientListen != 51821 || e.Params.ServerPort != 51820 || e.Params.Pick != "packet" {
		t.Fatalf("entry %+v", e.Params)
	}
	if _, err := renderEntry(e); err != nil {
		t.Fatalf("the entry must render: %v", err)
	}
	// Offline restart: the server is gone, the stored copy still applies.
	f.srv.Close()
	if got := SprayClientEntries(2000); len(got) != 1 {
		t.Fatalf("the cached lane must apply offline: %+v", got)
	}
}

func TestFetchSprayLaneKeepsTheLastGoodCopyOnFailure(t *testing.T) {
	f := newLaneFixture(t)
	o := f.outbound(t, "")
	if err := FetchSprayLane(o.Id, time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	f.fail = true
	if err := FetchSprayLane(o.Id, time.Unix(1100, 0)); err == nil {
		t.Fatal("a failing server must be reported")
	}
	var c model.AwgOutboundLane
	database.GetDB().First(&c, o.Id)
	if c.Doc == "" || c.Error == "" || c.Fails != 1 || c.FetchedAt != 1000 || c.CheckedAt != 1100 {
		t.Fatalf("cache %+v", c)
	}
	if strings.Contains(c.Error, "/sub/abc") {
		t.Fatalf("the error leaks the subscription URL: %s", c.Error)
	}
	if len(SprayClientEntries(1200)) != 1 {
		t.Fatal("the last good copy must keep applying")
	}
}

func TestFetchSprayLaneRefusesUnsafeData(t *testing.T) {
	f := newLaneFixture(t)
	f.lane().Pool.Prefixes = []string{"127.0.0.0/8"}
	f.lane().Pool.Canonical6 = ""
	f.lane().Pool.Canonical4 = "127.0.0.1"
	o := f.outbound(t, "")
	err := FetchSprayLane(o.Id, time.Unix(1000, 0))
	if err == nil || !strings.Contains(err.Error(), "routable") {
		t.Fatalf("got %v", err)
	}
	if len(SprayClientEntries(1000)) != 0 {
		t.Fatal("an unsafe document must never be applied")
	}
}

func TestFetchSprayLaneRefusesAListenPortInUse(t *testing.T) {
	f := newLaneFixture(t)
	addTestInbound(t, 2)
	database.GetDB().Model(&model.Inbound{}).Where("id = 2").Update("port", 51821)
	o := f.outbound(t, "")
	err := FetchSprayLane(o.Id, time.Unix(1000, 0))
	if err == nil || !strings.Contains(err.Error(), "51821") || !strings.Contains(err.Error(), "server panel") {
		t.Fatalf("a collision must be refused with a clear error, got %v", err)
	}
	var row model.AwgOutbound
	database.GetDB().First(&row, o.Id)
	if strings.Contains(row.Settings, "51821") {
		t.Fatalf("the port must never be changed silently: %s", row.Settings)
	}
	if len(SprayClientEntries(1000)) != 0 {
		t.Fatal("no rules with a colliding port")
	}
}

func TestFetchSprayLaneRefusesAnS4Mismatch(t *testing.T) {
	f := newLaneFixture(t)
	f.lane().S4 = 9
	f.lane().Digest = f.lane().ComputeDigest()
	o := f.outbound(t, "")
	database.GetDB().Model(o).Update("settings", `{"endpoint":"[2001:db8::1]:51820","s4":4}`)
	err := FetchSprayLane(o.Id, time.Unix(1000, 0))
	if err == nil || !strings.Contains(err.Error(), "S4") {
		t.Fatalf("got %v", err)
	}
}

func TestFetchSprayLaneNeedsAMatchingEndpoint(t *testing.T) {
	f := newLaneFixture(t)
	o := f.outbound(t, "")
	database.GetDB().Model(o).Update("settings", `{"endpoint":"[2001:db8::1]:12345","s4":0}`)
	if err := FetchSprayLane(o.Id, time.Unix(1000, 0)); err == nil || !strings.Contains(err.Error(), "12345") {
		t.Fatalf("got %v", err)
	}
}

func TestOutboundRefusesAProfileTogetherWithALaneURL(t *testing.T) {
	poolTestDB(t)
	o := &model.AwgOutbound{Tag: "x", SprayProfileId: 1, SprayLaneUrl: "https://d.example.com/sub/a"}
	if err := checkOutboundSprayLane(o); err == nil {
		t.Fatal("a profile and a lane URL together must be refused")
	}
	o = &model.AwgOutbound{Tag: "x", SprayLaneUrl: "https://d.example.com/sub/a", SprayPick: "bogus"}
	if err := checkOutboundSprayLane(o); err == nil {
		t.Fatal("an unknown pick must be refused")
	}
	o = &model.AwgOutbound{Tag: "x", SprayLaneUrl: "https://d.example.com/sub/a"}
	if err := checkOutboundSprayLane(o); err != nil || o.SprayLaneUrl != "https://d.example.com/sub/a/spray.json" {
		t.Fatalf("got %v, url %q", err, o.SprayLaneUrl)
	}
}

func TestOutboundIntervalRangeIsChecked(t *testing.T) {
	poolTestDB(t)
	base := "https://d.example.com/sub/a"
	for _, tc := range []struct {
		name         string
		lo, hi       int
		wantErr, url bool
	}{
		{"a range", 40, 90, false, true},
		{"fixed", 40, 0, false, true},
		{"end below start", 90, 40, true, true},
		{"range with the default start", 0, 20, true, true},
		{"too long", 40, 90000, true, true},
	} {
		o := &model.AwgOutbound{Tag: "x", SprayLaneUrl: base, SprayPick: "interval", SprayIntervalSec: tc.lo, SprayIntervalMaxSec: tc.hi}
		if err := checkOutboundSprayLane(o); (err != nil) != tc.wantErr {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
	o := &model.AwgOutbound{Tag: "x", SprayIntervalSec: 40, SprayIntervalMaxSec: 90}
	if err := checkOutboundSprayLane(o); err != nil || o.SprayIntervalMaxSec != 0 {
		t.Fatalf("an outbound without a lane keeps no interval: %v, %d", err, o.SprayIntervalMaxSec)
	}
}

func TestFetchSprayLaneDoesNotReachAHostnameThatResolvesToLoopback(t *testing.T) {
	f := newLaneFixture(t)
	o := f.outbound(t, "")
	port := f.srv.URL[strings.LastIndex(f.srv.URL, ":")+1:]
	database.GetDB().Model(o).Update("spray_lane_url", "http://localhost:"+port+"/sub/abc/spray.json")
	err := FetchSprayLane(o.Id, time.Unix(1000, 0))
	if err == nil || f.calls != 0 {
		t.Fatalf("a hostname that resolves to a private address must not be fetched: %v, %d calls", err, f.calls)
	}
}

func TestUpdatingTheLaneURLDropsTheStoredCopy(t *testing.T) {
	f := newLaneFixture(t)
	o := f.outbound(t, "")
	if err := FetchSprayLane(o.Id, time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	upd := *o
	upd.SprayLaneUrl = f.srv.URL + "/sub/other/spray.json"
	if err := (&AwgOutboundService{}).UpdateOutbound(&upd); err != nil {
		t.Fatal(err)
	}
	var n int64
	database.GetDB().Model(&model.AwgOutboundLane{}).Where("outbound_id = ?", o.Id).Count(&n)
	if n != 0 {
		t.Fatal("a copy of another subscription must not keep applying")
	}
	if err := (&AwgOutboundService{}).DelOutbound(o.Id); err != nil {
		t.Fatal(err)
	}
}

func TestParseConfTakesTheLaneURLOfTheSubscription(t *testing.T) {
	conf := "# Home awg\n# lucx-lane: https://d.example.com/sub/abc/spray.json?inbound=3\n[Interface]\nPrivateKey = k\nAddress = 10.0.0.2/32\nListenPort = 51821\n[Peer]\nPublicKey = p\nEndpoint = 203.0.113.1:51820\n"
	s, err := ParseConf(conf)
	if err != nil {
		t.Fatal(err)
	}
	if s.SprayLaneUrl != "https://d.example.com/sub/abc/spray.json?inbound=3" || s.ListenPort != 51821 {
		t.Fatalf("got %+v", s)
	}
	s, _ = ParseConf("# lucx-lane: ftp://nope\n" + conf[strings.Index(conf, "[Interface]"):])
	if s.SprayLaneUrl != "" {
		t.Fatalf("an unusable URL must be dropped, got %q", s.SprayLaneUrl)
	}
}

func TestSprayLaneURLOfAnInbound(t *testing.T) {
	sprayRulesFixture(t)
	got := SprayLaneURL("p.example.com", "sub1", 1)
	if !strings.HasSuffix(got, "/sub1/spray.json?inbound=1") || !strings.HasPrefix(got, "http") {
		t.Fatalf("got %q", got)
	}
	if SprayLaneURL("p.example.com", "sub1", 99) != "" {
		t.Fatal("an inbound with no lane has no lane URL")
	}
	database.GetDB().Model(&model.InboundLane{}).Where("inbound_id = 1").Update("lane", "hop")
	if SprayLaneURL("p.example.com", "sub1", 1) != "" {
		t.Fatal("a hop lane needs no outbound lane")
	}
}

func laneEndpointOutbound(t *testing.T, f *laneFixture, endpoint string) *model.AwgOutbound {
	t.Helper()
	o := f.outbound(t, "")
	st := fmt.Sprintf(`{"privateKey":"k","address":"10.9.0.5/32","publicKey":"pub","endpoint":%q,"s4":0}`, endpoint)
	database.GetDB().Model(o).Update("settings", st)
	return o
}

// The tunnel must dial the pool main address, or the client rules never match its packets.
func TestFetchSprayLaneReplacesAForeignEndpointWithThePoolMainAddress(t *testing.T) {
	for name, endpoint := range map[string]string{
		"domain":     "awg.example.com:51820",
		"other IPv4": "203.0.113.9:51820",
		"other IPv6": "[2001:db8:ffff::9]:51820",
	} {
		t.Run(name, func(t *testing.T) {
			f := newLaneFixture(t)
			o := laneEndpointOutbound(t, f, endpoint)
			if err := FetchSprayLane(o.Id, time.Unix(1000, 0)); err != nil {
				t.Fatal(err)
			}
			var row model.AwgOutbound
			database.GetDB().First(&row, o.Id)
			ci, ok := awg.ClientInstanceFromOutbound(&row)
			if !ok || ci.Settings.Endpoint != "[2001:db8::1]:51820" {
				t.Fatalf("the interface must use the main address, got %+v", ci.Settings.Endpoint)
			}
			if !strings.Contains(row.Settings, endpoint) {
				t.Fatalf("the typed endpoint must stay in the settings: %s", row.Settings)
			}
			st := SprayLaneStatuses([]*model.AwgOutbound{&row}, 1000)[o.Id]
			if st.EndpointReplacedBy != "[2001:db8::1]:51820" || st.Error != "" {
				t.Fatalf("status %+v", st)
			}
			if got := SprayClientEntries(1000); len(got) != 1 || got[0].Params.ServerPort != 51820 || !got[0].Params.V6 {
				t.Fatalf("entries %+v", got)
			}
		})
	}
}

func TestFetchSprayLaneKeepsTheMainAddressEndpointAsItIs(t *testing.T) {
	f := newLaneFixture(t)
	o := f.outbound(t, "")
	if err := FetchSprayLane(o.Id, time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	var row model.AwgOutbound
	database.GetDB().First(&row, o.Id)
	if strings.Contains(row.Settings, "laneEndpoint") {
		t.Fatalf("nothing to replace: %s", row.Settings)
	}
	if st := SprayLaneStatuses([]*model.AwgOutbound{&row}, 1000)[o.Id]; st.EndpointReplacedBy != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestLaneEndpointIsDroppedWithTheLaneURL(t *testing.T) {
	row := &model.AwgOutbound{Settings: `{"privateKey":"k","address":"10.9.0.5/32","publicKey":"pub","endpoint":"awg.example.com:51820","laneEndpoint":"[2001:db8::1]:51820"}`}
	if ci, _ := awg.ClientInstanceFromOutbound(row); ci.Settings.Endpoint != "awg.example.com:51820" {
		t.Fatalf("without a lane URL the typed endpoint applies, got %s", ci.Settings.Endpoint)
	}
}

func TestPickDocLaneMatchesADomainByPort(t *testing.T) {
	f := newLaneFixture(t)
	for _, ep := range []string{"awg.example.com:51820", "203.0.113.9:51820", "[2001:db8::1]:51820"} {
		if l, err := pickDocLane(*f.doc, ep); err != nil || l.Port != 51820 {
			t.Fatalf("%s: %v", ep, err)
		}
	}
	if _, err := pickDocLane(*f.doc, "awg.example.com:1"); err == nil {
		t.Fatal("another port must not match")
	}
}
