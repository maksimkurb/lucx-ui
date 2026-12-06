// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

func installerCases() map[string]Params {
	return map[string]Params{
		"installer_spray_packet":       params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft),
		"installer_canonical_interval": params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft),
		"installer_mirror_no_refresh": func() Params {
			p := params(addrpool.LaneMirror, addrpool.PickMirror, FormatNft)
			p.FetchURL = ""
			return p
		}(),
		"installer_spray_clientpool": func() Params {
			p := params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft)
			p.ClientPool = &ClientPool{
				Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8:aa::/56")},
				Main:     netip.MustParseAddr("2001:db8:aa::1"),
			}
			return p
		}(),
	}
}

func TestInstallerMatchesReviewedGolden(t *testing.T) {
	for name, p := range installerCases() {
		t.Run(name, func(t *testing.T) {
			got, err := RenderInstaller(p)
			if err != nil {
				t.Fatal(err)
			}
			path := "testdata/" + name + ".golden"
			if *update {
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

func TestInstallerPassesShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck is not installed")
	}
	for name, p := range installerCases() {
		wrapper, err := RenderInstaller(p)
		if err != nil {
			t.Fatal(err)
		}
		// The wrapper only carries the device script in a here-document, so both are checked.
		script, err := RenderScript(p)
		if err != nil {
			t.Fatal(err)
		}
		for kind, s := range map[string]string{"installer": wrapper, "spray.sh": script} {
			file := filepath.Join(t.TempDir(), name+".sh")
			if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
			// The generated scripts must be clean POSIX sh (BusyBox ash on a router).
			out, err := exec.Command(sc, "-s", "sh", "-S", "warning", file).CombinedOutput()
			if err != nil {
				t.Errorf("%s %s: shellcheck:\n%s", name, kind, out)
			}
		}
	}
}

func TestInstallerRefusesWhatRenderRefuses(t *testing.T) {
	p := params(addrpool.LaneHop, addrpool.PickPacket, FormatNft)
	if _, err := RenderInstaller(p); err == nil {
		t.Fatal("hop with pick packet is refused on nft, so is its installer")
	}
}

// sandbox runs an installer against a fake root and fake system tools that log every call.
type sandbox struct {
	t    *testing.T
	root string
	bin  string
	log  string
	tmp  string
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	d := t.TempDir()
	sb := &sandbox{t: t, root: filepath.Join(d, "root"), bin: filepath.Join(d, "bin"), log: filepath.Join(d, "calls.log"), tmp: filepath.Join(d, "tmp")}
	for _, dir := range []string{sb.root, sb.bin, sb.tmp} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"awk", "grep", "dirname", "mkdir", "cat", "chmod", "mv", "rm", "rmdir", "sed", "cut", "tr", "head", "sleep", "md5sum", "date", "wc"} {
		if p, err := exec.LookPath(tool); err == nil {
			_ = os.Symlink(p, filepath.Join(sb.bin, tool))
		}
	}
	for _, tool := range []string{"nft", "systemctl", "uci", "crontab", "sh", "pkill", "nohup"} {
		sb.stub(tool, "")
	}
	return sb
}

// stub installs a tool that logs its arguments and then runs body.
func (sb *sandbox) stub(name, body string) {
	script := "#!/bin/sh\nprintf '%s %s\\n' '" + name + "' \"$*\" >> '" + sb.log + "'\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(sb.bin, name), []byte(script), 0o755); err != nil {
		sb.t.Fatal(err)
	}
}

func (sb *sandbox) mkdir(rel string) {
	if err := os.MkdirAll(filepath.Join(sb.root, rel), 0o755); err != nil {
		sb.t.Fatal(err)
	}
}

func (sb *sandbox) run(script string, args ...string) (string, error) {
	f := filepath.Join(sb.t.TempDir(), "install.sh")
	if err := os.WriteFile(f, []byte(script), 0o644); err != nil {
		sb.t.Fatal(err)
	}
	return sb.exec(f, args...)
}

// device runs the installed /etc/lucx/spray.sh of the fake root, as cron, procd or systemd would.
func (sb *sandbox) device(args ...string) (string, error) {
	return sb.exec(filepath.Join(sb.root, "etc/lucx/spray.sh"), args...)
}

func (sb *sandbox) exec(f string, args ...string) (string, error) {
	cmd := exec.Command("/bin/sh", append([]string{f}, args...)...)
	cmd.Env = []string{"PATH=" + sb.bin, "LUCX_ROOT=" + sb.root, "TMPDIR=" + sb.tmp}
	ownGroup(cmd)
	out, err := cmd.CombinedOutput()
	settle(cmd)
	return string(out), err
}

func (sb *sandbox) calls() string {
	b, _ := os.ReadFile(sb.log)
	return string(b)
}

func (sb *sandbox) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(sb.root, rel))
	return err == nil
}

