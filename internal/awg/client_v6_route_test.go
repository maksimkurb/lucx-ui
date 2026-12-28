package awg

import (
	"slices"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestEnsureClientV6Route(t *testing.T) {
	const present = "0:\tfrom all lookup local\n47006:\tfrom all oif awgo-6 lookup 47006\n"
	const missing = "0:\tfrom all lookup local\n32766:\tfrom all lookup main\n"
	route := "-6 route replace default dev awgo-6 table 47006"
	show := "-6 rule show"
	add := "-6 rule add oif awgo-6 lookup 47006 pref 47006"

	for _, tc := range []struct {
		name, address, rules string
		want                 []string
	}{
		{"rule removed by another program", "10.0.0.2/32, fd00::2/128", missing, []string{route, show, add}},
		{"rule in place", "10.0.0.2/32, fd00::2/128", present, []string{route, show}},
		{"ipv4 only tunnel", "10.0.0.2/32", missing, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ran []string
			old := runIP
			t.Cleanup(func() { runIP = old })
			runIP = func(args ...string) ([]byte, error) {
				ran = append(ran, strings.Join(args, " "))
				return []byte(tc.rules), nil
			}
			settings := `{"privateKey":"k","address":"` + tc.address + `","publicKey":"pub","endpoint":"up:51820","allowedIPs":"0.0.0.0/0, ::/0"}`
			ci, ok := ClientInstanceFromOutbound(&model.AwgOutbound{Id: 6, Settings: settings})
			if !ok {
				t.Fatalf("rejected %s", settings)
			}
			ensureClientV6Route(ci)
			if !slices.Equal(ran, tc.want) {
				t.Errorf("ran %q, want %q", ran, tc.want)
			}
		})
	}
}
