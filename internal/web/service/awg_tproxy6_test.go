package service

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/util/json_util"
)

func TestInjectAwgTproxyIPv6FollowsTheInboundRules(t *testing.T) {
	cfg := egressTestConfig()
	cfg.RouterConfig = json_util.RawMessage(`{"balancers":[{"tag":"out","selector":["warp"]}],"rules":[
		{"type":"field","inboundTag":["api"],"outboundTag":"api"},
		{"type":"field","inboundTag":["awg-in","other"],"ip":["0.0.0.0/0"],"balancerTag":"out"},
		{"type":"field","inboundTag":["awg-in","awg-in-6"],"balancerTag":"out"}]}`)
	injectAwgEgress(cfg, awgInbound("awg-in", `{"routeThroughXray":true,"xrayRoutingMode":"tproxy","tproxyPort":51453,"address6":"fd00::1/64","outboundTag":"warp"}`))

	var routing struct {
		Rules []struct {
			InboundTag []string `json:"inboundTag"`
		} `json:"rules"`
		Balancers []any `json:"balancers"`
	}
	if err := json.Unmarshal(cfg.RouterConfig, &routing); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"awg-in", "awg-in-6"},
		{"api"},
		{"awg-in", "other", "awg-in-6"},
		{"awg-in", "awg-in-6"},
	}
	if len(routing.Rules) != len(want) || len(routing.Balancers) != 1 {
		t.Fatalf("routing reshaped: %s", cfg.RouterConfig)
	}
	for i, rule := range routing.Rules {
		if !slices.Equal(rule.InboundTag, want[i]) {
			t.Errorf("rule %d: inboundTag %q, want %q", i, rule.InboundTag, want[i])
		}
	}
}
