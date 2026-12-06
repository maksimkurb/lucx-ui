// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// host prepares the sandbox as one kind of device: OpenWrt, a systemd host or a host with cron only.
func (sb *sandbox) host(kind string) {
	sb.mkdir("etc/init.d")
	switch kind {
	case "openwrt":
		sb.write("etc/openwrt_release", "DISTRIB_ID='OpenWrt'\n")
		sb.stub("uci", "[ \"$1 $2\" = '-q get' ] && echo /etc/lucx/spray.nft; exit 0")
	case "systemd":
		sb.mkdir("run/systemd/system")
		sb.mkdir("etc/systemd/system")
	}
}

func (sb *sandbox) write(rel, content string) {
	sb.mkdir(filepath.Dir(rel))
	if err := os.WriteFile(filepath.Join(sb.root, rel), []byte(content), 0o755); err != nil {
		sb.t.Fatal(err)
	}
}

func (sb *sandbox) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(sb.root, rel))
	if err != nil {
		sb.t.Fatal(err)
	}
	return string(b)
}

// crontab makes crontab keep its table in a file outside the fake root and returns that file.
func (sb *sandbox) crontab(initial string) string {
	tab := filepath.Join(filepath.Dir(sb.root), "crontab")
	if err := os.WriteFile(tab, []byte(initial), 0o644); err != nil {
		sb.t.Fatal(err)
	}
	sb.stub("crontab", "if [ \"$1\" = -l ]; then cat '"+tab+"'; else cat > '"+tab+"'; fi")
	return tab
}

// serve makes curl answer every rules download with content.
func (sb *sandbox) serve(content string) {
	served := filepath.Join(filepath.Dir(sb.root), "served.nft")
	if err := os.WriteFile(served, []byte(content), 0o644); err != nil {
		sb.t.Fatal(err)
	}
	sb.stub("curl", "cat >> '"+sb.log+"'\nout=''\nwhile [ $# -gt 0 ]; do [ \"$1\" = -o ] && out=$2; shift; done\n[ -n \"$out\" ] && cat '"+served+"' > \"$out\"\nexit 0")
}

type fileState struct {
	sum   string
	mtime time.Time
}

// snapshot records the content and mtime of every file under the fake /etc.
func (sb *sandbox) snapshot() map[string]fileState {
	m := map[string]fileState{}
	_ = filepath.WalkDir(filepath.Join(sb.root, "etc"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := os.ReadFile(path)
		info, _ := d.Info()
		rel, _ := filepath.Rel(sb.root, path)
		m[rel] = fileState{sum: fmt.Sprintf("%x", sha256.Sum256(b)), mtime: info.ModTime()}
		return nil
	})
	return m
}

// age moves the mtime of every file under the fake /etc into the past, so a rewrite shows.
func (sb *sandbox) age() {
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for rel := range sb.snapshot() {
		if err := os.Chtimes(filepath.Join(sb.root, rel), old, old); err != nil {
			sb.t.Fatal(err)
		}
	}
}

func changedFiles(before, after map[string]fileState) []string {
	var out []string
	for k, v := range after {
		if w, ok := before[k]; !ok || w != v {
			out = append(out, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			out = append(out, k+" (removed)")
		}
	}
	sort.Strings(out)
	return out
}

func (sb *sandbox) mustRun(script string, args ...string) {
	sb.t.Helper()
	if out, err := sb.run(script, args...); err != nil {
		sb.t.Fatalf("%v %v\n%s\ncalls:\n%s", args, err, out, sb.calls())
	}
}

func (sb *sandbox) mustDevice(args ...string) string {
	sb.t.Helper()
	out, err := sb.device(args...)
	if err != nil {
		sb.t.Fatalf("spray.sh %v: %v\n%s\ncalls:\n%s", args, err, out, sb.calls())
	}
	return out
}

func lucxUnits(sb *sandbox) []string {
	m, _ := filepath.Glob(filepath.Join(sb.root, "etc/systemd/system/lucx-*"))
	return m
}

// callers are the commands cron, procd and systemd run: each must be spray.sh with a real subcommand.
var callerRe = regexp.MustCompile(`/etc/lucx/[^ '"]+`)

func checkCallers(t *testing.T, where, text string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "lucx") || strings.HasPrefix(strings.TrimSpace(line), "#") || strings.HasPrefix(line, "Description=") {
			continue
		}
		for _, m := range callerRe.FindAllStringIndex(line, -1) {
			path := line[m[0]:m[1]]
			if path == "/etc/lucx/spray.nft" {
				continue
			}
			if path != ScriptPath {
				t.Errorf("%s calls %s, not %s: %q", where, path, ScriptPath, line)
				continue
			}
			sub := strings.Fields(line[m[1]:])
			if len(sub) == 0 {
				t.Errorf("%s runs spray.sh without a subcommand: %q", where, line)
				continue
			}
			switch sub[0] {
			case "boot", "refresh", "rotate", "rotate-loop":
			default:
				t.Errorf("%s runs spray.sh %s, which is not a caller subcommand: %q", where, sub[0], line)
			}
		}
	}
}

