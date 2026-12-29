// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package service

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	wgutil "github.com/mhsanaei/3x-ui/v3/internal/util/wireguard"
)

func awgConfInbound(settings string) *model.Inbound {
	return &model.Inbound{
		Protocol: model.AWG,
		Port:     51820,
		Settings: settings,
	}
}

func awgConfClient(priv string) *model.Client {
	return &model.Client{
		PrivateKey: priv,
		AllowedIPs: []string{"10.200.0.2/32"},
		Enable:     true,
	}
}

func TestBuildAwgClientConf_DerivesServerPubFromPrivate(t *testing.T) {
	priv, pub, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("keypair: %v", err)
	}
	settings, _ := json.Marshal(map[string]any{
		"privateKey": priv,
		"publicKey":  pub,
		"mtu":        1420,
		"dns":        "1.1.1.1",
	})
	cpriv, _, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("client keypair: %v", err)
	}
	conf, err := BuildAwgClientConf(awgConfInbound(string(settings)), awgConfClient(cpriv), "203.0.113.9", 51820)
	if err != nil {
		t.Fatalf("BuildAwgClientConf: %v", err)
	}
	if !strings.Contains(conf, "PublicKey = "+pub) {
		t.Errorf("conf must carry the server public key derived from privateKey, got:\n%s", conf)
	}
}

func TestBuildAwgClientConf_FallsBackToStoredPublicKey(t *testing.T) {
	_, pub, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("keypair: %v", err)
	}
	settings, _ := json.Marshal(map[string]any{
		"privateKey": "not-a-valid-curve25519-key",
		"publicKey":  pub,
		"mtu":        1420,
		"dns":        "1.1.1.1",
	})
	cpriv, _, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("client keypair: %v", err)
	}
	conf, err := BuildAwgClientConf(awgConfInbound(string(settings)), awgConfClient(cpriv), "203.0.113.9", 51820)
	if err != nil {
		t.Fatalf("BuildAwgClientConf must fall back to settings.publicKey when the private key cannot be parsed, got err: %v", err)
	}
	if !strings.Contains(conf, "PublicKey = "+pub) {
		t.Errorf("conf must carry the stored publicKey fallback, got:\n%s", conf)
	}
}

func TestBuildAwgClientConf_PrefersInboundPeerAddress(t *testing.T) {
	priv, pub, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("keypair: %v", err)
	}
	cpriv, _, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("client keypair: %v", err)
	}
	settings, _ := json.Marshal(map[string]any{
		"privateKey": priv,
		"publicKey":  pub,
		"mtu":        1420,
		"dns":        "1.1.1.1",
		"clients": []map[string]any{
			{"email": "demo-user", "allowedIPs": []string{"10.8.0.3/32"}},
		},
	})
	client := &model.Client{
		Email:      "demo-user",
		PrivateKey: cpriv,
		AllowedIPs: []string{"10.201.0.2/32"},
		Enable:     true,
	}
	conf, err := BuildAwgClientConf(awgConfInbound(string(settings)), client, "203.0.113.9", 51820)
	if err != nil {
		t.Fatalf("BuildAwgClientConf: %v", err)
	}
	if !strings.Contains(conf, "Address = 10.8.0.3/32") {
		t.Errorf("must use inbound peer address, got:\n%s", conf)
	}
	if strings.Contains(conf, "10.201.0.2") {
		t.Errorf("must not use table address, got:\n%s", conf)
	}
}

func TestBuildAwgClientConf_FallsBackToClientAllowedIPs(t *testing.T) {
	priv, pub, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("keypair: %v", err)
	}
	cpriv, _, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("client keypair: %v", err)
	}
	settings, _ := json.Marshal(map[string]any{
		"privateKey": priv,
		"publicKey":  pub,
		"mtu":        1420,
		"dns":        "1.1.1.1",
	})
	conf, err := BuildAwgClientConf(awgConfInbound(string(settings)), awgConfClient(cpriv), "203.0.113.9", 51820)
	if err != nil {
		t.Fatalf("BuildAwgClientConf: %v", err)
	}
	if !strings.Contains(conf, "Address = 10.200.0.2/32") {
		t.Errorf("must fall back to client AllowedIPs, got:\n%s", conf)
	}
}

