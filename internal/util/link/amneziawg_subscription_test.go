package link

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

const subConf = `# Home
# lucx-lane: https://d.example.com/sub/abc/spray.json?inbound=3
[Interface]
PrivateKey = cPriv+/=
Address = 10.8.1.2/32
DNS = 1.1.1.1
MTU = 1320
Jc = 4
S1 = 30
H1 = 100-200

[Peer]
PublicKey = sPub=
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = [2001:db8::10]:51820
PersistentKeepalive = 25`

// legacyAwgLink is the amneziawg://key@host:port?... form a lucx subscription emits.
func legacyAwgLink(extra string) string {
	return "amneziawg://" + url.PathEscape("cPriv+/=") + "@[2001:db8::10]:51820?publickey=" + url.QueryEscape("sPub=") +
		"&address=10.8.1.2%2F32&mtu=1320&dns=1.1.1.1&keepalive=25&jc=4&s1=30&h1=100-200" + extra + "#Home"
}

func incyAwgLink(conf string) string {
	return "amneziawg://" + base64.RawURLEncoding.EncodeToString([]byte(conf)) + "#Home"
}

func TestSubscriptionBodyReadsEveryAmneziawgForm(t *testing.T) {
	cases := map[string]string{
		"legacy": legacyAwgLink(""),
		"incy":   incyAwgLink(subConf),
		"vpn":    "vpn://" + base64.RawURLEncoding.EncodeToString([]byte(subConf)),
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			res := ParseSubscription([]byte(line))
			if len(res.Outbounds) != 1 || len(res.Skipped) != 0 {
				t.Fatalf("outbounds %d, skipped %v", len(res.Outbounds), res.Skipped)
			}
			st, _ := res.Outbounds[0]["settings"].(map[string]any)
			addr, _ := st["address"].([]string)
			peers, _ := st["peers"].([]any)
			peer, _ := peers[0].(map[string]any)
			if len(addr) != 1 || addr[0] != "10.8.1.2/32" || st["secretKey"] != "cPriv+/=" || peer["publicKey"] != "sPub=" || peer["endpoint"] != "[2001:db8::10]:51820" {
				t.Fatalf("settings %+v", st)
			}
			if res.Outbounds[0]["tag"] != "Home" {
				t.Fatalf("tag %v", res.Outbounds[0]["tag"])
			}
		})
	}
}

func TestSubscriptionBodySkipsAVpnKeyOfATunnelAlreadyListed(t *testing.T) {
	vpn := "vpn://" + base64.RawURLEncoding.EncodeToString([]byte(subConf))
	for _, body := range []string{legacyAwgLink("") + "\n" + vpn, vpn + "\n" + incyAwgLink(subConf)} {
		res := ParseSubscription([]byte(body))
		if len(res.Outbounds) != 1 || len(res.Skipped) != 0 {
			t.Fatalf("outbounds %d, skipped %v", len(res.Outbounds), res.Skipped)
		}
	}
	other := "vpn://" + base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(subConf, "cPriv+/=", "otherPriv=", 1)))
	if res := ParseSubscription([]byte(legacyAwgLink("") + "\n" + other)); len(res.Outbounds) != 2 {
		t.Fatalf("another client of the same server is another tunnel: %d", len(res.Outbounds))
	}
	two := ParseSubscription([]byte(vpn + "\n" + vpn))
	if len(two.Outbounds) != 2 {
		t.Fatalf("two vpn:// keys are never merged with each other: %d", len(two.Outbounds))
	}
}

func TestSubscriptionBodyFlagsALane(t *testing.T) {
	res := ParseSubscription([]byte(incyAwgLink(subConf)))
	if len(res.Outbounds) != 1 || !res.LaneIdentities[res.Identities[0]] {
		t.Fatalf("the lane of the conf comment must be flagged: %+v", res)
	}
	res = ParseSubscription([]byte(legacyAwgLink("&lane=" + url.QueryEscape("https://d.example.com/sub/abc/spray.json"))))
	if len(res.Outbounds) != 1 || !res.LaneIdentities[res.Identities[0]] {
		t.Fatalf("the lane query parameter must be flagged: %+v", res)
	}
	res = ParseSubscription([]byte(legacyAwgLink("")))
	if len(res.LaneIdentities) != 0 {
		t.Fatalf("no lane, no flag: %+v", res.LaneIdentities)
	}
}

func TestSubscriptionBodyNamesABadAmneziawgEntry(t *testing.T) {
	res := ParseSubscription([]byte("amneziawg://" + url.PathEscape("k=") + "@h.example.com:1?address=10.0.0.2%2F32#My%20AWG\nvpn://!!!\namneziawg://bm9wZQ"))
	if len(res.Outbounds) != 0 || len(res.Skipped) != 3 {
		t.Fatalf("outbounds %d, skipped %v", len(res.Outbounds), res.Skipped)
	}
	if !strings.Contains(res.Skipped[0], `"My AWG"`) || !strings.Contains(res.Skipped[1], "vpn://") || !strings.Contains(res.Skipped[2], "amneziawg://") {
		t.Fatalf("skipped %v", res.Skipped)
	}
}

func TestSubscriptionTagSkipsTheLaneComment(t *testing.T) {
	conf := strings.Replace(subConf, "# Home\n", "", 1)
	res := ParseSubscription([]byte("vpn://" + base64.RawURLEncoding.EncodeToString([]byte(conf))))
	if len(res.Outbounds) != 1 || strings.Contains(res.Outbounds[0]["tag"].(string), "lucx-lane") {
		t.Fatalf("tag %v", res.Outbounds)
	}
}

func TestSubscriptionBodyKeepsTheConfAndLaneOfEveryForm(t *testing.T) {
	laneURL := "https://d.example.com/sub/abc/spray.json?inbound=3"
	cases := map[string]string{
		"legacy lane":      legacyAwgLink("&lane=" + url.QueryEscape(laneURL) + "&listenport=51821"),
		"legacy lucx-lane": legacyAwgLink("&lucx-lane=" + url.QueryEscape(laneURL) + "&listenport=51821"),
		"incy":             incyAwgLink(subConf + "\nListenPort = 51821"),
		"vpn":              "vpn://" + base64.RawURLEncoding.EncodeToString([]byte(subConf+"\nListenPort = 51821")),
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			res := ParseSubscription([]byte(line))
			if len(res.Outbounds) != 1 {
				t.Fatalf("outbounds %d, skipped %v", len(res.Outbounds), res.Skipped)
			}
			id := res.Identities[0]
			if res.Lanes[id] != laneURL {
				t.Fatalf("lane %q", res.Lanes[id])
			}
			conf := strings.ToLower(res.Confs[id])
			for _, want := range []string{"privatekey = cpriv+/=", "endpoint = [2001:db8::10]:51820", "listenport = 51821"} {
				if !strings.Contains(conf, want) {
					t.Fatalf("conf lacks %q:\n%s", want, conf)
				}
			}
		})
	}
	res := ParseSubscription([]byte(legacyAwgLink("")))
	if res.Confs[res.Identities[0]] == "" || len(res.Lanes) != 0 {
		t.Fatalf("a lane-less entry keeps its conf and has no lane: %+v", res)
	}
}
