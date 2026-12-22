package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReleaseVersions(t *testing.T) {
	rc, out, _ := do("version")
	if rc != exitOK || !regexp.MustCompile(`^crosslens [0-9]+\.[0-9]+\.[0-9]+\n$`).MatchString(out) {
		t.Fatalf("source build must print a final version, got %q", out)
	}
	root := filepath.Join("..", "..", "npm")
	packages, err := filepath.Glob(filepath.Join(root, "platforms", "*", "package.json"))
	if err != nil || len(packages) != 5 {
		t.Fatalf("expected five platform manifests, got %v (%v)", packages, err)
	}
	for _, file := range append(packages, filepath.Join(root, "crosslens", "package.json")) {
		data, err := os.ReadFile(file)
		var pkg struct{ Version string }
		if err != nil || json.Unmarshal(data, &pkg) != nil || out != "crosslens "+pkg.Version+"\n" {
			t.Errorf("%s does not match %q", file, out)
		}
	}
}

// TestVersionOutputFormat holds crosslens version to the documented output format.
//
// The format is documented in:
// - docs/cli.md ("## version: crosslens version - Print the version.")
// - npm/crosslens/crosslens.js (line 60: 'It must exit 0 and print exactly "crosslens ${own.version}", the version of this launcher. Nothing was run.')
// - npm/crosslens/crosslens.js (line 56: 'probe.stdout !== `crosslens ${own.version}\n`')
// - cmd/crosslens/main.go (line 82: 'fmt.Fprintln(stdout, "crosslens", version); return exitOK')
// - docs/release-notes/v0.1.0-draft.md
// - spec.md (section 7.1: 'Supporting commands: ... version and --help on every command.')
func TestVersionOutputFormat(t *testing.T) {
	// ponytail: smallest check holding version output to the documented format and contract.
	rc, stdout, stderr := do("version")
	if rc != exitOK {
		t.Fatalf("crosslens version: exit code = %d, want %d", rc, exitOK)
	}
	if stderr != "" {
		t.Errorf("crosslens version: stderr = %q, want empty", stderr)
	}

	// Must be exactly "crosslens <version>\n"
	want := "crosslens " + version + "\n"
	if stdout != want {
		t.Errorf("crosslens version: stdout = %q, want %q", stdout, want)
	}

	// Must match semantic version format: crosslens <major>.<minor>.<patch>[-<prerelease>]
	semverPattern := regexp.MustCompile(`^crosslens \d+\.\d+\.\d+(-[0-9A-Za-z.]+)?\n$`)
	if !semverPattern.MatchString(stdout) {
		t.Errorf("crosslens version: output %q does not match semver pattern %s", stdout, semverPattern)
	}

	// Single line check: exactly one trailing newline, no other lines.
	lines := strings.Split(stdout, "\n")
	if len(lines) != 2 || lines[1] != "" {
		t.Errorf("crosslens version: output has %d lines, want exactly 1 line: %q", len(lines)-1, stdout)
	}

	// Exactly two whitespace-separated fields: the binary name and the version string.
	fields := strings.Fields(stdout)
	if len(fields) != 2 {
		t.Fatalf("crosslens version: got %d fields %v, want 2", len(fields), fields)
	}
	if fields[0] != "crosslens" {
		t.Errorf("crosslens version: field 0 = %q, want \"crosslens\"", fields[0])
	}
	if fields[1] != version {
		t.Errorf("crosslens version: field 1 = %q, want %q", fields[1], version)
	}
}

// TestVersionFlagsAndArgs checks argument boundaries for the version command.
func TestVersionFlagsAndArgs(t *testing.T) {
	// Calling crosslens with extra arguments is a usage error (spec 7.2 exit code 2).
	if rc, stdout, stderr := do("version", "unexpected-arg"); rc != exitUsage || stdout != "" || !strings.Contains(stderr, "takes 0 argument(s)") {
		t.Errorf("crosslens version unexpected-arg: rc=%d stdout=%q stderr=%q, want exitUsage (2) and empty stdout", rc, stdout, stderr)
	}

	// Invoking --version as a flag/command instead of the subcommand version.
	// As documented in spec.md section 7.1 and docs/cli.md, the command is "version", not "--version".
	// An unknown command returns exitUsage (2) with an informative error message.
	if rc, stdout, stderr := do("--version"); rc != exitUsage || stdout != "" || !strings.Contains(stderr, "unknown command") {
		t.Errorf("crosslens --version: rc=%d stdout=%q stderr=%q, want exitUsage (2) with unknown command", rc, stdout, stderr)
	}

	// version --help prints command usage and summary and exits 0 (spec 7.1: "Every command takes --help.").
	if rc, stdout, stderr := do("version", "--help"); rc != exitOK || stderr != "" || !strings.HasPrefix(stdout, "crosslens version\n") {
		t.Errorf("crosslens version --help: rc=%d stdout=%q stderr=%q, want exitOK (0) and usage output", rc, stdout, stderr)
	}
}
