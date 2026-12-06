// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// shellFunc cuts one shell function out of the device script.
func shellFunc(t *testing.T, script, name string) string {
	t.Helper()
	i := strings.Index(script, "\n"+name+"() {\n")
	if i < 0 {
		t.Fatalf("no %s in the script", name)
	}
	rest := script[i+1:]
	j := strings.Index(rest, "\n}\n")
	if j < 0 {
		t.Fatalf("%s is not closed", name)
	}
	return rest[:j+3]
}

func TestRangedIntervalWaitsInsideTheRange(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	p := params(addrpool.LaneCanonical, addrpool.PickInterval, FormatOpenWrt)
	p.IntervalSec, p.IntervalMaxSec = 40, 90
	s, err := RenderScript(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "INTERVAL='40'\n") || !strings.Contains(s, "INTERVALMAX='90'\n") {
		t.Fatal("the script must carry the interval range")
	}
	prog := shellFunc(t, s, "rotate_wait") + "INTERVAL=40 INTERVALMAX=90\ni=0; while [ $i -lt 200 ]; do rotate_wait; i=$((i+1)); done\n"
	out, err := exec.Command("sh", "-c", prog).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	seen := map[int]bool{}
	for _, f := range strings.Fields(string(out)) {
		n, err := strconv.Atoi(f)
		if err != nil || n < 40 || n > 90 {
			t.Fatalf("wait %q is outside 40..90", f)
		}
		seen[n] = true
	}
	if len(seen) < 10 {
		t.Fatalf("the waits must vary, got %d distinct values", len(seen))
	}
	fixed, err := exec.Command("sh", "-c", shellFunc(t, s, "rotate_wait")+"INTERVAL=40 INTERVALMAX=0\nrotate_wait\n").Output()
	if err != nil || strings.TrimSpace(string(fixed)) != "40" {
		t.Fatalf("a fixed interval waits INTERVAL: %q %v", fixed, err)
	}

	// A fixed interval keeps INTERVALMAX at 0.
	p.IntervalMaxSec = 0
	if s, _ := RenderScript(p); !strings.Contains(s, "INTERVALMAX='0'\n") {
		t.Fatal("a fixed interval has INTERVALMAX 0")
	}
}
