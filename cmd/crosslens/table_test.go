package main

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

// run: "crosslens <command> [flags]. Every command takes --help." Spec section 7.
// Empty input returns exitUsage; unknown command returns exitUsage; --help or valid command exits exitOK.
func TestRunTable(t *testing.T) {
	for _, c := range []struct {
		name       string
		args       []string
		wantExit   int
		wantSub    string
		wantStderr bool
	}{
		{"normal: version command succeeds", []string{"version"}, exitOK, "crosslens", false},
		{"empty input: bare invocation prints top help to stderr and exits usage", nil, exitUsage, "Commands:", true},
		{"error case: unknown command returns exitUsage", []string{"unknown-cmd"}, exitUsage, "unknown command", true},
		{"boundary: top-level --help exits exitOK", []string{"--help"}, exitOK, "crosslens <command>", false},
		{"boundary: command --help exits exitOK", []string{"version", "--help"}, exitOK, "crosslens version", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			rc := run(c.args, &stdout, &stderr)
			if rc != c.wantExit {
				t.Errorf("run(%v) exit = %d, want %d", c.args, rc, c.wantExit)
			}
			buf := stdout.String()
			target := "stdout"
			if c.wantStderr {
				buf = stderr.String()
				target = "stderr"
			}
			if !strings.Contains(buf, c.wantSub) {
				t.Errorf("run(%v) %s %q does not contain %q", c.args, target, buf, c.wantSub)
			}
		})
	}
}

// find: looks up a command by name from the spec 7.1 table; returns nil when absent.
func TestFindTable(t *testing.T) {
	for _, c := range []struct {
		name      string
		cmdName   string
		wantNil   bool
		wantFirst bool
	}{
		{"normal: known command version", "version", false, false},
		{"empty input: empty command name", "", true, false},
		{"error case: nonexistent command", "nonexistent", true, false},
		{"boundary: first table command prepare", "prepare", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := find(c.cmdName)
			if (cmd == nil) != c.wantNil {
				t.Fatalf("find(%q) nil = %v, want %v", c.cmdName, cmd == nil, c.wantNil)
			}
			if cmd != nil {
				if cmd.name != c.cmdName {
					t.Errorf("find(%q) name = %q, want %q", c.cmdName, cmd.name, c.cmdName)
				}
				if c.wantFirst && cmd != &commands[0] {
					t.Errorf("find(%q) = %p, want &commands[0]", c.cmdName, cmd)
				}
			}
		})
	}
}

// parse: "parse reads a command's arguments. A flag is --name or --name=value, a value flag also
// takes the next argument, and -- ends the flags. Anything else that starts with a dash is unknown."
func TestParseTable(t *testing.T) {
	vCmd := find("version")
	sCmd := find("status")
	for _, c := range []struct {
		name        string
		cmd         *command
		args        []string
		wantErr     bool
		wantSub     string
		wantFlagKey string
		wantFlagVal string
		wantPos     []string
	}{
		{"normal: command with required flag and value", sCmd, []string{"--run", "r-123"}, false, "", "run", "r-123", nil},
		{"empty input: no args for zero-positional command", vCmd, nil, false, "", "", "", nil},
		{"error case: unknown flag", vCmd, []string{"--badflag"}, true, "unknown flag", "", "", nil},
		{"error case: flag takes no value", sCmd, []string{"--json=1"}, true, "takes no value", "", "", nil},
		{"error case: missing required --run", sCmd, nil, true, "missing --run", "", "", nil},
		{"boundary: double dash ends flags", find("submit"), []string{"--run=r-123", "--", "--x"}, false, "", "run", "r-123", []string{"--x"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := parse(c.cmd, c.args)
			if c.wantPos != nil && (len(p.pos) != len(c.wantPos) || p.pos[0] != c.wantPos[0]) {
				t.Errorf("parse(%s, %v) pos = %v, want %v", c.cmd.name, c.args, p.pos, c.wantPos)
			}
			if c.wantPos != nil {
				for _, arg := range c.wantPos {
					name, ok := strings.CutPrefix(arg, "--")
					if _, hit := p.flags[name]; ok && hit {
						t.Errorf("parse(%s, %v) flag %q = %v, want it only in pos", c.cmd.name, c.args, name, p.flags[name])
					}
				}
			}
			if (err != nil) != c.wantErr {
				t.Fatalf("parse(%s, %v) err = %v, wantErr %v", c.cmd.name, c.args, err, c.wantErr)
			}
			if c.wantSub != "" && (err == nil || !strings.Contains(err.Error(), c.wantSub)) {
				t.Errorf("parse(%s, %v) err = %v, want error containing %q", c.cmd.name, c.args, err, c.wantSub)
			}
			if c.wantFlagKey != "" {
				vals := p.flags[c.wantFlagKey]
				if len(vals) == 0 || vals[0] != c.wantFlagVal {
					t.Errorf("parse(%s, %v) flag %q = %v, want %q", c.cmd.name, c.args, c.wantFlagKey, vals, c.wantFlagVal)
				}
			}
		})
	}
}

