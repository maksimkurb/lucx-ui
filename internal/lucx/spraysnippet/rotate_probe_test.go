// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// TestRotateSkipsDeadAddresses runs rotate_run against a fake nft and ping: an address that does
// not answer is skipped, and when none of the candidates answers a live current address is kept.
func TestRotateSkipsDeadAddresses(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	p := params(addrpool.LaneCanonical, addrpool.PickInterval, FormatOpenWrt)
	p.IntervalSec, p.IntervalMaxSec = 40, 90
	s, err := RenderScript(p)
	if err != nil {
		t.Fatal(err)
	}
	fake := `nft() {
	if [ "$1" = "-f" ]; then cat > "$T/applied"; return; fi
	m=$6; k=$(echo "$7" | tr -d '{} ')
	case "$m:$k" in
	rot_n:0) v=5 ;; rot_n:1) v=1 ;; rot_p:*) v=51000 ;;
	rot_a:*) v=2001:db8::a$k ;; dst_addrs:0) v=2001:db8::cur ;; *) return 1 ;;
	esac
	printf 'table inet t {\n\tmap %s {\n\t\telements = { %s : %s }\n\t}\n}\n' "$m" "$k" "$v"
}
ping() {
	for x; do last=$x; done
	echo "$last" >> "$T/pinged"
	case " $DEAD " in *" $last "*) return 1 ;; esac
}
`
	run := func(dead, prevSlot string) (applied, slot string) {
		dir := t.TempDir()
		if prevSlot != "" {
			if err := os.WriteFile(filepath.Join(dir, "lucx-spray.slot"), []byte(prevSlot), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		prog := fake + shellFunc(t, s, "rotate_run") + "INTERVAL=40 INTERVALMAX=90 rotate_run; wait\n"
		cmd := exec.Command("sh", "-c", prog)
		cmd.Env = append(os.Environ(), "T="+dir, "TMPD="+dir, "DEAD="+dead)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		a, _ := os.ReadFile(filepath.Join(dir, "applied"))
		sl, _ := os.ReadFile(filepath.Join(dir, "lucx-spray.slot"))
		return string(a), strings.TrimSpace(string(sl))
	}

	// Slot 1 follows 0: a1 answers.
	if a, sl := run("", "0"); !strings.Contains(a, "{ 0 : 2001:db8::a1 }") || sl != "1" {
		t.Fatalf("live candidate: %q slot %q", a, sl)
	}
	// a1 and a2 are dead: a3 is taken and the slot moves past them.
	if a, sl := run("2001:db8::a1 2001:db8::a2", "0"); !strings.Contains(a, "{ 0 : 2001:db8::a3 }") || sl != "3" {
		t.Fatalf("dead candidates: %q slot %q", a, sl)
	}
	// Every candidate is dead: the current address answers and stays.
	all := "2001:db8::a0 2001:db8::a1 2001:db8::a2 2001:db8::a3 2001:db8::a4"
	if a, _ := run(all, "0"); !strings.Contains(a, "{ 0 : 2001:db8::cur }") {
		t.Fatalf("all dead, live current: %q", a)
	}
	// Nothing answers (a server that drops ICMP): the time slot pick, as without probing.
	if a, _ := run(all+" 2001:db8::cur", "0"); !strings.Contains(a, "{ 0 : 2001:db8::a1 }") {
		t.Fatalf("no ICMP: %q", a)
	}
}

// TestReinstallKeepsClientPoolMode: an install without --client-pool keeps the mode of the earlier
// install instead of the default the panel rendered.
func TestReinstallKeepsClientPoolMode(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	p := params(addrpool.LaneSpray, addrpool.PickPacket, FormatOpenWrt)
	s, err := RenderScript(p)
	if err != nil {
		t.Fatal(err)
	}
	run := func(conf, arg string) string {
		dir := t.TempDir()
		c := filepath.Join(dir, "spray.conf")
		if conf != "" {
			if err := os.WriteFile(c, []byte(conf), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		prog := shellFunc(t, s, "pool_keep") + "CONF=" + c + " POOLMODE=off POOLFIXED='' POOLARG='" + arg + "'\npool_keep\necho \"$POOLMODE $POOLFIXED\"\n"
		out, err := exec.Command("sh", "-c", prog).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run("POOLMODE='auto'\nPOOLFIXED=''\n", ""); got != "auto" {
		t.Fatalf("auto is kept: %q", got)
	}
	if got := run("POOLMODE='fixed'\nPOOLFIXED='2001:db8::/64'\n", ""); got != "fixed 2001:db8::/64" {
		t.Fatalf("a fixed list is kept: %q", got)
	}
	if got := run("POOLMODE='auto'\n", "off"); got != "off" {
		t.Fatalf("an explicit flag wins: %q", got)
	}
	if got := run("", ""); got != "off" {
		t.Fatalf("a first install takes the rendered default: %q", got)
	}
}
