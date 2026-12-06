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
