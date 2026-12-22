package main

import (
	"maps"
	"strings"
	"testing"
)

const interiorBody = "bodyAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// keyFiles is a fake private key with its body on lines 3 and 4. Built here so no key-shaped
// literal sits in the source.
var keyFiles = map[string]string{
	"docs/span.txt": "before\n-----BEGIN " + "PRIVATE KEY-----\n" + interiorBody + "\nbodyBBBBBBBBBBBBBBBBBBBBBBBBBBBB\n-----END " + "PRIVATE KEY-----\nafter\n",
	"README.md":     "hello\n",
}

// TestKeyBodyIsNeverServed asks for lines inside a private key through the discovery window and the
// finding window.
func TestKeyBodyIsNeverServed(t *testing.T) {
	files := maps.Clone(subFiles)
	maps.Copy(files, keyFiles)
	repo, _ := mkrepo(t, files)
	full := prep(t, repo, "--coverage", "full")
	rc, out, e := do("prepare", repo, "--ref", "HEAD", "--tier", "T1", "--coverage", "declared")
	if rc != 0 {
		t.Fatalf("prepare: %d %s %s", rc, out, e)
	}
	crit := strings.TrimSpace(out)
	addSpan := func(e map[string]any) {
		e["coverage"] = append(e["coverage"].([]any), map[string]any{"path": "docs/span.txt", "state": "read", "reason": nil})
	}
	if rc, o, _ := do("submit", "--run", crit, "--pass", "A", subEnvelope(t, crit, "A", "a.json", addSpan)); rc != 0 {
		t.Fatalf("submit: %d %s", rc, o)
	}
	for _, lines := range []string{"3-3", "3-4", "4-4", "2-3"} {
		for name, args := range map[string][]string{
			"discovery": {"window", "--run", full, "--pass", "A", "--path", "docs/span.txt", "--lines", lines},
			"finding":   {"window", "--run", crit, "--finding", "A-0001", "--path", "docs/span.txt", "--lines", lines},
		} {
			rc, out, e := do(args...)
			if rc != 0 || strings.Contains(out, "body") {
				t.Errorf("%s %s: exit %d, served %s %s", name, lines, rc, out, e)
			}
		}
	}
}