func TestSprayScriptLifecycleLeavesNothingBehind(t *testing.T) {
	p := params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft)
	script := mustInstaller(t, p)
	for _, kind := range []string{"openwrt", "systemd", "cron"} {
		t.Run(kind, func(t *testing.T) {
			sb := newSandbox(t)
			sb.host(kind)
			tab := sb.crontab("0 3 * * * keep-me\n")
			sb.stub("nft", fakeNft(p, nftSamples["1.0 one line"]))
			sb.mustRun(script)
			sb.serve(sb.read("etc/lucx/spray.nft") + "# next epoch\n")
			sb.mustDevice("refresh")
			if !strings.HasSuffix(sb.read("etc/lucx/spray.nft"), "# next epoch\n") {
				t.Fatal("refresh did not keep the new rules for the next boot")
			}
			sb.mustDevice("rotate")
			if !strings.Contains(sb.calls(), "nft -f -") {
				t.Fatalf("rotate did not load the slot:\n%s", sb.calls())
			}
			cron, _ := os.ReadFile(tab)
			checkCallers(t, "crontab", string(cron))
			if kind == "openwrt" {
				checkCallers(t, "init.d", sb.read("etc/init.d/lucx-spray"))
			}
			for _, u := range lucxUnits(sb) {
				b, _ := os.ReadFile(u)
				checkCallers(t, filepath.Base(u), string(b))
			}
			sb.mustRun(script, "uninstall")
			if sb.exists("etc/lucx") {
				t.Error("/etc/lucx survived the uninstall")
			}
			if sb.exists("etc/init.d/lucx-spray") {
				t.Error("the procd service survived the uninstall")
			}
			if u := lucxUnits(sb); len(u) > 0 {
				t.Errorf("systemd units survived the uninstall: %v", u)
			}
			cron, _ = os.ReadFile(tab)
			if strings.Contains(string(cron), "lucx") || !strings.Contains(string(cron), "keep-me") {
				t.Errorf("crontab after uninstall:\n%s", cron)
			}
			if !strings.Contains(sb.calls(), "nft delete table inet lucx_spray") {
				t.Errorf("the table was not deleted:\n%s", sb.calls())
			}
			if kind == "openwrt" && !strings.Contains(sb.calls(), "uci -q delete firewall.lucx_spray_inc") {
				t.Errorf("the fw4 include was not removed:\n%s", sb.calls())
			}
		})
	}
}

// oldLayout is what the installers before the single script left on a device.
func oldLayout(sb *sandbox, kind string) {
	for _, f := range []string{"uci.sh", "refresh.sh", "pool.sh", "rotate.sh", "rotate-loop.sh", "fw.sh"} {
		sb.write("etc/lucx/"+f, "#!/bin/sh\nexit 0\n")
	}
	sb.write("etc/lucx/spray.port", "51821\n")
	sb.write("etc/lucx/spray.pool", "LUCX_POOLMODE='off'\nLUCX_POOLFIXED=''\n")
	sb.write("etc/lucx/spray.fw", "iptables\n")
	sb.write("etc/lucx/spray.nft", "# old rules\n")
	sb.write("etc/init.d/lucx-spray", "#!/bin/sh /etc/rc.common\nstart_service() { procd_set_param command /bin/sh -c '/etc/lucx/rotate.sh; while sleep 30; do /etc/lucx/rotate.sh; done'; }\n")
	if kind == "systemd" {
		sb.write("etc/systemd/system/lucx-spray-load.service", "[Service]\nExecStart=/bin/sh -c 'exec nft -f /etc/lucx/spray.nft'\nExecStartPost=-/etc/lucx/fw.sh\n")
		sb.write("etc/systemd/system/lucx-spray.service", "[Service]\nExecStart=/etc/lucx/refresh.sh\n")
		sb.write("etc/systemd/system/lucx-spray.timer", "[Timer]\nOnUnitActiveSec=10min\n")
		sb.write("etc/systemd/system/lucx-rotate.service", "[Service]\nExecStart=/etc/lucx/rotate.sh\n")
		sb.write("etc/systemd/system/lucx-rotate.timer", "[Timer]\nOnUnitActiveSec=30s\n")
	}
}

