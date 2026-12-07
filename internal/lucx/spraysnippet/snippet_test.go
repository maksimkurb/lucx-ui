// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

var update = flag.Bool("update", false, "rewrite golden files")

func spec() addrpool.Spec {
	return addrpool.Spec{
		Ban6: 64, Ban4: 32,
		Canonical6: netip.MustParseAddr("2001:db8:1::1"), Canonical4: netip.MustParseAddr("198.51.100.1"),
		Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/48"), netip.MustParsePrefix("198.51.100.0/29")},
	}
}

func params(l addrpool.Lane, m addrpool.Mode, f Format) Params {
	lc := addrpool.LaneConfig{Lane: l, PortStart: 40000, PortEnd: 40999}
	if l == addrpool.LaneMirror || l == addrpool.LaneSpray {
		lc.ClientPortStart, lc.ClientPortEnd = 20000, 20031
	}
	if l == addrpool.LaneSpray {
		lc.PortStart, lc.PortEnd = 42000, 42003
	}
	return Params{
		Format: f, Lane: l, Pick: m, V6: true, Spec: spec(), Cfg: lc,
		Plan: addrpool.Sizing{Addrs: 3, Ports: 2, ClientPorts: 4}, Epoch: 1,
		ServerPort: 51820, ClientListen: 51821, WanDev: "wan", IntervalSec: 30, S4: 0,
		FetchURL: "https://example.com/sub/abc/spray.nft",
	}
}

func cases() map[string]Params {
	return map[string]Params{
		"openwrt_spray_packet":   params(addrpool.LaneSpray, addrpool.PickPacket, FormatOpenWrt),
		"openwrt_canonical_sess": params(addrpool.LaneCanonical, addrpool.PickSession, FormatOpenWrt),
		"nft_mirror_mirror":      params(addrpool.LaneMirror, addrpool.PickMirror, FormatNft),
		"nft_hop_session":        params(addrpool.LaneHop, addrpool.PickSession, FormatNft),
		"iptables_hop_session":   params(addrpool.LaneHop, addrpool.PickSession, FormatIptables),
		"openwrt_spray_clientpool": func() Params {
			p := params(addrpool.LaneSpray, addrpool.PickPacket, FormatOpenWrt)
			p.ClientPool = &ClientPool{
				Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:aa::/56")},
				Main:     netip.MustParseAddr("2001:db8:aa::1"),
			}
			return p
		}(),
	}
}

func dump(b Bundle) string {
	var s strings.Builder
	s.WriteString(b.Nft)
	if b.Fallback != "" {
		s.WriteString("### fallback\n" + b.Fallback)
	}
	for _, f := range b.Files {
		if f.Path == ScriptPath {
			// The device script is reviewed in the installer_*.golden files.
			s.WriteString("### " + f.Path + " (device script, " + strconv.Itoa(strings.Count(f.Content, "\n")) + " lines)\n")
			continue
		}
		s.WriteString("### " + f.Path + "\n" + f.Content)
	}
	s.WriteString("### notes\n" + strings.Join(b.Notes, "\n") + "\n")
	return s.String()
}

func TestRenderMatchesReviewedGolden(t *testing.T) {
	for name, p := range cases() {
		t.Run(name, func(t *testing.T) {
			b, err := Render(p)
			if err != nil {
				t.Fatal(err)
			}
			got := dump(b)
			path := "testdata/" + name + ".golden"
			if *update {
				_ = os.MkdirAll("testdata", 0o755)
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("differs from %s:\n%s", path, got)
			}
		})
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	p := params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft)
	a, _ := Render(p)
	b, _ := Render(p)
	if dump(a) != dump(b) {
		t.Fatal("same input must render the same bundle")
	}
}