func mustInstaller(t *testing.T, p Params) string {
	t.Helper()
	s, err := RenderInstaller(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const udpTaken = "UNCONN 0 0 0.0.0.0:51821 0.0.0.0:*\nUNCONN 0 0 *:68 *:*\n"

func TestInstallerOnASystemdHostInstallsIdempotentlyAndUninstalls(t *testing.T) {
	sb := newSandbox(t)
	sb.mkdir("run/systemd/system")
	sb.mkdir("etc/systemd/system")
	sb.stub("ss", "echo 'State Recv-Q Send-Q Local Address:Port Peer Address:Port'; echo 'UNCONN 0 0 *:68 *:*'")
	script := mustInstaller(t, params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft))
	for i := 0; i < 2; i++ {
		if out, err := sb.run(script); err != nil {
			t.Fatalf("run %d: %v\n%s", i, err, out)
		}
	}
	for _, f := range []string{
		"etc/lucx/spray.nft", "etc/lucx/spray.sh", "etc/lucx/spray.conf",
		"etc/systemd/system/lucx-spray-load.service", "etc/systemd/system/lucx-spray.timer", "etc/systemd/system/lucx-rotate.timer",
	} {
		if !sb.exists(f) {
			t.Errorf("%s was not installed", f)
		}
	}
	calls := sb.calls()
	for _, want := range []string{"nft -c -f", "nft -f", "systemctl enable lucx-spray-load.service", "systemctl enable --now lucx-spray.timer", "systemctl enable --now lucx-rotate.timer"} {
		if !strings.Contains(calls, want) {
			t.Errorf("never ran %q:\n%s", want, calls)
		}
	}
	if sb.exists("etc/lucx/spray.nft.new") {
		t.Error("the staging file was left behind")
	}
	if out, err := sb.run(script, "--uninstall"); err != nil {
		t.Fatalf("uninstall: %v\n%s", err, out)
	}
	for _, f := range []string{"etc/lucx/spray.nft", "etc/lucx/spray.sh", "etc/lucx/spray.conf", "etc/systemd/system/lucx-spray.timer", "etc/systemd/system/lucx-spray-load.service"} {
		if sb.exists(f) {
			t.Errorf("%s survived the uninstall", f)
		}
	}
	if !strings.Contains(sb.calls(), "nft delete table inet lucx_spray") {
		t.Errorf("the table was not deleted:\n%s", sb.calls())
	}
}

func TestInstallerRefusesATakenPortAndTouchesNothing(t *testing.T) {
	for name, stubs := range map[string]func(*sandbox){
		"ss": func(sb *sandbox) { sb.stub("ss", "printf '"+strings.ReplaceAll(udpTaken, "\n", "\\n")+"'") },
		"netstat": func(sb *sandbox) {
			sb.stub("netstat", "printf 'Proto Recv-Q Send-Q Local Address Foreign Address State\\nudp 0 0 0.0.0.0:51821 0.0.0.0:*\\n'")
		},
	} {
		t.Run(name, func(t *testing.T) {
			sb := newSandbox(t)
			stubs(sb)
			out, err := sb.run(mustInstaller(t, params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft)))
			if err == nil {
				t.Fatalf("a taken port must fail:\n%s", out)
			}
			if !strings.Contains(out, "51821") || !strings.Contains(out, "in the panel") {
				t.Fatalf("the error must name the port and send the user to the panel:\n%s", out)
			}
			if sb.exists("etc/lucx") || strings.Contains(sb.calls(), "nft -f") {
				t.Fatalf("nothing may be changed:\n%s", sb.calls())
			}
		})
	}
}