const oldCron = "0 3 * * * keep-me\n" +
	"*/10 * * * * /etc/lucx/refresh.sh # lucx-spray\n" +
	"@reboot nft -f /etc/lucx/spray.nft # lucx-spray\n" +
	"@reboot /etc/lucx/fw.sh # lucx-spray\n" +
	"@reboot nohup /etc/lucx/rotate-loop.sh >/dev/null 2>&1 # lucx-spray\n"

func TestInstallMigratesTheOldLayout(t *testing.T) {
	for _, kind := range []string{"openwrt", "systemd", "cron"} {
		t.Run(kind, func(t *testing.T) {
			p := params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft)
			if kind == "systemd" {
				// No fetch URL: the old refresh units must go, the rotate units must be rewritten.
				p.FetchURL = ""
			}
			sb := newSandbox(t)
			sb.host(kind)
			oldLayout(sb, kind)
			tab := sb.crontab(oldCron)
			// The client listen port is held by the tunnel; the old spray.port remembers it.
			sb.stub("ss", "echo 'UNCONN 0 0 0.0.0.0:51821 0.0.0.0:*'")
			sb.mustRun(mustInstaller(t, p))

			entries, err := os.ReadDir(filepath.Join(sb.root, "etc/lucx"))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if strings.Join(names, " ") != "spray.conf spray.nft spray.sh" {
				t.Fatalf("/etc/lucx holds %v, want only spray.conf spray.nft spray.sh", names)
			}
			if strings.Contains(sb.read("etc/lucx/spray.nft"), "# old rules") {
				t.Error("the old rules were kept")
			}
			cron, _ := os.ReadFile(tab)
			if !strings.Contains(string(cron), "keep-me") {
				t.Errorf("a foreign cron line was dropped:\n%s", cron)
			}
			checkCallers(t, "crontab", string(cron))
			if strings.Count(string(cron), "lucx-spray") != map[string]int{"openwrt": 1, "systemd": 0, "cron": 3}[kind] {
				t.Errorf("crontab:\n%s", cron)
			}
			if !strings.Contains(sb.calls(), "pkill -f lucx/rotate-loop.sh") {
				t.Errorf("the old rotate loop was not stopped:\n%s", sb.calls())
			}
			switch kind {
			case "openwrt":
				init := sb.read("etc/init.d/lucx-spray")
				if !strings.Contains(init, "procd_set_param command /etc/lucx/spray.sh rotate-loop") {
					t.Errorf("init.d:\n%s", init)
				}
				checkCallers(t, "init.d", init)
				if !strings.Contains(sb.calls(), "uci set firewall.lucx_spray_inc.path=/etc/lucx/spray.nft") {
					t.Errorf("the fw4 include does not point at spray.nft:\n%s", sb.calls())
				}
			case "systemd":
				if sb.exists("etc/init.d/lucx-spray") {
					t.Error("a stray init.d service was left")
				}
				var got []string
				for _, u := range lucxUnits(sb) {
					got = append(got, filepath.Base(u))
					b, _ := os.ReadFile(u)
					checkCallers(t, filepath.Base(u), string(b))
				}
				if strings.Join(got, " ") != "lucx-rotate.service lucx-rotate.timer lucx-spray-load.service" {
					t.Errorf("units: %v", got)
				}
				if !strings.Contains(sb.calls(), "systemctl disable --now lucx-spray.timer") {
					t.Errorf("the old refresh timer was not stopped:\n%s", sb.calls())
				}
			case "cron":
				if sb.exists("etc/init.d/lucx-spray") {
					t.Error("a stray init.d service was left")
				}
			}
		})
	}
}

func TestRefreshWritesUnderEtcOnlyWhenTheRulesChange(t *testing.T) {
	p := params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft)
	sb := newSandbox(t)
	sb.host("openwrt")
	sb.crontab("")
	sb.stub("nft", fakeNft(p, nftSamples["1.0 one line"]))
	sb.mustRun(mustInstaller(t, p))
	rules := sb.read("etc/lucx/spray.nft")
	sb.serve(rules)
	sb.age()
	before := sb.snapshot()
	for _, sub := range [][]string{{"refresh"}, {"rotate"}, {"status"}, {"diag"}, {"boot"}, {"fw-open"}, {"--help"}} {
		sb.mustDevice(sub...)
		if c := changedFiles(before, sb.snapshot()); len(c) > 0 {
			t.Fatalf("spray.sh %v wrote under /etc: %v", sub, c)
		}
	}
	if !strings.Contains(sb.calls(), "nft -f "+sb.tmp+"/") {
		t.Errorf("refresh must load the download from the temporary directory:\n%s", sb.calls())
	}
	if left, _ := os.ReadDir(sb.tmp); len(left) > 0 {
		t.Errorf("refresh left %v in the temporary directory", left)
	}

	sb.serve(rules + "# next epoch\n")
	sb.mustDevice("refresh")
	if c := changedFiles(before, sb.snapshot()); strings.Join(c, " ") != "etc/lucx/spray.nft" {
		t.Fatalf("changed rules must rewrite spray.nft and nothing else, changed: %v", c)
	}
	if sb.read("etc/lucx/spray.nft") != rules+"# next epoch\n" {
		t.Fatal("spray.nft does not hold the new rules")
	}
}

