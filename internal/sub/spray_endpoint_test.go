package sub

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/awg/vpnuri"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// laneAwgSub seeds an AWG subscription whose inbound has an enabled lane over a pool with the given main addresses.
func laneAwgSub(t *testing.T, lane string, items []model.PoolItem, canon6, canon4 string) (subID string, ib *model.Inbound) {
	t.Helper()
	initSubDB(t)
	spriv, spub := mustWireguardKeypair(t)
	cpriv, _ := mustWireguardKeypair(t)
	const email = "route@example.com"
	subID = "sub-lane-awg"
	st := fmt.Sprintf(`{"privateKey":%q,"publicKey":%q,"address":"10.80.0.1/24","awgVersion":"2","s4":5,"clients":[{"email":%q,"subId":%q,"privateKey":%q,"allowedIPs":["10.80.0.2/32"],"enable":true}]}`, spriv, spub, email, subID, cpriv)
	ib = seedTunnelSubInbound(t, model.AWG, "awg-lane", subID, email, st, 51840)
	database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", subID).Updates(map[string]any{"wg_private_key": cpriv, "wg_allowed_ips": "10.80.0.2/32"})
	pool, err := (&service.AddressPoolService{}).Add(&model.AddressPool{Name: "p", Items: items, Canonical6: canon6, Canonical4: canon4})
	if err != nil {
		t.Fatal(err)
	}
	row := &model.InboundLane{
		InboundId: ib.Id, Lane: lane, PoolId: pool.Id, PortStart: 41000, PortEnd: 41999, Enable: true,
		ClientPortStart: 20000, ClientPortEnd: 29999,
	}
	if _, err := (&service.InboundLaneService{}).Add(row); err != nil {
		t.Fatal(err)
	}
	return subID, ib
}

func decodeVpn(t *testing.T, uri string) string {
	t.Helper()
	payload, err := vpnuri.Decode(strings.TrimSpace(uri))
	if err != nil {
		t.Fatal(err)
	}
	conf, err := vpnuri.ConfFromPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	return conf
}

func TestAwgConfEndpointIsThePoolMainAddress(t *testing.T) {
	for _, lane := range []string{"spray", "mirror", "canonical"} {
		t.Run(lane, func(t *testing.T) {
			id, ib := laneAwgSub(t, lane, []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}, {Source: "static", Prefix: "198.51.100.0/24"}}, "2001:db8::10", "198.51.100.10")
			want := fmt.Sprintf("Endpoint = [2001:db8::10]:%d", ib.Port)
			body, _, err := NewSubAwgService(&SubService{}).GetAwg(id, "awg.example.com", "conf", 0)
			if err != nil || !strings.Contains(body, want) {
				t.Fatalf("err %v, want %q in:\n%s", err, want, body)
			}
			vbody, _, _ := NewSubAwgService(&SubService{}).GetAwg(id, "awg.example.com", "vpn", 0)
			conf := decodeVpn(t, vbody)
			if !strings.Contains(conf, want) {
				t.Fatalf("vpn:// endpoint:\n%s", conf)
			}
		})
	}
}

func TestAwgConfEndpointFallsBackToIPv4MainAddress(t *testing.T) {
	id, ib := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "198.51.100.0/24"}}, "", "198.51.100.10")
	body, _, err := NewSubAwgService(&SubService{}).GetAwg(id, "awg.example.com", "conf", 0)
	want := fmt.Sprintf("Endpoint = 198.51.100.10:%d", ib.Port)
	if err != nil || !strings.Contains(body, want) {
		t.Fatalf("err %v, want %q in:\n%s", err, want, body)
	}
}

func TestAwgLinksCarryThePoolMainAddress(t *testing.T) {
	for _, incy := range []bool{false, true} {
		id, ib := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
		s := NewSubService("")
		s.incyAwgExport = incy
		links, _, _, _, err := s.GetSubs(id, "awg.example.com")
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(links, "\n")
		want := fmt.Sprintf("[2001:db8::10]:%d", ib.Port)
		if incy {
			if !strings.Contains(incyConf(t, links), "Endpoint = "+want) {
				t.Fatalf("INCY conf lacks the main address:\n%s", all)
			}
			continue
		}
		if !strings.Contains(all, "@"+want) || strings.Contains(all, "@awg.example.com") {
			t.Fatalf("legacy link lacks the main address:\n%s", all)
		}
		for _, l := range splitLinkLines(all) {
			if strings.HasPrefix(l, "vpn://") {
				if conf := decodeVpn(t, l); !strings.Contains(conf, "Endpoint = "+want) {
					t.Fatalf("vpn:// endpoint:\n%s", conf)
				}
			}
		}
	}
}

func TestAwgExplicitHostAddressWinsOverThePoolMainAddress(t *testing.T) {
	id, ib := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
	seedHost(t, &model.Host{InboundId: ib.Id, SortOrder: 1, Remark: "own", Address: "edge.example.com", Port: 443})
	links, _, _, _, err := NewSubService("").GetSubs(id, "awg.example.com")
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(links, "\n")
	if !strings.Contains(all, "@edge.example.com:443") || strings.Contains(all, "2001:db8::10") {
		t.Fatalf("the host address must stay:\n%s", all)
	}
}