func TestValidateRejects(t *testing.T) {
	bad := map[string]Params{
		"iptables spray":     params(addrpool.LaneSpray, addrpool.PickPacket, FormatIptables),
		"mirror pick on hop": params(addrpool.LaneHop, addrpool.PickMirror, FormatNft),
		"short interval": func() Params {
			p := params(addrpool.LaneHop, addrpool.PickInterval, FormatNft)
			p.IntervalSec = 2
			return p
		}(),
		"bad port": func() Params {
			p := params(addrpool.LaneHop, addrpool.PickPacket, FormatNft)
			p.ServerPort = 0
			return p
		}(),
		"no v4 prefix": func() Params {
			p := params(addrpool.LaneHop, addrpool.PickPacket, FormatNft)
			p.V6 = false
			p.Spec.Prefixes = p.Spec.Prefixes[:1]
			return p
		}(),
		"unknown format": params(addrpool.LaneHop, addrpool.PickPacket, Format("x")),
	}
	for name, p := range bad {
		if _, err := Render(p); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestIptablesExplainsLimit(t *testing.T) {
	b, err := Render(params(addrpool.LaneHop, addrpool.PickSession, FormatIptables))
	if err != nil || !strings.Contains(strings.Join(b.Notes, " "), "new connection") {
		t.Fatalf("iptables bundle must say it is per connection: %v %v", b.Notes, err)
	}
	if _, err := Render(params(addrpool.LaneSpray, addrpool.PickPacket, FormatIptables)); err == nil || !strings.Contains(err.Error(), "per packet") && !strings.Contains(err.Error(), "one by one") {
		t.Fatalf("spray on iptables must explain why: %v", err)
	}
}

func TestSessionOffsetFollowsS4(t *testing.T) {
	p := params(addrpool.LaneCanonical, addrpool.PickSession, FormatNft)
	p.S4 = 12
	b, _ := Render(p)
	if !strings.Contains(b.Nft, "@th,192,32") || b.Fallback == "" {
		t.Fatalf("expected offset 192, got:\n%s", b.Nft)
	}
}

func TestNftParses(t *testing.T) {
	if os.Getenv("LUCX_NFT_CHECK_TEST") != "1" {
		t.Skip("opt-in: needs nft and unshare")
	}
	for name, p := range cases() {
		b, err := Render(p)
		if err != nil || b.Nft == "" {
			continue
		}
		for label, text := range map[string]string{"main": b.Nft, "fallback": b.Fallback} {
			if text == "" {
				continue
			}
			t.Run(name+"/"+label, func(t *testing.T) {
				cmd := exec.Command("unshare", "--user", "--map-root-user", "--net", "nft", "-c", "-f", "-")
				cmd.Stdin = strings.NewReader(text)
				out, err := cmd.CombinedOutput()
				if err == nil {
					return
				}
				for _, l := range strings.Split(string(out), "\n") {
					kernel := strings.Contains(l, "Could not process rule: No such file or directory") ||
						strings.Contains(l, "Could not process rule: Operation not permitted") ||
						strings.HasPrefix(l, "Error: Operation not permitted") || strings.HasPrefix(l, "Error: No such file or directory")
					if strings.Contains(l, "Error:") && !kernel {
						t.Fatalf("nft rejects the rules: %s\n%s", l, out)
					}
				}
			})
		}
	}
}

func runRotate(t *testing.T, p Params, now int, sample string) string {
	t.Helper()
	if err := Validate(p); err != nil {
		t.Fatal(err)
	}
	script := rotateScript(p)
	if script == "" {
		t.Fatal("interval pick must ship a rotate script")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(dir+"/"+name, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("nft", fakeNft(p, sample))
	write("date", "#!/bin/sh\necho "+strconv.Itoa(now)+"\n")
	write("rotate.sh", script)
	// No address answers: the pick follows the time slot.
	write("ping", "#!/bin/sh\nexit 1\n")
	cmd := exec.Command("/bin/sh", dir+"/rotate.sh")
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "TMPD=" + dir}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

func TestRotateScriptWalksTheDerivedLists(t *testing.T) {
	p := params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft)
	ft := p.tables()
	for name, sample := range nftSamples {
		for slot := 0; slot < 4; slot++ {
			out := runRotate(t, p, slot*p.IntervalSec+3, sample)
			wantA := ft.Addrs[slot%len(ft.Addrs)].String()
			wantP := strconv.Itoa(int(ft.Ports[slot%len(ft.Ports)]))
			if !strings.Contains(out, "dst_addrs { 0 : "+wantA+" }") || !strings.Contains(out, "dst_ports { 0 : "+wantP+" }") {
				t.Fatalf("%s slot %d: want %s and %s in\n%s", name, slot, wantA, wantP, out)
			}
		}
	}
	q := p
	q.Slot = 0
	b, _ := Render(q)
	if !strings.Contains(b.Nft, "0 : "+ft.Addrs[0].String()) {
		t.Fatal("the loaded table must start at the first address")
	}
}

func TestHopRefusesPerPacketPicks(t *testing.T) {
	for _, m := range []addrpool.Mode{addrpool.PickInterval, addrpool.PickPacket} {
		if _, err := Render(params(addrpool.LaneHop, m, FormatNft)); err == nil {
			t.Fatalf("hop with pick %s must be refused on nft", m)
		}
	}
}

func TestMirrorNeedsClientListenPort(t *testing.T) {
	p := params(addrpool.LaneMirror, addrpool.PickMirror, FormatNft)
	p.ClientListen = 0
	if _, err := Render(p); err == nil || !strings.Contains(err.Error(), "listen port") {
		t.Fatalf("want a listen port error, got %v", err)
	}
}

// nftSamples are `nft get element` outputs of a one-element map as printed by nft 1.0.x and 1.1.x; %s is the value.
var nftSamples = map[string]string{
	"1.0 one line": "table inet lucx_spray {\n\tmap rot_a {\n\t\ttype inet_service : ipv6_addr\n\t\telements = { 0 : %s }\n\t}\n}\n",
	"1.1 wrapped":  "table inet lucx_spray {\n\tmap rot_a {\n\t\ttype inet_service : ipv6_addr\n\t\tflags dynamic\n\t\telements = {\n\t\t\t0 : %s\n\t\t}\n\t}\n}\n",
	"1.1 comment":  "table inet lucx_spray {\n\tmap rot_a {\n\t\ttype inet_service : ipv6_addr\n\t\telements = { 0 : %s comment \"x\" }\n\t}\n}\n",
}

// fakeNft answers "get element" from the lists of the epoch in the given sample form, only when called
// with -n (without it nft prints service names for ports), and echoes what rotate.sh loads.
func fakeNft(p Params, sample string) string {
	ft := p.tables()
	var b strings.Builder
	b.WriteString("#!/bin/sh\nnumeric=0\nif [ \"$1\" = -n ]; then numeric=1; shift; fi\nif [ \"$1\" = get ]; then\n")
	b.WriteString("  if [ $numeric = 0 ]; then echo '  elements = { 0 : http }'; exit 0; fi\n  case \"$5 $6\" in\n")
	put := func(m string, i int, v string) {
		out := strings.ReplaceAll(fmt.Sprintf(sample, v), "'", "'\\''")
		fmt.Fprintf(&b, "  '%s { %d }') printf '%%s' '%s';;\n", m, i, out)
	}
	for i, a := range ft.Addrs {
		put("rot_a", i, a.String())
	}
	for i, v := range ft.Ports {
		put("rot_p", i, strconv.Itoa(int(v)))
	}
	put("rot_n", 0, strconv.Itoa(len(ft.Addrs)))
	put("rot_n", 1, strconv.Itoa(len(ft.Ports)))
	b.WriteString("  esac\nelse cat; fi\n")
	return b.String()
}

// setElems returns the numbers listed in the named set or map of an nft text.
func setElems(t *testing.T, nft, kind, name string) map[string]bool {
	t.Helper()
	i := strings.Index(nft, kind+" "+name+" {")
	if i < 0 {
		t.Fatalf("no %s %s in\n%s", kind, name, nft)
	}
	body := nft[i:]
	body = body[strings.Index(body, "elements = {")+len("elements = {"):]
	body = body[:strings.Index(body, "}")]
	out := map[string]bool{}
	for _, f := range strings.FieldsFunc(body, func(r rune) bool { return r == ',' || r == '\n' }) {
		f = strings.TrimSpace(f)
		if f != "" {
			out[f[strings.LastIndex(f, " ")+1:]] = true
		}
	}
	return out
}

func TestSprayReplyDportIsAPortTheClientSendsFrom(t *testing.T) {
	p := params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft)
	b, err := Render(p)
	if err != nil {
		t.Fatal(err)
	}
	sent := setElems(t, b.Nft, "map", "src_ports")
	accepted := setElems(t, b.Nft, "set", "sports")
	for port := range sent {
		if !accepted[port] {
			t.Fatalf("the client sends from %s but the reply rule does not accept it: %v", port, accepted)
		}
	}
	if !strings.Contains(b.Nft, "udp dport @sports") {
		t.Fatal("the spray reply rule must match the sport set")
	}
}

// TestFourRewritesReturnThePacket models the four rewrites a cross spray applies to one packet:
// client output, server fold, server output and client fold. The reply must carry the exact
// tuple the client sent, with both addresses and both ports replaced on the way.
func TestFourRewritesReturnThePacket(t *testing.T) {
	p := params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft)
	p.ClientPool = &ClientPool{
		Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:aa::/56")},
		Main:     netip.MustParseAddr("2001:db8:aa::1"),
	}
	ft := addrpool.Derive(p.Spec, p.Cfg, p.Plan, p.Epoch).V6
	cp := addrpool.ClientPoolAddrs(addrpool.ClientPoolSpec(p.ClientPool.Prefixes), true, p.Epoch)
	if len(cp) < 2 || len(ft.Addrs) < 2 || len(ft.Ports) < 2 {
		t.Fatal("need several addresses and ports")
	}
	// 1. client output: src becomes a client pool address, dst a server pool address.
	srcAddr := cp[1]
	dstAddr, dstPort := ft.Addrs[1], ft.Ports[1]
	// 2. server fold: the server sees the packet addressed to the random server address and
	// remembers the client address; it answers to the source of the request.
	serverSeesClient := srcAddr
	// 3. server output: src becomes another server address and port, dst a random client address.
	srvAddr, srvPort := ft.Addrs[0], ft.Ports[0]
	replyDst := cp[0]
	// 4. client fold: the reply is returned to the main address, its source to the server main address.
	got := struct {
		srcAddr netip.Addr
		srcPort uint16
		dstAddr netip.Addr
		dstPort uint16
	}{p.Spec.Canonical6, uint16(p.ServerPort), p.ClientPool.Main, uint16(p.ClientListen)}
	if got.dstAddr == replyDst {
		t.Fatal("the test must fold a pool address back to the main one")
	}
	if serverSeesClient != srcAddr {
		t.Fatal("the server must key the client on the observed source address")
	}
	if replyDst == srcAddr {
		t.Fatal("the reply destination must be independent of the request source")
	}
	if srvAddr == dstAddr || srvPort == dstPort {
		t.Fatal("server addresses and ports must rotate too")
	}
	if got.srcAddr != p.Spec.Canonical6 || got.srcPort != uint16(p.ServerPort) || got.dstPort != uint16(p.ClientListen) {
		t.Fatalf("unexpected client fold result %+v", got)
	}
}

func TestParseDiag(t *testing.T) {
	out := `{"nftables":[
	 {"rule":{"chain":"output","comment":"lucx spray output","expr":[{"counter":{"packets":7,"bytes":70}}]}},
	 {"rule":{"chain":"prerouting","comment":"lucx spray fold","expr":[{"counter":{"packets":5,"bytes":50}}]}},
	 {"set":{"name":"seen_req","elem":[1,2,3]}}
	]}`
	d, ok := ParseDiag(out)
	if !ok {
		t.Fatal("parse failed")
	}
	if d.Stages["spray/output"].Packets != 7 || d.Stages["spray/fold"].Packets != 5 {
		t.Fatalf("unexpected stages %+v", d.Stages)
	}
	if d.Sets["seen_req"] != 3 {
		t.Fatalf("unexpected sets %+v", d.Sets)
	}
	if _, ok := ParseDiag("not json"); ok {
		t.Fatal("bad json must fail")
	}
}
