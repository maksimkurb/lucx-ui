package job

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/op/go-logging"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	xuilogger "github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
	"github.com/mhsanaei/3x-ui/v3/internal/web/runtime"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

const lanesStatus = `{"success":true,"obj":{"cpu":1,"mem":{"current":1,"total":2},"xray":{"version":"1","state":"running"},"panelVersion":"v3.12.0-lucx.1","panelGuid":"alpha-guid","uptime":5,"netIO":{}}}`

const lanesHello = `{"success":true,"obj":{"version":"v3.12.0-lucx.1","features":["awg"],` +
	`"pools":[{"id":4,"name":"he","prefixes":["2001:db8::/48"],"ban6":64,"ban4":32}],` +
	`"lanes":[{"inboundId":7,"port":51820,"lane":"spray","poolId":4,"portStart":40000,"portEnd":40100}]}}`

// A node added as "lanes" only: the heartbeat keeps its hello (pools and lanes) fresh,
// and neither job imports an inbound or sends a write, so another master stays in charge.
func TestLanesNodeKeepsHelloAndSeesNoWrites(t *testing.T) {
	xuilogger.InitLogger(logging.ERROR)
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	service.StartTrafficWriter()
	t.Cleanup(service.StopTrafficWriter)
	runtime.SetManager(runtime.NewManager(runtime.LocalDeps{APIPort: func() int { return 0 }, SetNeedRestart: func() {}}))
	t.Cleanup(func() { runtime.SetManager(nil) })

	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "server/status"):
			_, _ = w.Write([]byte(lanesStatus))
		case strings.HasSuffix(r.URL.Path, "lucx/hello"):
			_, _ = w.Write([]byte(lanesHello))
		case strings.HasSuffix(r.URL.Path, "inbounds/list"):
			_, _ = w.Write([]byte(`{"success":true,"obj":[{"id":1,"tag":"in-1","port":443,"protocol":"vless","enable":true,"settings":"{\"clients\":[]}","streamSettings":"{}","sniffing":"{}"}]}`))
		default:
			_, _ = w.Write([]byte(`{"success":true,"obj":[]}`))
		}
	}))
	t.Cleanup(srv.Close)
	host, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	portNum, _ := strconv.Atoi(port)
	n := &model.Node{
		Name: "alpha", Scheme: "http", Address: host, Port: portNum, BasePath: "/", ApiToken: "tok",
		Enable: true, Status: "unknown", AllowPrivateAddress: true, TlsVerifyMode: "verify", InboundSyncMode: "lanes",
	}
	if err := database.GetDB().Create(n).Error; err != nil {
		t.Fatal(err)
	}

	NewNodeHeartbeatJob().Run()
	NewNodeTrafficSyncJob().Run()
	if _, err := (&service.InboundService{}).ResetAllTraffics(); err != nil {
		t.Fatal(err)
	}

	var got model.Node
	if err := database.GetDB().First(&got, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != "online" {
		t.Fatalf("the heartbeat must run for a lanes node: status %q (%s)", got.Status, got.LastError)
	}
	info := nodetype.FromJSON(got.Features)
	if len(info.Lanes) != 1 || info.Lanes[0].InboundId != 7 || len(info.Pools) != 1 {
		t.Fatalf("hello not stored: %s", got.Features)
	}
	var inbounds int64
	database.GetDB().Model(&model.Inbound{}).Count(&inbounds)
	if inbounds != 0 {
		t.Fatalf("a lanes node adopts no inbound: %d", inbounds)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, req := range seen {
		if strings.HasPrefix(req, "GET ") || strings.HasSuffix(req, "/onlinesByGuid") {
			continue
		}
		t.Errorf("unexpected request to a lanes node: %s", req)
	}
	for _, req := range seen {
		if strings.HasSuffix(req, "inbounds/list") {
			t.Errorf("a lanes node needs no inbound snapshot: %s", req)
		}
	}
}

func TestSyncCanAdoptInboundsNeverForLanesNode(t *testing.T) {
	if syncCanAdoptInbounds(&model.Node{InboundSyncMode: "lanes"}, []string{"a"}) {
		t.Fatal("a lanes node adopts nothing, even with a leftover alias")
	}
}
