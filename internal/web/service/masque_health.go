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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/eventbus"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/masquehealth"
	"github.com/mhsanaei/3x-ui/v3/internal/util/json_util"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

const (
	masqueProbeInboundPrefix = "masque-probe-"
	masqueProbeBasePort      = 62900
	masqueHealthSettingKey   = "lucxMasqueHealth"
	masqueProbeBodyLimit     = 4 << 10
	masqueAddRetries         = 3
)

// XrayOriginMasqueHealth marks the full restart a masque outbound forces when the running core
// cannot replace it in place: the API is off or unreachable, or the outbound did not come back.
const XrayOriginMasqueHealth XrayOrigin = "masque_health"

var (
	masqueProbeTimeout  = 10 * time.Second
	masqueAddRetryDelay = 300 * time.Millisecond

	errOutboundLost    = errors.New("outbound was removed and could not be added back")
	errOutboundRefused = errors.New("the core refuses the outbound")
)

// masqueReconnectRestart is the forced restart a masque outbound falls back to when the running
// core cannot swap it in place; a test replaces it to keep a real core out of the unit tests.
var masqueReconnectRestart = func() error {
	return (&XrayService{}).RestartXrayFrom(true, XrayOriginMasqueHealth)
}

// MasqueProbeInboundTag is the loopback SOCKS inbound a masque outbound is probed through.
func MasqueProbeInboundTag(outboundTag string) string { return masqueProbeInboundPrefix + outboundTag }

func masqueOutboundTags(outbounds json_util.RawMessage) []string {
	var parsed []struct {
		Tag      string `json:"tag"`
		Protocol string `json:"protocol"`
	}
	if json.Unmarshal(outbounds, &parsed) != nil {
		return nil
	}
	var tags []string
	for _, ob := range parsed {
		if ob.Tag != "" && strings.EqualFold(ob.Protocol, "masque") {
			tags = append(tags, ob.Tag)
		}
	}
	return tags
}

// injectMasqueProbeInbounds gives every masque outbound a loopback SOCKS inbound pinned to it,
// so the health check measures the live tunnel instead of a fresh test instance.
func injectMasqueProbeInbounds(cfg *xray.Config) {
	tags := masqueOutboundTags(cfg.OutboundConfigs)
	if len(tags) == 0 {
		return
	}
	routing := map[string]any{}
	if len(cfg.RouterConfig) > 0 {
		if err := json.Unmarshal(cfg.RouterConfig, &routing); err != nil {
			logger.Warning("masque health: routing section is unparsable, skipping probe inbounds:", err)
			return
		}
	}
	used := make(map[int]struct{}, len(cfg.InboundConfigs))
	have := make(map[string]struct{}, len(cfg.InboundConfigs))
	for i := range cfg.InboundConfigs {
		used[cfg.InboundConfigs[i].Port] = struct{}{}
		have[cfg.InboundConfigs[i].Tag] = struct{}{}
	}
	rules, _ := routing["rules"].([]any)
	var probeRules []any
	port := masqueProbeBasePort
	for _, tag := range tags {
		inTag := MasqueProbeInboundTag(tag)
		if _, dup := have[inTag]; dup {
			continue
		}
		for {
			if _, taken := used[port]; !taken {
				break
			}
			port++
		}
		used[port] = struct{}{}
		cfg.InboundConfigs = append(cfg.InboundConfigs, xray.InboundConfig{
			Listen:   json_util.RawMessage(`"127.0.0.1"`),
			Port:     port,
			Protocol: "socks",
			Settings: json_util.RawMessage(`{"auth":"noauth","udp":false}`),
			Tag:      inTag,
		})
		probeRules = append(probeRules, map[string]any{
			"type": "field", "inboundTag": []any{inTag}, "outboundTag": tag,
		})
	}
	if len(probeRules) == 0 {
		return
	}
	routing["rules"] = append(probeRules, rules...)
	newRouting, err := json.Marshal(routing)
	if err != nil {
		logger.Warning("masque health: failed to rebuild routing section:", err)
		return
	}
	cfg.RouterConfig = json_util.RawMessage(newRouting)
}

type masqueProbeTarget struct {
	tag  string
	port int
}

