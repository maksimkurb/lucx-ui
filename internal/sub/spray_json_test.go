package sub

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/spraydoc"
	wgutil "github.com/mhsanaei/3x-ui/v3/internal/util/wireguard"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func sprayRouter(t *testing.T) (router interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}, subID string,
) {
	t.Helper()
	r, id := initHwidSubRouter(t, 0)
	var ib model.Inbound
	database.GetDB().First(&ib)
	database.GetDB().Model(&ib).Updates(map[string]any{"protocol": model.AWG, "settings": `{"s4":5}`})
	pool, err := (&service.AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, Canonical6: "2001:db8::1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&service.InboundLaneService{}).Add(&model.InboundLane{InboundId: ib.Id, Lane: "spray", PoolId: pool.Id, PortStart: 41000, PortEnd: 41999, Enable: true}); err != nil {
		t.Fatal(err)
	}
	return r, id
}

func TestSubscriptionServesSprayJSON(t *testing.T) {
	router, id := sprayRouter(t)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/"+id+"/spray.json", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status %d, type %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	doc, err := spraydoc.Parse(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("the served document must parse: %v\n%s", err, rec.Body.String())
	}
	if doc.Lanes[0].S4 != 5 || doc.Lanes[0].ListenPort < 40000 {
		t.Fatalf("lane %+v", doc.Lanes[0])
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/nope/spray.json", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown subscription = %d", rec.Code)
	}
}

func TestSubscriptionServesTheInstaller(t *testing.T) {
	router, id := sprayRouter(t)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/"+id+"/spray.sh?pick=packet", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "#!/bin/sh\n") || !strings.Contains(rec.Header().Get("Content-Type"), "text/x-shellscript") {
		t.Fatalf("status %d type %q:\n%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if !regexp.MustCompile(`PORT='[45]\d{4}'`).MatchString(rec.Body.String()) {
		t.Fatalf("the installer lacks the client listen port:\n%s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/nope/spray.sh", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown subscription = %d", rec.Code)
	}
}

func TestAwgSubscriptionCarriesTheLaneURLAndListenPort(t *testing.T) {
	_, id := sprayRouter(t)
	spriv, _, _ := wgutil.GenerateWireguardKeypair()
	cpriv, _, _ := wgutil.GenerateWireguardKeypair()
	st := fmt.Sprintf(`{"privateKey":%q,"s4":5,"clients":[{"email":"route@example.com","subId":%q,"enable":true,"privateKey":%q,"allowedIPs":["10.0.0.2/32"]}]}`, spriv, id, cpriv)
	database.GetDB().Model(&model.Inbound{}).Where("protocol = ?", model.AWG).Update("settings", st)
	database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", id).Updates(map[string]any{"wg_private_key": cpriv, "wg_allowed_ips": "10.0.0.2/32"})
	svc := NewSubAwgService(&SubService{})
	body, _, err := svc.GetAwg(id, "awg.example.com", "conf", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "# lucx-lane: http") || !strings.Contains(body, "/spray.json?inbound=") {
		t.Fatalf("the lane URL is missing:\n%s", body)
	}
	if !regexp.MustCompile(`(?m)^ListenPort = [45]\d{4}$`).MatchString(body) {
		t.Fatalf("the listen port is missing:\n%s", body)
	}
}
