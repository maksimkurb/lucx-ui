// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/eventbus"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/masquehealth"
	"github.com/mhsanaei/3x-ui/v3/internal/util/json_util"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func masqueTestConfig() *xray.Config {
	return &xray.Config{
		RouterConfig: json_util.RawMessage(`{"domainStrategy":"AsIs","rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}`),
		OutboundConfigs: json_util.RawMessage(`[
			{"protocol":"freedom","tag":"direct"},
			{"protocol":"masque","tag":"warp-masque","settings":{}},
			{"protocol":"MASQUE","tag":"second","settings":{}},
			{"protocol":"masque","settings":{}}
		]`),
		InboundConfigs: []xray.InboundConfig{
			{Port: 62789, Protocol: "tunnel", Tag: "api", Listen: json_util.RawMessage(`"127.0.0.1"`)},
			{Port: masqueProbeBasePort, Protocol: "vless", Tag: "in-1"},
		},
	}
}

func TestInjectMasqueProbeInbounds(t *testing.T) {
	cfg := masqueTestConfig()
	injectMasqueProbeInbounds(cfg)

	var probes []xray.InboundConfig
	for _, ib := range cfg.InboundConfigs {
		if strings.HasPrefix(ib.Tag, masqueProbeInboundPrefix) {
			probes = append(probes, ib)
		}
	}
	if len(probes) != 2 {
		t.Fatalf("expected one probe inbound per tagged masque outbound, got %+v", probes)
	}
	for _, ib := range probes {
		if ib.Protocol != "socks" || string(ib.Listen) != `"127.0.0.1"` {
			t.Fatalf("probe inbound must be a loopback socks: %+v", ib)
		}
		if ib.Port == masqueProbeBasePort {
			t.Fatalf("probe inbound took a busy port: %+v", ib)
		}
	}
	if probes[0].Port == probes[1].Port {
		t.Fatalf("probe inbounds share a port: %+v", probes)
	}

	var routing egressRouting
	if err := json.Unmarshal(cfg.RouterConfig, &routing); err != nil {
		t.Fatal(err)
	}
	if routing.DomainStrategy != "AsIs" || len(routing.Rules) != 3 {
		t.Fatalf("routing %+v", routing)
	}
	want := map[string]string{MasqueProbeInboundTag("warp-masque"): "warp-masque", MasqueProbeInboundTag("second"): "second"}
	for _, r := range routing.Rules[:2] {
		if len(r.InboundTag) != 1 || want[r.InboundTag[0]] != r.OutboundTag {
			t.Fatalf("probe rule must pin its inbound to its outbound: %+v", r)
		}
	}
	if routing.Rules[2].InboundTag[0] != "api" {
		t.Fatalf("existing rules must follow the probe rules: %+v", routing.Rules)
	}
}

func TestInjectMasqueProbeInboundsWithoutMasqueIsNoop(t *testing.T) {
	cfg := egressTestConfig()
	before := string(cfg.RouterConfig)
	injectMasqueProbeInbounds(cfg)
	if len(cfg.InboundConfigs) != 1 || string(cfg.RouterConfig) != before {
		t.Fatalf("config changed without masque outbounds: %+v %s", cfg.InboundConfigs, cfg.RouterConfig)
	}
}

func TestInjectMasqueProbeInboundsIsStable(t *testing.T) {
	a, b := masqueTestConfig(), masqueTestConfig()
	injectMasqueProbeInbounds(a)
	injectMasqueProbeInbounds(b)
	if !a.Equals(b) || string(a.RouterConfig) != string(b.RouterConfig) {
		t.Fatal("the same template must give the same probe ports, or every save would reload them")
	}
}

func TestMasqueProbeTagsAreTheLiveOnes(t *testing.T) {
	cfg := masqueTestConfig()
	if got := masqueProbeTargets(cfg); len(got) != 0 {
		t.Fatalf("no probe inbound is loaded yet: %v", got)
	}
	injectMasqueProbeInbounds(cfg)
	got := masqueProbeTargets(cfg)
	if len(got) != 2 || got[0].tag != "warp-masque" || got[1].tag != "second" || got[0].port == 0 {
		t.Fatalf("targets %+v", got)
	}
}