// masqueProbeTargets lists the masque outbounds of a running config that have a probe inbound.
func masqueProbeTargets(cfg *xray.Config) []masqueProbeTarget {
	ports := make(map[string]int, len(cfg.InboundConfigs))
	for i := range cfg.InboundConfigs {
		if strings.HasPrefix(cfg.InboundConfigs[i].Tag, masqueProbeInboundPrefix) {
			ports[cfg.InboundConfigs[i].Tag] = cfg.InboundConfigs[i].Port
		}
	}
	var out []masqueProbeTarget
	for _, tag := range masqueOutboundTags(cfg.OutboundConfigs) {
		if port, ok := ports[MasqueProbeInboundTag(tag)]; ok {
			out = append(out, masqueProbeTarget{tag: tag, port: port})
		}
	}
	return out
}

// masqueSocksProber requests a URL through an outbound's probe inbound.
type masqueSocksProber struct {
	portFor func(tag string) int
}

func (p masqueSocksProber) Probe(ctx context.Context, tag, rawURL string) masquehealth.MasqueProbeResult {
	port := p.portFor(tag)
	if port <= 0 {
		return masquehealth.MasqueProbeResult{Error: "probe inbound is not loaded in the running core"}
	}
	proxy := &url.URL{Scheme: "socks5h", Host: "127.0.0.1:" + strconv.Itoa(port)}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		Timeout:       masqueProbeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return masquehealth.MasqueProbeResult{Error: err.Error()}
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return masquehealth.MasqueProbeResult{Error: trimProbeError(err)}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, masqueProbeBodyLimit))
	return masquehealth.MasqueProbeResult{OK: true, LatencyMs: time.Since(start).Milliseconds(), Status: resp.StatusCode}
}

func trimProbeError(err error) string {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		err = uerr.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	msg := err.Error()
	if strings.Contains(msg, "Client.Timeout") {
		return "timeout"
	}
	return msg
}

type outboundHandlerAPI interface {
	DelOutbound(tag string) error
	AddOutbound(outbound []byte) error
}

// replaceOutbound removes the handler and adds the same config back, which builds a new tunnel.
func replaceOutbound(api outboundHandlerAPI, tag string, raw []byte) error {
	if err := api.DelOutbound(tag); err != nil && !xray.IsMissingHandlerErr(err) {
		return fmt.Errorf("remove outbound [%s]: %w", tag, err)
	}
	var addErr error
	for attempt := range masqueAddRetries {
		if attempt > 0 {
			time.Sleep(masqueAddRetryDelay)
		}
		if addErr = api.AddOutbound(raw); addErr == nil {
			return nil
		}
	}
	return fmt.Errorf("%w [%s]: %w", errOutboundLost, tag, addErr)
}

// masqueReconnector replaces a masque handler of the running core through the gRPC API, which
// builds a new MASQUE session and leaves every other handler and its connections alone.
type masqueReconnector struct{ replace func(tag string) error }

func newMasqueReconnector() masqueReconnector {
	return masqueReconnector{replace: (&XrayService{}).replaceLiveMasque}
}

func (r masqueReconnector) Reconnect(tag string) error {
	err := r.replace(tag)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errOutboundRefused), errors.Is(err, ErrXrayNotRunning):
		return err
	}
	logger.Warning("masque health: outbound ["+tag+"] cannot be replaced in place, restarting Xray:", err)
	if rerr := masqueReconnectRestart(); rerr != nil {
		return errors.Join(err, rerr)
	}
	return nil
}

func (r *XrayService) replaceLiveMasque(tag string) error {
	lock.Lock()
	defer lock.Unlock()
	process := currentXrayProcess()
	if process == nil || !process.IsRunning() {
		return ErrXrayNotRunning
	}
	apiPort := process.GetAPIPort()
	if apiPort <= 0 {
		return errors.New("xray API is not available")
	}
	var raw []byte
	var elems []json.RawMessage
	if err := json.Unmarshal(process.GetConfig().OutboundConfigs, &elems); err != nil {
		return err
	}
	for _, elem := range elems {
		var meta struct {
			Tag string `json:"tag"`
		}
		if json.Unmarshal(elem, &meta) == nil && meta.Tag == tag {
			raw = elem
			break
		}
	}
	if raw == nil {
		return fmt.Errorf("outbound [%s] is not in the running config", tag)
	}
	// An outbound the core would refuse must not be removed first: a restart would refuse it too.
	if err := xray.ValidateOutboundConfig(raw); err != nil {
		return fmt.Errorf("%w [%s]: %w", errOutboundRefused, tag, err)
	}
	api := xray.XrayAPI{}
	if err := api.Init(apiPort); err != nil {
		return err
	}
	defer api.Close()
	return replaceOutbound(&api, tag, raw)
}

