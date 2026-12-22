package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A submit after a discovery window used to cat-file every selected file twice:
// once to validate the coverage log, and again to count lines.
func TestSubmitReadsSelectedFilesOnce(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo, "--coverage", "full")
	if rc, out, err := do("window", "--run", run, "--pass", "A", "--path", "README.md", "--lines", "1-1"); rc != 0 {
		t.Fatalf("window: %d %s %s", rc, out, err)
	}
	filesOnce = struct {
		rev    int
		digest string
		files  map[string][]byte
	}{}

	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	count := filepath.Join(bin, "count")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + count + "\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	f := subEnvelope(t, run, "A", "a.json", nil)
	if rc, out, errs := do("submit", "--run", run, "--pass", "A", f); rc != 0 {
		t.Fatalf("submit: %d %s %s", rc, out, errs)
	}
	b, err := os.ReadFile(count)
	if err != nil {
		t.Fatal(err)
	}
	n := strings.Count(string(b), "cat-file")
	if n != 2*len(subInv) {
		t.Fatalf("cat-file %d times, want %d", n, 2*len(subInv))
	}
}
