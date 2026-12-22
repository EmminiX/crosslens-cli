package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDiscoveryWindowServesTheSource holds that the discovery window prints the source it records:
// the same path, lines and digest in the output and in the coverage log.
func TestDiscoveryWindowServesTheSource(t *testing.T) {
	repo, _ := mkrepo(t, map[string]string{"README.md": "hello\n"})
	run := prep(t, repo, "--coverage", "full")
	rc, out, e := do("window", "--run", run, "--pass", "A", "--path", "README.md", "--lines", "1-1")
	if rc != 0 {
		t.Fatalf("window: %d %s %s", rc, out, e)
	}
	sum := sha256.Sum256([]byte("hello\n"))
	m := jsonOf(t, out)
	if m["path"] != "README.md" || m["text"] != "hello\n" || m["sha256"] != hex.EncodeToString(sum[:]) ||
		m["start_line"] != 1.0 || m["end_line"] != 1.0 || m["total_lines"] != 1.0 || m["observation"] != "discovery window" {
		t.Fatalf("the window served %s", out)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, coverageFile("A")))
	if err != nil || !strings.Contains(string(b), hex.EncodeToString(sum[:])) || !strings.Contains(string(b), "README.md") {
		t.Fatalf("the coverage log does not hold what was served: %v %s", err, b)
	}
}
