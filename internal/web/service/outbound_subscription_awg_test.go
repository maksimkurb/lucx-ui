package service

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/link"
	wgutil "github.com/mhsanaei/3x-ui/v3/internal/util/wireguard"
)

// kernelSub is a subscription served by a test server whose body and spray.json the test controls.
type kernelSub struct {
	t     *testing.T
	lane  *laneFixture
	body  string
	spray bool
	id    int
	url   string
}

func setKernelAwg(t *testing.T, available bool) {
	t.Helper()
	prevAvail, prevFetch, prevRemove := kernelAwgAvailable, fetchManagedLane, removeAwgClient
	kernelAwgAvailable = func() bool { return available }
	fetchManagedLane = func(int) {}
	removeAwgClient = func(string) {}
	t.Cleanup(func() { kernelAwgAvailable, fetchManagedLane, removeAwgClient = prevAvail, prevFetch, prevRemove })
}

func newKernelSub(t *testing.T) *kernelSub {
	t.Helper()
	f := newLaneFixture(t)
	k := &kernelSub{t: t, lane: f}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/spray.json") {
			if !k.spray {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(f.doc)
			return
		}
		_, _ = w.Write([]byte(k.body))
	}))
	t.Cleanup(srv.Close)
	k.url = srv.URL + "/sub/abc"
	sub := &model.OutboundSubscription{Url: k.url, AllowPrivate: true, TagPrefix: "p-", Enabled: true}
	if err := database.GetDB().Create(sub).Error; err != nil {
		t.Fatal(err)
	}
	k.id = sub.Id
	return k
}

func (k *kernelSub) laneURL() string { return k.url + "/spray.json?inbound=3" }

type awgKeys struct{ priv, pub string }

func newAwgKeys() awgKeys {
	priv, _, _ := wgutil.GenerateWireguardKeypair()
	_, pub, _ := wgutil.GenerateWireguardKeypair()
	return awgKeys{priv, pub}
}

// conf is an entry of a subscription; lane and listen are optional.
func (k awgKeys) conf(name, endpoint, lane string, listen int) string {
	conf := "# " + name + "\n"
	if lane != "" {
		conf += "# lucx-lane: " + lane + "\n"
	}
	conf += "[Interface]\nPrivateKey = " + k.priv + "\nAddress = 10.8.1.2/32\nMTU = 1320\nJc = 4\nJmin = 10\nJmax = 50\nS1 = 30\nS2 = 40\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4\n"
	if listen > 0 {
		conf += "ListenPort = " + strconv.Itoa(listen) + "\n"
	}
	return conf + "[Peer]\nPublicKey = " + k.pub + "\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = " + endpoint + "\n"
}

func awgConf(t *testing.T, name, endpoint, lane string, listen int) string {
	t.Helper()
	return newAwgKeys().conf(name, endpoint, lane, listen)
}

func incy(conf, name string) string {
	return "amneziawg://" + base64.RawURLEncoding.EncodeToString([]byte(conf)) + "#" + name
}

func (k *kernelSub) refresh() (*model.OutboundSubscription, []any) {
	k.t.Helper()
	obs, _ := (&OutboundSubscriptionService{}).Refresh(k.id)
	sub, err := (&OutboundSubscriptionService{}).Get(k.id)
	if err != nil {
		k.t.Fatal(err)
	}
	return sub, obs
}

func managedRows(t *testing.T, subID int) []model.AwgOutbound {
	t.Helper()
	var rows []model.AwgOutbound
	if err := database.GetDB().Where("subscription_id = ?", subID).Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

const laneEndpoint6 = "[2001:db8::1]:51820"

func TestSubscribedAwgWithALaneBecomesAKernelOutbound(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	sub, obs := k.refresh()
	if len(obs) != 0 {
		t.Fatalf("the tunnel must not stay a userspace outbound: %v", obs)
	}
	if sub.LastError != "" {
		t.Fatalf("lastError %q", sub.LastError)
	}
	rows := managedRows(t, k.id)
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	r := rows[0]
	if !strings.HasPrefix(r.Tag, "p-") || r.SprayLaneUrl != k.laneURL() || !r.Enable || r.SubscriptionKey == "" {
		t.Fatalf("row %+v", r)
	}
	var st struct {
		Endpoint   string `json:"endpoint"`
		ListenPort int    `json:"listenPort"`
		Jc         int    `json:"jc"`
		H1         string `json:"h1"`
	}
	if err := json.Unmarshal([]byte(r.Settings), &st); err != nil || st.Endpoint != laneEndpoint6 || st.ListenPort != 51821 || st.Jc != 4 || st.H1 != "1" {
		t.Fatalf("settings %s (%v)", r.Settings, err)
	}
	if sub.OutboundCount != 0 {
		t.Fatalf("count %d", sub.OutboundCount)
	}
}

func TestSubscribedAwgWithoutALaneStaysAUserspaceOutbound(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, "", 0), "Home")
	_, obs := k.refresh()
	if len(obs) != 1 || len(managedRows(t, k.id)) != 0 {
		t.Fatalf("obs %v rows %v", obs, managedRows(t, k.id))
	}
}

