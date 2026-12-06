// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package controller

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// awgProbeURL is the connectivity check used when the panel setting is empty.
const awgProbeURL = "http://cp.cloudflare.com/generate_204"

// awgHTTPProbe issues a GET bound to ifname and reports the status code and the time to the response.
// The server AWG inbound hands only TCP and UDP to Xray, so ICMP proves nothing about a working tunnel.
// bind is nil in tests, which then dial normally.
func awgHTTPProbe(ctx context.Context, ifname, url string, bind func(string) func(network, address string, c syscall.RawConn) error) (int, int, error) {
	d := &net.Dialer{Timeout: 8 * time.Second}
	if bind != nil {
		d.Control = bind(ifname)
	}
	client := &http.Client{
		Transport: &http.Transport{DialContext: d.DialContext, DisableKeepAlives: true, ResponseHeaderTimeout: 10 * time.Second},
		Timeout:   12 * time.Second,
		// A captive or login redirect is not a reply from the open internet.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0, err
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	ms := int(time.Since(start).Milliseconds())
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return resp.StatusCode, ms, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	return resp.StatusCode, ms, nil
}

// awgPingInfo is the informational ICMP probe; its result never decides the test.
func awgPingInfo(ctx context.Context, ifname string, v6 bool) string {
	bin, target := "ping", "1.1.1.1"
	if v6 {
		bin, target = "ping6", "2606:4700:4700::1111"
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, bin, "-c", "2", "-W", "2", "-I", ifname, target).CombinedOutput()
	if !strings.Contains(string(out), "bytes from") {
		return "ICMP ping: no reply (the server inbound passes only TCP/UDP, this is normal)"
	}
	return fmt.Sprintf("ICMP ping: %d ms", parsePingLatency(string(out)))
}