func TestBuildAwgClientConf_ErrsWhenNoServerKeyRecoverable(t *testing.T) {
	settings, _ := json.Marshal(map[string]any{
		"privateKey": "",
		"publicKey":  "",
		"mtu":        1420,
		"dns":        "1.1.1.1",
	})
	cpriv, _, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("client keypair: %v", err)
	}
	if _, err := BuildAwgClientConf(awgConfInbound(string(settings)), awgConfClient(cpriv), "203.0.113.9", 51820); err == nil {
		t.Fatal("expected an error when neither privateKey nor publicKey is usable")
	}
}

func TestBuildAwgClientConf_ErrsWhenClientHasNoPrivateKey(t *testing.T) {
	priv, pub, err := wgutil.GenerateWireguardKeypair()
	if err != nil {
		t.Fatalf("keypair: %v", err)
	}
	settings, _ := json.Marshal(map[string]any{
		"privateKey": priv,
		"publicKey":  pub,
	})
	if _, err := BuildAwgClientConf(awgConfInbound(string(settings)), awgConfClient(""), "203.0.113.9", 51820); err == nil {
		t.Fatal("imported docker peers have no private key; must not emit a fake .conf")
	}
}

func TestBuildAwgClientConfRejectsControlCharacters(t *testing.T) {
	bad := "value\nPostUp = injected"
	for _, field := range []string{"privateKey", "preSharedKey", "endpoint", "address", "publicKey", "dns", "h1", "headerProtectionKey", "rekeyTimeout"} {
		t.Run(field, func(t *testing.T) {
			settings := map[string]any{"publicKey": "server-key"}
			client := awgConfClient("client-key")
			host := "example.com"
			switch field {
			case "privateKey":
				client.PrivateKey = bad
			case "preSharedKey":
				client.PreSharedKey = bad
			case "endpoint":
				host = bad
			case "address":
				client.AllowedIPs = []string{bad}
			default:
				settings[field] = bad
			}
			raw, err := json.Marshal(settings)
			if err != nil {
				t.Fatal(err)
			}
			if conf, err := BuildAwgClientConf(awgConfInbound(string(raw)), client, host, 51820); err == nil || conf != "" {
				t.Fatalf("expected rejection without config, got %q, %v", conf, err)
			}
		})
	}
}

func TestBuildAwgClientConfCarriesTheListenPortOfASprayInbound(t *testing.T) {
	sprayRulesFixture(t)
	cpriv, _, _ := wgutil.GenerateWireguardKeypair()
	spriv, _, _ := wgutil.GenerateWireguardKeypair()
	st, _ := json.Marshal(map[string]any{"privateKey": spriv})
	ib := awgConfInbound(string(st))
	ib.Id = 1
	c := awgConfClient(cpriv)
	c.Email = "a@x"
	conf, err := BuildAwgClientConf(ib, c, "203.0.113.9", ib.Port)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(conf, "ListenPort") {
		t.Fatalf("a canonical lane does not rewrite the client port, got\n%s", conf)
	}
	database.GetDB().Model(&model.InboundLane{}).Where("inbound_id = 1").Update("lane", "mirror")
	conf, _ = BuildAwgClientConf(ib, c, "203.0.113.9", ib.Port)
	var rec model.ClientRecord
	database.GetDB().Where("email = ?", "a@x").First(&rec)
	if rec.ListenPort == 0 || !strings.Contains(conf, "ListenPort = "+strconv.Itoa(rec.ListenPort)+"\n") {
		t.Fatalf("conf lacks the stored default port %d:\n%s", rec.ListenPort, conf)
	}
	if strings.Index(conf, "ListenPort") > strings.Index(conf, "[Peer]") {
		t.Fatal("ListenPort belongs to [Interface]")
	}
	database.GetDB().Model(&model.ClientRecord{}).Where("email = ?", "a@x").Update("awg_listen_port", 51234)
	c.ListenPort = 0
	conf, _ = BuildAwgClientConf(ib, c, "203.0.113.9", ib.Port)
	if !strings.Contains(conf, "ListenPort = 51234\n") {
		t.Fatalf("an edited port must be exported:\n%s", conf)
	}
}
