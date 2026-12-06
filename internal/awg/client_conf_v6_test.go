package awg

import (
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func clientConfFor(t *testing.T, address, allowed string) string {
	t.Helper()
	settings := `{"privateKey":"k","address":"` + address + `","publicKey":"pub","endpoint":"up:51820","allowedIPs":"` + allowed + `"}`
	ci, ok := ClientInstanceFromOutbound(&model.AwgOutbound{Id: 6, Settings: settings})
	if !ok {
		t.Fatalf("rejected %s", settings)
	}
	return renderClientConf(ci)
}

// A socket bound to awgo-N finds no IPv6 route with Table = off: the tunnel gets its own table.
func TestRenderClientConf_DualStackRoutesIPv6ThroughTheTunnel(t *testing.T) {
	conf := clientConfFor(t, "10.200.0.2/32, fd00:200::2/128", "0.0.0.0/0, ::/0")
	for _, want := range []string{
		"PostUp = ip -6 route replace default dev %i table 47006",
		"PostUp = ip -6 rule del pref 47006 2>/dev/null; ip -6 rule add oif %i lookup 47006 pref 47006",
		"PreDown = ip -6 rule del pref 47006 2>/dev/null || true",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("missing %q in:\n%s", want, conf)
		}
	}
}

func TestRenderClientConf_IPv4OnlyAddsNoIPv6Route(t *testing.T) {
	for _, tc := range [][2]string{
		{"10.200.0.2/32", "0.0.0.0/0, ::/0"},
		{"10.200.0.2/32, fd00:200::2/128", "0.0.0.0/0"},
	} {
		if conf := clientConfFor(t, tc[0], tc[1]); strings.Contains(conf, "ip -6 rule") {
			t.Errorf("%v: no IPv6 route expected:\n%s", tc, conf)
		}
	}
}