// tokenEstimate: "tokenEstimate is a rough upper estimate, four bytes to a token, labelled as an
// estimate wherever it is shown." (size + 3) / 4.
func TestTokenEstimateTable(t *testing.T) {
	for _, c := range []struct {
		name string
		size int64
		want int64
	}{
		{"normal: 100 bytes gives 25 tokens", 100, 25},
		{"empty input: 0 bytes gives 0 tokens", 0, 0},
		{"boundary: 1 byte rounds up to 1 token", 1, 1},
		{"boundary: 4 bytes gives 1 token", 4, 1},
		{"boundary: 5 bytes rounds up to 2 tokens", 5, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tokenEstimate(c.size); got != c.want {
				t.Errorf("tokenEstimate(%d) = %d, want %d", c.size, got, c.want)
			}
		})
	}
}

// orDash: returns "-" if s is empty, else s.
func TestOrDashTable(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
	}{
		{"normal: non-empty string returned unchanged", "v1.0.0", "v1.0.0"},
		{"empty input: empty string returns dash", "", "-"},
		{"boundary: whitespace string is non-empty", " ", " "},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := orDash(c.in); got != c.want {
				t.Errorf("orDash(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// passArg: "passArg returns the --pass value, or a usage message."
func TestPassArgTable(t *testing.T) {
	for _, c := range []struct {
		name     string
		flags    map[string][]string
		wantPass string
		wantErr  string
	}{
		{"normal: pass A declared", map[string][]string{"pass": {"A"}}, "A", ""},
		{"empty input: no pass flag", map[string][]string{}, "", "missing --pass A|B"},
		{"error case: invalid pass identifier", map[string][]string{"pass": {"C"}}, "", "--pass must be A or B"},
		{"boundary: multiple pass flags picks last", map[string][]string{"pass": {"A", "B"}}, "B", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			gotPass, gotErr := passArg(parsed{flags: c.flags})
			if gotPass != c.wantPass || gotErr != c.wantErr {
				t.Errorf("passArg(%v) = (%q, %q), want (%q, %q)", c.flags, gotPass, gotErr, c.wantPass, c.wantErr)
			}
		})
	}
}

// clampInt64: "clampInt64 returns v as an int64 in [1, MaxInt64]. NaN counts as too small."
func TestClampInt64Table(t *testing.T) {
	for _, c := range []struct {
		name string
		in   float64
		want int64
	}{
		{"normal: positive value in range", 42.0, 42},
		{"empty input: zero clamps to 1", 0.0, 1},
		{"error case: negative value clamps to 1", -10.0, 1},
		{"boundary: NaN counts as too small and clamps to 1", math.NaN(), 1},
		{"boundary: value >= MaxInt64 clamps to MaxInt64", 1e20, math.MaxInt64},
		{"boundary: exact float64(MaxInt64) clamps to MaxInt64", float64(math.MaxInt64), math.MaxInt64},
		{"boundary: exact lower boundary 1.0", 1.0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := clampInt64(c.in); got != c.want {
				t.Errorf("clampInt64(%v) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}

// mul64 and add64: multiply/add with overflow detection against math.MaxInt64.
func TestMath64Table(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b int64
		want int64
		ok   bool
	}{
		{"normal mul: small positive numbers", 6, 7, 42, true},
		{"empty input: zero factor", 0, 100, 0, true},
		{"error case: overflow above MaxInt64", math.MaxInt64, 2, 0, false},
		{"boundary: multiplying MaxInt64 by 1", math.MaxInt64, 1, math.MaxInt64, true},
	} {
		t.Run("mul_"+c.name, func(t *testing.T) {
			got, ok := mul64(c.a, c.b)
			if got != c.want || ok != c.ok {
				t.Errorf("mul64(%d, %d) = (%d, %v), want (%d, %v)", c.a, c.b, got, ok, c.want, c.ok)
			}
		})
	}

	for _, c := range []struct {
		name string
		a, b int64
		want int64
		ok   bool
	}{
		{"normal add: small positive numbers", 10, 20, 30, true},
		{"empty input: zero addend", 0, 0, 0, true},
		{"error case: overflow above MaxInt64", math.MaxInt64, 1, 0, false},
		{"boundary: adding zero to MaxInt64", math.MaxInt64, 0, math.MaxInt64, true},
	} {
		t.Run("add_"+c.name, func(t *testing.T) {
			got, ok := add64(c.a, c.b)
			if got != c.want || ok != c.ok {
				t.Errorf("add64(%d, %d) = (%d, %v), want (%d, %v)", c.a, c.b, got, ok, c.want, c.ok)
			}
		})
	}
}

// previewCoverageText: returns human-readable coverage mode description for full, sample, or declared mode.
func TestPreviewCoverageTextTable(t *testing.T) {
	for _, c := range []struct {
		name, mode, want string
	}{
		{"normal: full coverage", "full", "coverage: full; every selected file must be declared read and served in full to each pass"},
		{"empty input: empty string defaults to declared", "", "coverage: declared; declared coverage only; direct harness reads are not observed."},
		{"error case: unknown mode defaults to declared", "unknown", "coverage: declared; declared coverage only; direct harness reads are not observed."},
		{"boundary: sample coverage mode", "sample", "coverage: sample; the packet allows an explicit subset; every other file needs a skipped reason. The run always ends partial with reason coverage mode sample."},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := previewCoverageText(c.mode)
			if got != c.want {
				t.Errorf("previewCoverageText(%q) = %q, want %q", c.mode, got, c.want)
			}
		})
	}
}

// ordinaryName: "ordinaryName is true for a path that holds no token shape, or only a fragment of
// the api-key shape made of lower case letters and separators."
func TestOrdinaryNameTable(t *testing.T) {
	for _, c := range []struct {
		name string
		path string
		want bool
	}{
		{"normal: ordinary code file path", "src/module/service.go", true},
		{"empty input: empty path", "", true},
		{"error case: path containing secret token shape with digits", "keys/sk-abcdefghijklmnopqrstuvw123", false},
		{"boundary: fragment with lowercase letters and hyphens only", "keys/sk-abcdefghijklmnopqrstuvwxyz", true},
		{"boundary: lowercase vcs token is not an api-key fragment", "keys/ghp_" + "abcdefghijklmnopqrstuvwxyzabcdefghij", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := ordinaryName(c.path); got != c.want {
				t.Errorf("ordinaryName(%q) = %v, want %v", c.path, got, c.want)
			}
		})
	}
}

// onlyFlag and lastFlag: flag extraction from parsed command line.
// onlyFlag returns the flag's value when given exactly once, else "".
// lastFlag returns the last value and whether the flag was present.
func TestFlagsTable(t *testing.T) {
	for _, c := range []struct {
		name       string
		flags      map[string][]string
		key        string
		wantOnly   string
		wantLast   string
		wantLastOk bool
	}{
		{"normal: flag given once", map[string][]string{"tier": {"T2"}}, "tier", "T2", "T2", true},
		{"empty input: flag absent", map[string][]string{}, "tier", "", "", false},
		{"error case: flag given multiple times", map[string][]string{"tier": {"T1", "T2"}}, "tier", "", "T2", true},
		{"boundary: flag with empty string value", map[string][]string{"tier": {""}}, "tier", "", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := parsed{flags: c.flags}
			if got := onlyFlag(p, c.key); got != c.wantOnly {
				t.Errorf("onlyFlag(%v, %q) = %q, want %q", c.flags, c.key, got, c.wantOnly)
			}
			gotLast, gotOk := lastFlag(p, c.key)
			if gotLast != c.wantLast || gotOk != c.wantLastOk {
				t.Errorf("lastFlag(%v, %q) = (%q, %v), want (%q, %v)", c.flags, c.key, gotLast, gotOk, c.wantLast, c.wantLastOk)
			}
		})
	}
}