func TestAwgEndpointUntouchedWithoutALane(t *testing.T) {
	id, _ := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
	database.GetDB().Model(&model.InboundLane{}).Where("1 = 1").Update("enable", false)
	body, _, err := NewSubAwgService(&SubService{}).GetAwg(id, "awg.example.com", "conf", 0)
	if err != nil || strings.Contains(body, "2001:db8::10") || !strings.Contains(body, "Endpoint = 203.0.113.5:") {
		t.Fatalf("err %v:\n%s", err, body)
	}
}

// incyConf decodes the .conf an INCY amneziawg:// link carries.
func incyConf(t *testing.T, links []string) string {
	t.Helper()
	for _, l := range splitLinkLines(strings.Join(links, "\n")) {
		if body, ok := strings.CutPrefix(l, "amneziawg://"); ok {
			body, _, _ = strings.Cut(body, "#")
			if raw, err := base64.RawURLEncoding.DecodeString(body); err == nil {
				return string(raw)
			}
		}
	}
	t.Fatalf("no INCY link in %v", links)
	return ""
}

func TestAwgCustomShareAddressWinsOverThePoolMainAddress(t *testing.T) {
	id, ib := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
	database.GetDB().Model(ib).Updates(map[string]any{"share_addr_strategy": "custom", "share_addr": "vpn.example.com"})
	body, _, err := NewSubAwgService(&SubService{}).GetAwg(id, "awg.example.com", "conf", 0)
	if err != nil || !strings.Contains(body, "Endpoint = vpn.example.com:") {
		t.Fatalf("err %v:\n%s", err, body)
	}
}

// The client card shows what the server renders for one client: the main address, the listen port and the lane line.
func TestAwgClientConfIsWhatTheServerRenders(t *testing.T) {
	_, ib := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
	conf, err := NewSubAwgService(&SubService{}).GetAwgClientConf("route@example.com", ib.Id, "awg.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fmt.Sprintf("Endpoint = [2001:db8::10]:%d", ib.Port), "# lucx-lane: http", "ListenPort = "} {
		if !strings.Contains(conf, want) {
			t.Fatalf("missing %q:\n%s", want, conf)
		}
	}
	if _, err := NewSubAwgService(&SubService{}).GetAwgClientConf("nobody@example.com", ib.Id, "awg.example.com"); err == nil {
		t.Fatal("an unknown client must be an error")
	}
}

// A client panel finds the lane in the link itself, without an extra fetch of spray.json.
func TestAwgLinksCarryTheLaneOfTheInbound(t *testing.T) {
	for _, incy := range []bool{false, true} {
		id, ib := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
		s := NewSubService("")
		s.incyAwgExport = incy
		links, _, _, _, err := s.GetSubs(id, "awg.example.com")
		if err != nil {
			t.Fatal(err)
		}
		wantLane := fmt.Sprintf("/spray.json?inbound=%d", ib.Id)
		if incy {
			conf := incyConf(t, links)
			if !strings.Contains(conf, "# lucx-lane: http") || !strings.Contains(conf, wantLane) || !strings.Contains(conf, "ListenPort = ") {
				t.Fatalf("INCY conf lacks the lane:\n%s", conf)
			}
			continue
		}
		var legacy, vpn string
		for _, l := range splitLinkLines(strings.Join(links, "\n")) {
			switch {
			case strings.HasPrefix(l, "amneziawg://"):
				legacy = l
			case strings.HasPrefix(l, "vpn://"):
				vpn = l
			}
		}
		q, _ := url.Parse(legacy)
		if lane := q.Query().Get("lane"); !strings.Contains(lane, wantLane) || q.Query().Get("listenport") == "" {
			t.Fatalf("legacy link lacks lane or listenport: %s", legacy)
		}
		if conf := decodeVpn(t, vpn); !strings.Contains(conf, "# lucx-lane: http") {
			t.Fatalf("vpn:// conf lacks the lane:\n%s", conf)
		}
	}
}

func TestAwgLinksCarryNoLaneWithoutOne(t *testing.T) {
	id, _ := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
	database.GetDB().Model(&model.InboundLane{}).Where("1 = 1").Update("enable", false)
	links, _, _, _, err := NewSubService("").GetSubs(id, "awg.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(links, "\n"); strings.Contains(all, "lane=") || strings.Contains(all, "lucx-lane") {
		t.Fatalf("no lane, no marker:\n%s", all)
	}
}

// One conf per Host: a Host without an address inherits the lane's main address, and each keeps its lane line.
func TestAwgConfHostsOfALaneInbound(t *testing.T) {
	id, ib := laneAwgSub(t, "spray", []model.PoolItem{{Source: "static", Prefix: "2001:db8::/48"}}, "2001:db8::10", "")
	seedHost(t, &model.Host{InboundId: ib.Id, SortOrder: 1, Remark: "blank"})
	seedHost(t, &model.Host{InboundId: ib.Id, SortOrder: 2, Remark: "own", Address: "edge.example.com", Port: 443})
	body, _, err := NewSubAwgService(&SubService{}).GetAwg(id, "awg.example.com", "conf", 0)
	if err != nil {
		t.Fatal(err)
	}
	confs := strings.Split(body, "\n\n# ---\n\n")
	if len(confs) != 2 {
		t.Fatalf("want one conf per host, got %d:\n%s", len(confs), body)
	}
	for i, want := range []string{fmt.Sprintf("Endpoint = [2001:db8::10]:%d", ib.Port), "Endpoint = edge.example.com:443"} {
		if !strings.Contains(confs[i], want) || !strings.Contains(confs[i], "# lucx-lane: http") {
			t.Fatalf("conf %d lacks %q or its lane line:\n%s", i, want, confs[i])
		}
	}
}