func TestInstallerAcceptsAPortHeldByTheTunnelItself(t *testing.T) {
	sb := newSandbox(t)
	sb.stub("ss", "if [ \"$1\" = -lunp ]; then echo 'UNCONN 0 0 0.0.0.0:51821 0.0.0.0:* users:((\"amneziawg-go\",pid=7,fd=3))'; else echo 'UNCONN 0 0 0.0.0.0:51821 0.0.0.0:*'; fi")
	if out, err := sb.run(mustInstaller(t, params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft))); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// A kernel AWG socket shows no owner in ss: the installer must ask awg, or the usual order
// (tunnel first, rules second) would always fail.
func TestInstallerAcceptsAPortHeldByAKernelTunnel(t *testing.T) {
	sb := newSandbox(t)
	sb.stub("ss", "echo 'UNCONN 0 0 0.0.0.0:51821 0.0.0.0:*'")
	sb.stub("awg", "[ \"$*\" = 'show all listen-port' ] && printf 'awg0\\t51821\\n'")
	if out, err := sb.run(mustInstaller(t, params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft))); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestInstallerOnOpenWrtUsesUciAndCron(t *testing.T) {
	sb := newSandbox(t)
	sb.mkdir("etc")
	sb.mkdir("etc/init.d")
	if err := os.WriteFile(filepath.Join(sb.root, "etc/openwrt_release"), []byte("DISTRIB_ID='OpenWrt'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sb.stub("uci", "[ \"$1 $2\" = '-q get' ] && echo /etc/lucx/spray.nft; exit 0")
	sb.stub("netstat", "printf 'Proto Recv-Q Send-Q Local Address Foreign Address State\\nudp 0 0 0.0.0.0:68 0.0.0.0:*\\n'")
	out, err := sb.run(mustInstaller(t, params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft)))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, f := range []string{"etc/lucx/spray.nft", "etc/lucx/spray.sh", "etc/lucx/spray.conf", "etc/init.d/lucx-spray"} {
		if !sb.exists(f) {
			t.Errorf("%s was not installed", f)
		}
	}
	if sb.exists("etc/systemd/system/lucx-spray.timer") {
		t.Error("an OpenWrt host has no systemd units")
	}
	if !strings.Contains(sb.calls(), "uci commit firewall") {
		t.Errorf("uci was not run:\n%s", sb.calls())
	}
}

func TestInstallerWithoutSystemdFallsBackToCron(t *testing.T) {
	sb := newSandbox(t)
	sb.stub("crontab", "if [ \"$1\" = -l ]; then echo '0 3 * * * keep-me'; else cat > '"+filepath.Join(sb.t.TempDir(), "tab")+"'; fi")
	out, err := sb.run(mustInstaller(t, params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft)))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, f := range []string{"etc/lucx/spray.sh", "etc/lucx/spray.conf", "etc/lucx/spray.nft"} {
		if !sb.exists(f) {
			t.Errorf("%s was not installed", f)
		}
	}
	if sb.exists("etc/systemd/system/lucx-spray.timer") || strings.Contains(sb.calls(), "systemctl enable") {
		t.Errorf("no systemd here:\n%s", sb.calls())
	}
	// The stubbed nohup logs instead of running the loop, so no process outlives the test.
	if !strings.Contains(sb.calls(), "nohup "+filepath.Join(sb.root, "etc/lucx/spray.sh")+" rotate-loop") {
		t.Errorf("the rotate loop was not started:\n%s", sb.calls())
	}
	if !strings.Contains(sb.calls(), "pkill -f spray.sh rotate-loop") {
		t.Errorf("an old rotate loop was not stopped:\n%s", sb.calls())
	}
}

func fwInstall(t *testing.T, stubs func(*sandbox)) (*sandbox, string) {
	t.Helper()
	sb := newSandbox(t)
	stubs(sb)
	script := mustInstaller(t, params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft))
	if out, err := sb.run(script); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return sb, script
}

const replyArgs = "allow in proto udp from 2001:db8:1::1 port 51820 to any port 51821"

