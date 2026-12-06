package spraysnippet

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// nft rejects "saddr set" without its protocol keyword; a golden once recorded the broken text and hid it.
func TestGoldensQualifyAddressRewrites(t *testing.T) {
	files, err := filepath.Glob("testdata/*.golden")
	if err != nil || len(files) == 0 {
		t.Fatalf("no goldens: %v", err)
	}
	re := regexp.MustCompile(`\b(saddr|daddr) set\b`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			for _, m := range re.FindAllStringIndex(line, -1) {
				before := line[:m[0]]
				if !strings.HasSuffix(before, "ip ") && !strings.HasSuffix(before, "ip6 ") {
					t.Errorf("%s:%d: unqualified %q in %s", f, n+1, line[m[0]:m[1]], strings.TrimSpace(line))
				}
			}
		}
	}
}

// A router with flash storage must not be written to on every refetch: the download stays in /tmp.
func TestRefreshScriptDownloadsToRAM(t *testing.T) {
	s := refreshScript(Params{FetchURL: "https://d.example.com/sub/abc/spray.nft?format=nft&lane=1"})
	if !strings.Contains(s, "tmp=/tmp/") {
		t.Fatalf("the download must go to /tmp:\n%s", s)
	}
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "/etc/lucx/") && (strings.Contains(line, "mv ") || strings.Contains(line, "cp ")) {
			if !strings.Contains(s, "md5sum") {
				t.Fatalf("a write to /etc/lucx must be guarded by a comparison: %s", line)
			}
		}
	}
	if strings.Contains(s, "tmp=/etc") {
		t.Fatalf("no download to flash:\n%s", s)
	}
}