type fakeHandlerAPI struct {
	calls  []string
	delErr error
	addErr []error
}

func (f *fakeHandlerAPI) DelOutbound(tag string) error {
	f.calls = append(f.calls, "del:"+tag)
	return f.delErr
}

func (f *fakeHandlerAPI) AddOutbound(raw []byte) error {
	f.calls = append(f.calls, "add")
	if len(f.addErr) == 0 {
		return nil
	}
	err := f.addErr[0]
	f.addErr = f.addErr[1:]
	return err
}

func TestReplaceOutbound(t *testing.T) {
	prev := masqueAddRetryDelay
	masqueAddRetryDelay = 0
	t.Cleanup(func() { masqueAddRetryDelay = prev })

	api := &fakeHandlerAPI{}
	if err := replaceOutbound(api, "warp", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if strings.Join(api.calls, ",") != "del:warp,add" {
		t.Fatalf("calls %v", api.calls)
	}

	api = &fakeHandlerAPI{delErr: errors.New("handler not found"), addErr: []error{errors.New("boom"), nil}}
	if err := replaceOutbound(api, "warp", []byte(`{}`)); err != nil {
		t.Fatalf("a missing handler and one failed add must be survived: %v", err)
	}
	if len(api.calls) != 3 {
		t.Fatalf("calls %v", api.calls)
	}

	api = &fakeHandlerAPI{delErr: errors.New("grpc down")}
	if err := replaceOutbound(api, "warp", []byte(`{}`)); err == nil || errors.Is(err, errOutboundLost) {
		t.Fatalf("a failed removal leaves the outbound in place: %v", err)
	}

	api = &fakeHandlerAPI{addErr: []error{errors.New("a"), errors.New("b"), errors.New("c")}}
	if err := replaceOutbound(api, "warp", []byte(`{}`)); !errors.Is(err, errOutboundLost) {
		t.Fatalf("an outbound that cannot be re-added is lost: %v", err)
	}
}

func TestSocksProberUsesLoopbackProxyAndReportsLatency(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer target.Close()
	port := startTestSocks(t)

	p := masqueSocksProber{portFor: func(string) int { return port }}
	got := p.Probe(context.Background(), "warp", target.URL)
	if !got.OK || got.Status != http.StatusNoContent || got.LatencyMs < 0 {
		t.Fatalf("result %+v", got)
	}

	p.portFor = func(string) int { return 0 }
	if got := p.Probe(context.Background(), "warp", target.URL); got.OK || got.Error == "" {
		t.Fatalf("a missing probe inbound must fail: %+v", got)
	}
}

func TestSocksProberTimesOutOnAHangingDestination(t *testing.T) {
	prev := masqueProbeTimeout
	masqueProbeTimeout = 300 * time.Millisecond
	t.Cleanup(func() { masqueProbeTimeout = prev })
	hang := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	defer target.Close()
	defer close(hang)
	port := startTestSocks(t)

	p := masqueSocksProber{portFor: func(string) int { return port }}
	start := time.Now()
	got := p.Probe(context.Background(), "warp", target.URL)
	if got.OK || got.Error == "" || time.Since(start) > 3*time.Second {
		t.Fatalf("result %+v after %v", got, time.Since(start))
	}
}

func TestMasqueReconnectorFallsBackToRestart(t *testing.T) {
	prev := masqueReconnectRestart
	t.Cleanup(func() { masqueReconnectRestart = prev })

	cases := []struct {
		name      string
		replace   error
		restarted bool
		wantErr   bool
	}{
		{"in place", nil, false, false},
		{"api is off", errors.New("xray API is not available"), true, false},
		{"api refuses the removal", errors.New("remove outbound [warp]: grpc down"), true, false},
		{"outbound is lost", fmt.Errorf("%w [warp]: boom", errOutboundLost), true, false},
		{"core refuses the config", fmt.Errorf("%w [warp]: bad key", errOutboundRefused), false, true},
		{"core is stopped", ErrXrayNotRunning, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			restarts := 0
			masqueReconnectRestart = func() error {
				restarts++
				return nil
			}
			r := masqueReconnector{replace: func(string) error { return c.replace }}
			err := r.Reconnect("warp")
			if (err != nil) != c.wantErr || restarts > 1 || (restarts == 1) != c.restarted {
				t.Fatalf("err %v, restarts %d", err, restarts)
			}
		})
	}

	masqueReconnectRestart = func() error { return errors.New("start failed") }
	r := masqueReconnector{replace: func(string) error { return errors.New("xray API is not available") }}
	if err := r.Reconnect("warp"); err == nil || !strings.Contains(err.Error(), "start failed") {
		t.Fatalf("a failed restart must be reported: %v", err)
	}
}