func TestInstallerOpensTheReplyPortInUfwAndClosesIt(t *testing.T) {
	sb, script := fwInstall(t, func(sb *sandbox) { sb.stub("ufw", "[ \"$1\" = status ] && echo 'Status: active'; exit 0") })
	if !strings.Contains(sb.calls(), "ufw "+replyArgs+" comment lucx-spray") {
		t.Fatalf("no ufw rule:\n%s", sb.calls())
	}
	if out, err := sb.run(script, "--uninstall"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(sb.calls(), "ufw delete "+replyArgs) {
		t.Fatalf("the ufw rule was not removed:\n%s", sb.calls())
	}
}

func TestInstallerSkipsAnInactiveUfw(t *testing.T) {
	sb, _ := fwInstall(t, func(sb *sandbox) { sb.stub("ufw", "[ \"$1\" = status ] && echo 'Status: inactive'; exit 0") })
	if strings.Contains(sb.calls(), "ufw allow") {
		t.Fatalf("ufw is off:\n%s", sb.calls())
	}
}

func TestInstallerOpensTheReplyPortInFirewalld(t *testing.T) {
	sb, script := fwInstall(t, func(sb *sandbox) { sb.stub("firewall-cmd", "exit 0") })
	rich := `--add-rich-rule=rule family="ipv6" source address="2001:db8:1::1" port port="51821" protocol="udp" accept`
	if !strings.Contains(sb.calls(), "--permanent "+rich) || !strings.Contains(sb.calls(), "firewall-cmd "+rich) {
		t.Fatalf("no firewalld rule:\n%s", sb.calls())
	}
	if out, err := sb.run(script, "--uninstall"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(sb.calls(), "--permanent --remove-rich-rule=rule family=\"ipv6\"") {
		t.Fatalf("the firewalld rule was not removed:\n%s", sb.calls())
	}
}

func TestInstallerFallsBackToIptablesAndRestoresItAtBoot(t *testing.T) {
	var tab string
	sb, script := fwInstall(t, func(sb *sandbox) {
		tab = filepath.Join(sb.t.TempDir(), "tab")
		sb.stub("iptables", "exit 0")
		sb.stub("ip6tables", "exit 0")
		sb.stub("crontab", "if [ \"$1\" = -l ]; then :; else cat > '"+tab+"'; fi")
	})
	b, _ := os.ReadFile(filepath.Join(sb.root, "etc/lucx/spray.conf"))
	if !strings.Contains(string(b), "FW='iptables'") {
		t.Fatalf("spray.conf = %q", b)
	}
	if !strings.Contains(sb.calls(), "ip6tables -w 5 -C INPUT -s 2001:db8:1::1 -p udp --sport 51820 --dport 51821 -m comment --comment lucx-spray-installer -j ACCEPT") {
		t.Fatalf("the iptables rule was not checked:\n%s", sb.calls())
	}
	cron, _ := os.ReadFile(tab)
	if !strings.Contains(string(cron), "@reboot /etc/lucx/spray.sh boot") {
		t.Fatalf("the rule is not restored at boot:\n%s", cron)
	}
	if out, err := sb.run(script, "--uninstall"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if sb.exists("etc/lucx") {
		t.Error("/etc/lucx survived the uninstall")
	}
	if !strings.Contains(sb.calls(), "ip6tables -w 5 -D INPUT -s 2001:db8:1::1") {
		t.Errorf("the iptables rule was not removed:\n%s", sb.calls())
	}
}

func TestInstallerTouchesNoFirewallWhenThereIsNone(t *testing.T) {
	sb, _ := fwInstall(t, func(*sandbox) {})
	for _, w := range []string{"ufw", "firewall-cmd", "iptables"} {
		if strings.Contains(sb.calls(), w) {
			t.Errorf("%s was called:\n%s", w, sb.calls())
		}
	}
}

func TestInstallerNeedsRootWithoutAFakeRoot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root")
	}
	sb := newSandbox(t)
	script := mustInstaller(t, params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft))
	f := filepath.Join(t.TempDir(), "i.sh")
	_ = os.WriteFile(f, []byte(script), 0o644)
	cmd := exec.Command("/bin/sh", f)
	cmd.Env = []string{"PATH=" + sb.bin}
	sb.stub("id", "echo 1000")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "root") {
		t.Fatalf("expected a root error, got %v\n%s", err, out)
	}
}

