package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// do runs the command line in process and returns the exit code and both streams.
func do(args ...string) (int, string, string) {
	var o, e bytes.Buffer
	rc := run(args, &o, &e)
	return rc, o.String(), e.String()
}

// TestExitCodeTable holds the table in the binary to the one in spec 7.2, through the data file the
// M0 gate already pins to the spec text, and runs the usage cases that file lists.
func TestExitCodeTable(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "run", "testdata", "exit-codes.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Codes []struct {
			Code          int
			Name, Meaning string
		}
		UsageCases []struct {
			Command  string
			Args     []string
			ExitCode int `json:"exit_code"`
		} `json:"usage_cases"`
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if len(exitTable) != len(want.Codes) {
		t.Fatalf("the binary has %d exit codes, spec 7.2 has %d", len(exitTable), len(want.Codes))
	}
	for i, w := range want.Codes {
		if g := exitTable[i]; g.code != w.Code || g.name != w.Name || g.meaning != w.Meaning {
			t.Errorf("code %d: binary %d %q %q, spec %d %q %q", i, g.code, g.name, g.meaning, w.Code, w.Name, w.Meaning)
		}
	}
	for _, c := range want.UsageCases {
		if c.Command == "run" {
			// ponytail: needs a prepared run to know it has no budget; the runner milestone owns it.
			t.Logf("skipped %s %v: needs run state", c.Command, c.Args)
			continue
		}
		if rc, _, _ := do(append([]string{c.Command}, c.Args...)...); rc != c.ExitCode {
			t.Errorf("%s %v: exit %d, want %d", c.Command, c.Args, rc, c.ExitCode)
		}
	}
}

// TestVersion: one line, the program name and a semantic version, and nothing else.
func TestVersion(t *testing.T) {
	rc, out, errs := do("version")
	if rc != 0 || errs != "" {
		t.Fatalf("version: exit %d, stderr %q", rc, errs)
	}
	if !regexp.MustCompile(`^crosslens \d+\.\d+\.\d+(-[0-9A-Za-z.]+)?\n$`).MatchString(out) {
		t.Errorf("version printed %q", out)
	}
	if rc, out, _ := do("version", "extra"); rc != exitUsage || out != "" {
		t.Errorf("version with an argument: exit %d, stdout %q, want exit 2 and nothing", rc, out)
	}
}

// stages is spec section 7.1 with the table escapes removed.
func stages(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(b), "### 7.1 Stages")
	sec, _, ok2 := strings.Cut(rest, "### 7.2")
	if !ok || !ok2 {
		t.Fatal("spec section 7.1 not found")
	}
	return strings.ReplaceAll(sec, `\|`, "|")
}

// TestHelp holds the command list to spec 7.1 both ways, and every command to its own --help.
func TestHelp(t *testing.T) {
	raw := stages(t)
	sec := strings.ReplaceAll(raw, "`", "")
	t.Run("every_command", func(t *testing.T) {
		in := map[string]bool{}
		for _, m := range regexp.MustCompile(`crosslens ([a-z]+)`).FindAllStringSubmatch(sec, -1) {
			in[m[1]] = true
		}
		_, sup, _ := strings.Cut(raw, "Supporting commands:")
		sup, _, _ = strings.Cut(sup, "\n\n")
		for _, m := range regexp.MustCompile("`([a-z-]+)[^`]*`").FindAllStringSubmatch(sup, -1) {
			if !strings.HasPrefix(m[1], "-") {
				in[m[1]] = true
			}
		}
		if len(in) < 14 {
			t.Fatalf("read only %d commands from the spec: %v", len(in), in)
		}
		for n := range in {
			if find(n) == nil {
				t.Errorf("spec 7.1 names %s, the binary has no such command", n)
			}
		}
		_, exempt, _ := strings.Cut(sec, "Every command below except")
		exempt, _, _ = strings.Cut(exempt, "requires")
		for _, c := range commands {
			if !in[c.name] {
				t.Errorf("%s is not in spec 7.1", c.name)
			}
			if want := !strings.Contains(exempt, c.name); c.needsRun != want {
				t.Errorf("%s: needsRun is %v, spec 7.1 says %v", c.name, c.needsRun, want)
			}
			if !strings.Contains(sec, strings.TrimPrefix(c.usage, "crosslens ")) {
				t.Errorf("%s: usage %q is not the spec's text", c.name, c.usage)
			}
			rc, out, errs := do(c.name, "--help")
			if rc != 0 || errs != "" || !strings.HasPrefix(out, c.usage+"\n") {
				t.Errorf("%s --help: exit %d, stderr %q, stdout %q", c.name, rc, errs, out)
			}
		}
	})
	t.Run("lists_every_command_and_exit_code", func(t *testing.T) {
		rc, out, _ := do("--help")
		if rc != 0 {
			t.Fatalf("--help exit %d", rc)
		}
		for _, c := range commands {
			if !strings.Contains(out, "  "+c.name+" ") {
				t.Errorf("--help does not list %s", c.name)
			}
		}
		for _, e := range exitTable {
			if !strings.Contains(out, "  "+string(rune('0'+e.code))+"  "+e.meaning+"\n") {
				t.Errorf("--help does not list exit code %d", e.code)
			}
		}
	})
	t.Run("missing_run_is_usage", func(t *testing.T) {
		for _, c := range commands {
			if !c.needsRun {
				continue
			}
			args := []string{c.name}
			for i := 0; i < c.positional; i++ {
				args = append(args, "x")
			}
			if rc, _, errs := do(args...); rc != exitUsage || !strings.Contains(errs, "missing --run") {
				t.Errorf("%s without --run: exit %d, stderr %q", c.name, rc, errs)
			}
		}
	})
}

// TestHarnessCommandsHelpNameHarness: install and doctor refuse a bare call with "missing
// --harness", so their --help must name the flag. TestHelp holds the usage text to spec 7.1;
// this test holds the rendered help to the operator reading it.
func TestHarnessCommandsHelpNameHarness(t *testing.T) {
	for _, c := range []string{"install", "doctor"} {
		rc, out, errs := do(c, "--help")
		if rc != exitOK || errs != "" {
			t.Fatalf("%s --help: exit %d, stderr %q", c, rc, errs)
		}
		if !strings.Contains(out, "--harness") {
			t.Errorf("%s --help names no --harness:\n%s", c, out)
		}
	}
}