func TestSubscribedAwgTakesItsLaneFromTheSprayJsonOfTheSubscription(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.spray = true
	k.body = incy(awgConf(t, "Home", laneEndpoint6, "", 0), "Home")
	_, obs := k.refresh()
	rows := managedRows(t, k.id)
	if len(obs) != 0 || len(rows) != 1 {
		t.Fatalf("obs %v rows %+v", obs, rows)
	}
	if rows[0].SprayLaneUrl != k.url+"/spray.json" {
		t.Fatalf("lane %q", rows[0].SprayLaneUrl)
	}
	// No lane of the document serves this endpoint: the tunnel is an ordinary one.
	k.body = incy(awgConf(t, "Other", "[2001:db8::1]:60000", "", 0), "Other")
	_, obs = k.refresh()
	if len(obs) != 1 || len(managedRows(t, k.id)) != 0 {
		t.Fatalf("obs %v rows %+v", obs, managedRows(t, k.id))
	}
}

func TestSubscribedAwgKeepsItsTagAcrossTheKernelSwitch(t *testing.T) {
	k := newKernelSub(t)
	conf := awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821)
	k.body = incy(conf, "Home")
	setKernelAwg(t, false)
	_, obs := k.refresh()
	if len(obs) != 1 {
		t.Fatalf("obs %v", obs)
	}
	xrayTag, _ := obs[0].(map[string]any)["tag"].(string)

	setKernelAwg(t, true)
	_, obs = k.refresh()
	rows := managedRows(t, k.id)
	if len(obs) != 0 || len(rows) != 1 || rows[0].Tag != xrayTag {
		t.Fatalf("tag %q, obs %v, rows %+v", xrayTag, obs, rows)
	}

	setKernelAwg(t, false)
	_, obs = k.refresh()
	if len(obs) != 1 || obs[0].(map[string]any)["tag"] != xrayTag || len(managedRows(t, k.id)) != 0 {
		t.Fatalf("back to userspace: obs %v rows %+v", obs, managedRows(t, k.id))
	}
}

func TestSubscribedAwgWithALaneWarnsWithoutTheKernelModule(t *testing.T) {
	setKernelAwg(t, false)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	sub, obs := k.refresh()
	if len(obs) != 1 || len(managedRows(t, k.id)) != 0 || !strings.Contains(sub.LastError, link.LaneWarning) {
		t.Fatalf("obs %v lastError %q", obs, sub.LastError)
	}
}

func TestSubscribedAwgRefreshUpdatesTheTunnelAndKeepsLocalChoices(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	conf := awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821)
	k.body = incy(conf, "Home")
	k.refresh()
	first := managedRows(t, k.id)[0]
	if err := database.GetDB().Model(&model.AwgOutbound{}).Where("id = ?", first.Id).
		Updates(map[string]any{"enable": false, "spray_pick": "session", "spray_interval_sec": 60}).Error; err != nil {
		t.Fatal(err)
	}
	k.body = incy(strings.Replace(strings.Replace(conf, "Jc = 4", "Jc = 7", 1), "ListenPort = 51821", "ListenPort = 51900", 1), "Home")
	sub, _ := k.refresh()
	rows := managedRows(t, k.id)
	if sub.LastError != "" || len(rows) != 1 || rows[0].Id != first.Id || rows[0].Tag != first.Tag {
		t.Fatalf("lastError %q rows %+v", sub.LastError, rows)
	}
	if !strings.Contains(rows[0].Settings, `"jc":7`) || !strings.Contains(rows[0].Settings, `"listenPort":51900`) {
		t.Fatalf("settings %s", rows[0].Settings)
	}
	if rows[0].Enable || rows[0].SprayPick != "session" || rows[0].SprayIntervalSec != 60 {
		t.Fatalf("local choices lost: %+v", rows[0])
	}
}