func masqueEventToBus(e masquehealth.Event) eventbus.Event {
	switch e.Kind {
	case masquehealth.EventRecovered:
		return eventbus.Event{Type: eventbus.EventOutboundUp, Source: e.Tag, Data: &eventbus.OutboundHealthData{}}
	case masquehealth.EventReconnected:
		return eventbus.Event{Type: eventbus.EventOutboundDown, Source: e.Tag, Data: &eventbus.OutboundHealthData{
			Error: "other destinations than Cloudflare stopped answering, the outbound was reconnected",
		}}
	case masquehealth.EventReconnectFailed:
		return eventbus.Event{Type: eventbus.EventOutboundDown, Source: e.Tag, Data: &eventbus.OutboundHealthData{
			Error: "reconnect failed: " + e.Err,
		}}
	default:
		return eventbus.Event{Type: eventbus.EventOutboundDown, Source: e.Tag, Data: &eventbus.OutboundHealthData{Error: e.Err}}
	}
}

var (
	masqueMonitorOnce sync.Once
	masqueMonitor     *masquehealth.Monitor
	masqueCycleMu     sync.Mutex
)

func sharedMasqueMonitor() *masquehealth.Monitor {
	masqueMonitorOnce.Do(func() {
		masqueMonitor = masquehealth.NewMonitor(
			masqueSocksProber{portFor: livePortForProbe},
			newMasqueReconnector(),
			func(e masquehealth.Event) {
				logger.Warningf("masque health: outbound [%s] %s %s", e.Tag, e.Kind, e.Err)
				if eventBus != nil {
					eventBus.Publish(masqueEventToBus(e))
				}
			},
		)
	})
	return masqueMonitor
}

func livePortForProbe(tag string) int {
	process := currentXrayProcess()
	if process == nil || !process.IsRunning() {
		return 0
	}
	for _, t := range masqueProbeTargets(process.GetConfig()) {
		if t.tag == tag {
			return t.port
		}
	}
	return 0
}

// MasqueHealthService keeps the settings and runs the check cycle.
type MasqueHealthService struct {
	settingService SettingService
}

// GetSettings returns the saved settings, or the defaults when none were saved.
func (s *MasqueHealthService) GetSettings() (masquehealth.MasqueHealthSettings, error) {
	set, err := s.settingService.getSetting(masqueHealthSettingKey)
	if database.IsNotFound(err) {
		return masquehealth.DefaultSettings(), nil
	}
	if err != nil {
		return masquehealth.MasqueHealthSettings{}, err
	}
	loaded := masquehealth.DefaultSettings()
	if err := json.Unmarshal([]byte(set.Value), &loaded); err != nil {
		logger.Warning("masque health: saved settings are unreadable, using defaults:", err)
		return masquehealth.DefaultSettings(), nil
	}
	normalized, err := loaded.Normalize()
	if err != nil {
		logger.Warning("masque health: saved settings are out of range, using defaults:", err)
		return masquehealth.DefaultSettings(), nil
	}
	return normalized, nil
}

// SaveSettings validates and stores the settings.
func (s *MasqueHealthService) SaveSettings(in masquehealth.MasqueHealthSettings) (masquehealth.MasqueHealthSettings, error) {
	normalized, err := in.Normalize()
	if err != nil {
		return in, err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return in, err
	}
	return normalized, s.settingService.saveSetting(masqueHealthSettingKey, string(raw))
}

// Statuses is what the outbounds page shows.
func (s *MasqueHealthService) Statuses() []masquehealth.MasqueHealthStatus {
	return sharedMasqueMonitor().Statuses()
}

// RunDueCycle probes every masque outbound of the running core when the interval has elapsed.
func (s *MasqueHealthService) RunDueCycle(ctx context.Context) {
	if !masqueCycleMu.TryLock() {
		return
	}
	defer masqueCycleMu.Unlock()
	set, err := s.GetSettings()
	if err != nil {
		logger.Warning("masque health: read settings failed:", err)
		return
	}
	monitor := sharedMasqueMonitor()
	if !set.Enabled {
		monitor.Check(ctx, nil, set)
		return
	}
	if !monitor.Due(time.Now(), time.Duration(set.IntervalSec)*time.Second) {
		return
	}
	var tags []string
	if process := currentXrayProcess(); process != nil && process.IsRunning() {
		for _, t := range masqueProbeTargets(process.GetConfig()) {
			tags = append(tags, t.tag)
		}
	}
	monitor.Check(ctx, tags, set)
}

// MasqueHealthEnabled reports whether the probe inbounds belong in the generated config.
func (s *MasqueHealthService) MasqueHealthEnabled() bool {
	set, err := s.GetSettings()
	return err == nil && set.Enabled
}