func TestReinstallIsIdempotent(t *testing.T) {
	for _, kind := range []string{"openwrt", "systemd", "cron"} {
		t.Run(kind, func(t *testing.T) {
			sb := newSandbox(t)
			sb.host(kind)
			tab := sb.crontab("0 3 * * * keep-me\n")
			script := mustInstaller(t, params(addrpool.LaneCanonical, addrpool.PickInterval, FormatNft))
			sb.mustRun(script)
			first, _ := os.ReadFile(tab)
			sb.age()
			before := sb.snapshot()
			sb.mustRun(script)
			if c := changedFiles(before, sb.snapshot()); len(c) > 0 {
				t.Errorf("a second install rewrote %v", c)
			}
			cron, _ := os.ReadFile(tab)
			if string(cron) != string(first) {
				t.Errorf("crontab changed on a second install:\n%s\nwas:\n%s", cron, first)
			}
			calls := sb.calls()
			if n := strings.Count(calls, "uci set firewall.lucx_spray_inc=include"); n != strings.Count(calls, "uci -q delete firewall.lucx_spray_inc") {
				t.Errorf("the include section is added without deleting the old one first:\n%s", calls)
			}
			if n := strings.Count(calls, "uci set firewall.lucx_spray=rule"); n != strings.Count(calls, "uci -q delete firewall.lucx_spray\n") {
				t.Errorf("the rule section is added without deleting the old one first:\n%s", calls)
			}
		})
	}
}

func TestSprayScriptHelpAndUnknownSubcommand(t *testing.T) {
	sb := newSandbox(t)
	script := mustInstaller(t, params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft))
	for _, arg := range []string{"--help", "help", "-h"} {
		out, err := sb.run(script, arg)
		if err != nil || !strings.Contains(out, "rotate-loop") || !strings.Contains(out, "uninstall") {
			t.Fatalf("%s: %v\n%s", arg, err, out)
		}
	}
	if out, err := sb.run(script, "frobnicate"); err == nil || !strings.Contains(out, "unknown") {
		t.Fatalf("an unknown subcommand must fail: %v\n%s", err, out)
	}
	if sb.exists("etc/lucx") {
		t.Fatal("help must not install anything")
	}
}

// curl ... | sh: the shell reads the installer from a pipe, and the installed copy must still be the whole script.
func TestPipedInstallerInstallsTheWholeScript(t *testing.T) {
	p := params(addrpool.LaneSpray, addrpool.PickPacket, FormatNft)
	sb := newSandbox(t)
	cmd := exec.Command("/bin/sh", "-s", "--", "--client-pool", "off")
	cmd.Env = []string{"PATH=" + sb.bin, "LUCX_ROOT=" + sb.root, "TMPDIR=" + sb.tmp}
	cmd.Stdin = strings.NewReader(mustInstaller(t, p))
	ownGroup(cmd)
	out, err := cmd.CombinedOutput()
	settle(cmd)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want, err := RenderScript(p)
	if err != nil {
		t.Fatal(err)
	}
	if sb.read("etc/lucx/spray.sh") != want {
		t.Fatal("the installed spray.sh is not the device script")
	}
	if info, err := os.Stat(filepath.Join(sb.root, "etc/lucx/spray.sh")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("spray.sh carries the subscription URL and must be 0700: %v %v", info.Mode(), err)
	}
	if info, err := os.Stat(filepath.Join(sb.root, "etc/lucx/spray.conf")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("spray.conf carries the subscription URL and must be 0600: %v %v", info.Mode(), err)
	}
	if left, _ := os.ReadDir(sb.tmp); len(left) > 0 {
		t.Errorf("the installer left %v in the temporary directory", left)
	}
}

// The panel bundle ships the same device script as the installer.
func TestBundleShipsTheDeviceScript(t *testing.T) {
	for _, f := range []Format{FormatOpenWrt, FormatNft} {
		p := params(addrpool.LaneCanonical, addrpool.PickInterval, f)
		b, err := Render(p)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := RenderScript(p)
		var got string
		for _, file := range b.Files {
			if file.Path == ScriptPath {
				got = file.Content
			}
		}
		if got != want {
			t.Errorf("%s: the bundle spray.sh differs from the device script", f)
		}
	}
}