func TestSubscribedAwgIsDeletedWithItsEntryAndItsSubscription(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home") + "\n" +
		incy(awgConf(t, "Work", laneEndpoint6, k.laneURL(), 51822), "Work")
	k.refresh()
	rows := managedRows(t, k.id)
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	if err := database.GetDB().Create(&model.AwgOutboundLane{OutboundId: rows[0].Id, Doc: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	k.body = incy(awgConf(t, "Work", laneEndpoint6, k.laneURL(), 51822), "Work")
	k.refresh()
	if left := managedRows(t, k.id); len(left) != 1 {
		t.Fatalf("a removed entry must go: %+v", left)
	}
	var n int64
	database.GetDB().Model(&model.AwgOutboundLane{}).Where("outbound_id = ?", rows[0].Id).Count(&n)
	if n != 0 {
		t.Fatal("the lane cache of a removed tunnel stays")
	}
	// A hand-made outbound is never touched.
	hand := &model.AwgOutbound{Tag: "hand", Enable: true, Settings: "{}"}
	database.GetDB().Create(hand)
	if err := (&OutboundSubscriptionService{}).Delete(k.id); err != nil {
		t.Fatal(err)
	}
	var left []model.AwgOutbound
	database.GetDB().Find(&left)
	if len(left) != 1 || left[0].Tag != "hand" {
		t.Fatalf("left %+v", left)
	}
}

func TestSubscribedAwgRefusesATakenListenPort(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	ib := &model.Inbound{Enable: true, Port: 51821, Protocol: model.AWG, Tag: "in-51821"}
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	sub, obs := k.refresh()
	if len(obs) != 0 || len(managedRows(t, k.id)) != 0 {
		t.Fatalf("a colliding tunnel is not created: obs %v rows %+v", obs, managedRows(t, k.id))
	}
	if !strings.Contains(sub.LastError, `"Home"`) || !strings.Contains(sub.LastError, "51821") {
		t.Fatalf("lastError %q must name the entry and the port", sub.LastError)
	}
	// The lane of spray.json brings its own port.
	k.spray = true
	k.body = incy(awgConf(t, "Home", laneEndpoint6, "", 0), "Home")
	sub, _ = k.refresh()
	if len(managedRows(t, k.id)) != 0 || !strings.Contains(sub.LastError, "51821") {
		t.Fatalf("fallback: rows %+v lastError %q", managedRows(t, k.id), sub.LastError)
	}
}

func TestSubscribedAwgKeepsAnExistingTunnelOnAPortCollision(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	keys := newAwgKeys()
	k.body = incy(keys.conf("Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	k.refresh()
	database.GetDB().Create(&model.Inbound{Enable: true, Port: 51900, Protocol: model.AWG, Tag: "in-51900"})
	// The same tunnel, only the port moves into a taken one.
	k.body = incy(keys.conf("Home", laneEndpoint6, k.laneURL(), 51900), "Home")
	sub, _ := k.refresh()
	rows := managedRows(t, k.id)
	if len(rows) != 1 || !strings.Contains(sub.LastError, "51900") || !strings.Contains(rows[0].Settings, `"listenPort":51821`) {
		t.Fatalf("rows %+v lastError %q", rows, sub.LastError)
	}
}

func TestSubscriptionPrefixAndEnableReachTheManagedTunnels(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	k.refresh()
	svc := &OutboundSubscriptionService{}
	sub, _ := svc.Get(k.id)
	if err := svc.Update(k.id, sub.Remark, sub.Url, "q-", "", false, 600, true, false, false); err != nil {
		t.Fatal(err)
	}
	rows := managedRows(t, k.id)
	if len(rows) != 1 || !strings.HasPrefix(rows[0].Tag, "q-") || rows[0].Enable {
		t.Fatalf("rows %+v", rows)
	}
	if err := svc.Update(k.id, sub.Remark, sub.Url, "q-", "", true, 600, true, false, false); err != nil {
		t.Fatal(err)
	}
	if rows = managedRows(t, k.id); !rows[0].Enable {
		t.Fatalf("rows %+v", rows)
	}
}

func TestManagedAwgOutboundCannotBeEditedByHand(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	k.refresh()
	row := managedRows(t, k.id)[0]
	svc := &AwgOutboundService{}
	edit := row
	edit.Tag, edit.Remark, edit.Settings, edit.SprayLaneUrl, edit.SubscriptionId = "mine", "mine", `{"endpoint":"1.1.1.1:1"}`, "", 0
	edit.SprayPick, edit.SprayIntervalSec = "interval", 45
	if err := svc.UpdateOutbound(&edit); err != nil {
		t.Fatal(err)
	}
	got, _ := svc.GetOutbound(row.Id)
	if got.Tag != row.Tag || got.Settings != row.Settings || got.SprayLaneUrl != row.SprayLaneUrl || got.SubscriptionId != k.id || got.SubscriptionKey != row.SubscriptionKey {
		t.Fatalf("managed fields were overwritten: %+v", got)
	}
	if got.SprayPick != "interval" || got.SprayIntervalSec != 45 {
		t.Fatalf("the pick of the lane stays editable: %+v", got)
	}
	if err := svc.DelOutbound(row.Id); err == nil {
		t.Fatal("a managed tunnel is deleted with its entry, not by hand")
	}
}

func TestAwgOutboundRowsNameTheirSubscription(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	database.GetDB().Model(&model.OutboundSubscription{}).Where("id = ?", k.id).Update("remark", "My provider")
	k.refresh()
	rows := managedRows(t, k.id)
	names := SubscriptionRemarks(rows2ptr(rows))
	if names[k.id] != "My provider" {
		t.Fatalf("names %v", names)
	}
}

func rows2ptr(rows []model.AwgOutbound) []*model.AwgOutbound {
	out := make([]*model.AwgOutbound, len(rows))
	for i := range rows {
		out[i] = &rows[i]
	}
	return out
}

// The tag of the Xray outbound stays a valid target of routing rules and balancers after the switch.
func TestManagedAwgTagIsAnOutboundOfTheGeneratedConfig(t *testing.T) {
	setKernelAwg(t, false)
	stubAwgUp(t)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	_, obs := k.refresh()
	xrayTag, _ := obs[0].(map[string]any)["tag"].(string)
	setKernelAwg(t, true)
	k.refresh()

	tags, err := (&AwgOutboundService{}).ActiveOutboundTags()
	if err != nil || len(tags) != 1 || tags[0] != xrayTag {
		t.Fatalf("routing tags %v (%v), want [%s]", tags, err, xrayTag)
	}
	cfg, err := (&XrayService{}).GetXrayConfig()
	if err != nil {
		t.Fatal(err)
	}
	var outbounds []map[string]any
	if err := json.Unmarshal(cfg.OutboundConfigs, &outbounds); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ob := range outbounds {
		if ob["tag"] == xrayTag {
			count++
			if ob["protocol"] != "freedom" {
				t.Fatalf("the tunnel must be a freedom outbound bound to its interface: %v", ob)
			}
		}
	}
	if count != 1 {
		t.Fatalf("tag %q appears %d times in the generated config", xrayTag, count)
	}
}

func TestPreviewListsAKernelEntryToo(t *testing.T) {
	setKernelAwg(t, true)
	k := newKernelSub(t)
	k.body = incy(awgConf(t, "Home", laneEndpoint6, k.laneURL(), 51821), "Home")
	obs, err := (&OutboundSubscriptionService{}).Preview(k.url, "", true, false)
	if err != nil || len(obs) != 1 {
		t.Fatalf("preview %v %v", obs, err)
	}
	if rows := managedRows(t, 0); len(rows) != 0 {
		t.Fatalf("a preview stores nothing: %+v", rows)
	}
}

func TestHandMadeAwgOutboundCannotClaimASubscription(t *testing.T) {
	poolTestDB(t)
	svc := &AwgOutboundService{}
	o, err := svc.AddOutbound(&model.AwgOutbound{Tag: "mine", Enable: true, SubscriptionId: 7, SubscriptionKey: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if o.SubscriptionId != 0 || o.SubscriptionKey != "" {
		t.Fatalf("%+v", o)
	}
	o.SubscriptionId = 7
	if err := svc.UpdateOutbound(o); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.GetOutbound(o.Id); got.SubscriptionId != 0 {
		t.Fatalf("%+v", got)
	}
}