func TestRefreshKeepsTheURLOutOfTheArguments(t *testing.T) {
	sb := newSandbox(t)
	if out, err := sb.run(mustInstaller(t, params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft))); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	sb.stub("curl", "cat >> '"+sb.log+"'; exit 1")
	_, _ = sb.device("refresh")
	calls := sb.calls()
	if !strings.Contains(calls, `url = "https://example.com/sub/abc/spray.nft"`) {
		t.Fatalf("curl must read the URL from its stdin config:\n%s", calls)
	}
	for _, l := range strings.Split(calls, "\n") {
		if strings.HasPrefix(l, "curl ") && strings.Contains(l, "example.com") {
			t.Fatalf("the URL is in the curl arguments: %s", l)
		}
	}
}

func TestInstallerClientPoolModes(t *testing.T) {
	script, err := RenderInstaller(params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		args []string
		want string
	}{
		"off":     {args: []string{"--client-pool", "off"}, want: "POOLMODE='off'"},
		"fixed":   {args: []string{"--client-pool", "2001:db8:aa::/56"}, want: "POOLFIXED='2001:db8:aa::/56'"},
		"auto":    {args: []string{"--client-pool=auto"}, want: "POOLMODE='auto'"},
		"default": {want: "POOLMODE='off'"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sb := newSandbox(t)
			if out, err := sb.run(script, tc.args...); err != nil {
				t.Fatalf("installer failed: %v\n%s", err, out)
			}
			b, err := os.ReadFile(filepath.Join(sb.root, "etc/lucx/spray.conf"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), tc.want) {
				t.Fatalf("spray.conf = %q, want %q", b, tc.want)
			}
		})
	}
}

func TestPoolScriptAutodetectsOpenWrtPrefix(t *testing.T) {
	sb := newSandbox(t)
	sb.stub("ubus", `printf '%s' '{"ipv6-address":[{"address":"2001:db8:aa::2","mask":64}],"ipv6-prefix":[{"address":"2001:db8:aa:100::","mask":56}]}'`)
	out, err := sb.run(poolScript() + `
POOLMODE=auto
lucx_pool_detect
printf '%s|%s|%s\n' "$?" "$LUCX_POOLS" "$LUCX_MAIN"
`)
	if err != nil {
		t.Fatalf("pool script failed: %v\n%s", err, out)
	}
	line := strings.TrimSpace(out)
	parts := strings.Split(line, "|")
	if len(parts) != 3 || parts[0] != "0" {
		t.Fatalf("detect failed: %q", line)
	}
	if parts[1] != "2001:db8:aa:100::/56" {
		t.Fatalf("delegated prefix must be preferred, got %q", parts[1])
	}
	if parts[2] != "2001:db8:aa::2" {
		t.Fatalf("main address = %q", parts[2])
	}
}

func TestPoolScriptAutodetectsLinuxAddress(t *testing.T) {
	sb := newSandbox(t)
	sb.stub("ip", `case "$*" in
  "-6 route show default") echo "default via fe80::1 dev eth0 proto ra metric 1024" ;;
  "-6 route get 2606:4700:4700::1111") echo "2606:4700:4700::1111 from 2001:db8:bb::5 dev eth0 src 2001:db8:bb::5 uid 0" ;;
  "-6 addr show dev eth0 scope global") printf 'inet6 2001:db8:bb::5/64 scope global dynamic\ninet6 2001:db8:bb::9/128 scope global\n' ;;
esac`)
	out, err := sb.run(poolScript() + `
POOLMODE=auto
lucx_pool_detect
printf '%s|%s|%s\n' "$?" "$LUCX_POOLS" "$LUCX_MAIN"
`)
	if err != nil {
		t.Fatalf("pool script failed: %v\n%s", err, out)
	}
	parts := strings.Split(strings.TrimSpace(out), "|")
	if len(parts) != 3 || parts[0] != "0" || parts[1] != "2001:db8:bb::5/64" || parts[2] != "2001:db8:bb::5" {
		t.Fatalf("unexpected detection: %q", out)
	}
}

func TestPoolScriptFixedNeedsAMainAddress(t *testing.T) {
	sb := newSandbox(t)
	sb.stub("ip", "exit 1")
	out, err := sb.run(poolScript() + `
POOLMODE=fixed
POOLFIXED='2001:db8:cc::/56'
lucx_pool_detect
printf '%s|%s\n' "$?" "$LUCX_POOLS"
`)
	if err != nil {
		t.Fatalf("pool script failed: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(out); !strings.HasPrefix(got, "1|") {
		t.Fatalf("fixed mode without a local main address must not enable the pool, got %q", got)
	}
}
