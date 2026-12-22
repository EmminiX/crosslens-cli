package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// quickStart returns the commands of the review block under "## Quick start" in README.md.
func quickStart(t *testing.T, readme string) []string {
	t.Helper()
	text, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(text), "\n## Quick start\n")
	if !ok {
		t.Fatal("README.md has no Quick start section")
	}
	_, review, ok := strings.Cut(after, "\n### Review a repository\n")
	if !ok {
		t.Fatal("the Quick start has no repository review section")
	}
	_, block, ok := strings.Cut(review, "\n```sh\n")
	if !ok {
		t.Fatal("the Quick start section has no sh block")
	}
	block, _, ok = strings.Cut(block, "\n```")
	if !ok {
		t.Fatal("the sh block of the Quick start is not closed")
	}
	var cmds []string
	for _, l := range strings.Split(block, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			cmds = append(cmds, l)
		}
	}
	return cmds
}

func TestCommandSummaryListsRequiredFlags(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "- `install --harness <name>`") {
		t.Fatal("the install command summary must show its required --harness flag")
	}
}

func build(t *testing.T, root, out, pkg string) {
	t.Helper()
	if b, err := exec.Command("go", "build", "-C", root, "-o", out, pkg).CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, b)
	}
}

// TestQuickStart runs the README's no-harness commands against the planted repository.
// An example pass stands in for the reader writing the pass envelope.
func TestQuickStart(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmds := quickStart(t, filepath.Join(root, "README.md"))
	if len(cmds) < 6 {
		t.Fatalf("the quick start has %d commands, want the whole flow", len(cmds))
	}
	for _, c := range cmds {
		if regexp.MustCompile(`<[a-z-]+>`).MatchString(c) {
			t.Errorf("a placeholder in angle brackets: %s", c)
		}
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "bin")
	os.Mkdir(bin, 0o755)
	build(t, root, filepath.Join(bin, "crosslens"), "./cmd/crosslens")
	build(t, root, filepath.Join(tmp, "mkfixture"), "./tools/mkfixture")
	repo := filepath.Join(tmp, "repo")
	mk := exec.Command(filepath.Join(tmp, "mkfixture"), repo)
	mk.Dir = root
	if b, err := mk.CombinedOutput(); err != nil {
		t.Fatalf("mkfixture: %v\n%s", err, b)
	}
	work := filepath.Join(tmp, "work") // where the quick start's mktemp lands, outside the repository
	os.Mkdir(work, 0o755)
	// mktemp shim that respects TMPDIR (macOS BSD mktemp ignores TMPDIR)
	// Use /usr/bin/mktemp to avoid recursion
	mktempShim := `#!/bin/sh
case "$1" in
-d)
  d=$(/usr/bin/mktemp -d "${TMPDIR:-/tmp}/XXXXXX")
  echo "$d"
  ;;
-d=*)
  d=$(/usr/bin/mktemp -d "${TMPDIR:-/tmp}/XXXXXX")
  echo "$d"
  ;;
*)
  /usr/bin/mktemp "${TMPDIR:-/tmp}/XXXXXX"
  ;;
esac
`
	os.WriteFile(filepath.Join(bin, "mktemp"), []byte(mktempShim), 0o755)
	script := "set -euo pipefail\nPATH=" + bin + ":/usr/bin:/bin\n"
	for _, c := range cmds {
		script += c + "\n"
		if strings.HasPrefix(c, "RUN=") { // provide the example envelope for this run
			script += `sed "s/run-placeholder/$RUN/" ` + filepath.Join(root, "fixtures", "submissions", "good-a.json") + ` > "$PASS_A"` + "\n"
		}
	}
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(),
		"PATH="+bin+":/usr/bin:/bin",
		"HOME="+filepath.Join(tmp, "home"), "CLAUDE_CONFIG_DIR=",
		"CROSSLENS_STATE_DIR="+filepath.Join(tmp, "state"), "TMPDIR="+work,
		"REPO="+repo)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the quick start failed: %v\n%s", err, out)
	}
	last := cmds[len(cmds)-1]
	if !strings.HasPrefix(last, "crosslens report ") {
		t.Fatalf("the quick start must end with a report, it ends with: %s", last)
	}
	rep, _ := filepath.Glob(filepath.Join(work, "*", "report.md"))
	if len(rep) != 1 {
		t.Fatalf("want one report.md, found %v\n%s", rep, out)
	}
	if b, _ := os.ReadFile(rep[0]); !strings.Contains(string(b), "A-0001") {
		t.Fatalf("the rendered report names no finding:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(tmp, "home", ".claude")); !os.IsNotExist(err) {
		t.Fatalf("the manual quick start touched a harness directory: %v", err)
	}
}