func TestMasqueEventMapping(t *testing.T) {
	cases := []struct {
		kind masquehealth.EventKind
		typ  eventbus.EventType
	}{
		{masquehealth.EventReconnected, eventbus.EventOutboundDown},
		{masquehealth.EventReconnectFailed, eventbus.EventOutboundDown},
		{masquehealth.EventLimited, eventbus.EventOutboundDown},
		{masquehealth.EventRecovered, eventbus.EventOutboundUp},
	}
	for _, c := range cases {
		e := masqueEventToBus(masquehealth.Event{Tag: "warp", Kind: c.kind, Err: "x"})
		if e.Type != c.typ || e.Source != "warp" {
			t.Errorf("%s -> %+v", c.kind, e)
		}
		if c.typ == eventbus.EventOutboundDown {
			data, _ := e.Data.(*eventbus.OutboundHealthData)
			if data == nil || data.Error == "" {
				t.Errorf("%s: down needs a reason: %+v", c.kind, e)
			}
		}
	}
}

// startTestSocks serves a no-auth SOCKS5 CONNECT proxy that dials directly.
func startTestSocks(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveTestSocks(c)
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return port
}

func serveTestSocks(c net.Conn) {
	defer c.Close()
	hdr := make([]byte, 2)
	if _, err := c.Read(hdr); err != nil {
		return
	}
	methods := make([]byte, hdr[1])
	_, _ = c.Read(methods)
	_, _ = c.Write([]byte{5, 0})
	req := make([]byte, 4)
	if _, err := c.Read(req); err != nil {
		return
	}
	var host string
	switch req[3] {
	case 1:
		b := make([]byte, 4)
		_, _ = c.Read(b)
		host = net.IP(b).String()
	case 3:
		l := make([]byte, 1)
		_, _ = c.Read(l)
		b := make([]byte, l[0])
		_, _ = c.Read(b)
		host = string(b)
	default:
		return
	}
	pb := make([]byte, 2)
	_, _ = c.Read(pb)
	dst, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(pb[0])<<8|int(pb[1]))))
	if err != nil {
		_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer dst.Close()
	_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go func() { _, _ = io.Copy(dst, c) }()
	_, _ = io.Copy(c, dst)
}

func TestMasqueHealthSettingsRoundTrip(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &MasqueHealthService{}
	got, err := svc.GetSettings()
	if err != nil || got != masquehealth.DefaultSettings() {
		t.Fatalf("defaults expected, got %+v %v", got, err)
	}
	if !svc.MasqueHealthEnabled() {
		t.Fatal("the check is on by default")
	}

	in := masquehealth.DefaultSettings()
	in.Enabled, in.IntervalSec, in.FailThreshold = false, 30, 5
	if _, err := svc.SaveSettings(in); err != nil {
		t.Fatal(err)
	}
	got, err = svc.GetSettings()
	if err != nil || got != in {
		t.Fatalf("round trip %+v %v", got, err)
	}
	if svc.MasqueHealthEnabled() {
		t.Fatal("a disabled check must not inject probe inbounds")
	}

	bad := in
	bad.IntervalSec = 1
	if _, err := svc.SaveSettings(bad); err == nil {
		t.Fatal("out-of-range interval accepted")
	}
	if got, _ := svc.GetSettings(); got != in {
		t.Fatalf("a rejected save must keep the stored settings: %+v", got)
	}
	if err := svc.settingService.saveSetting(masqueHealthSettingKey, "{broken"); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.GetSettings(); err != nil || got != masquehealth.DefaultSettings() {
		t.Fatalf("garbage must fall back to the defaults: %+v %v", got, err)
	}
}
