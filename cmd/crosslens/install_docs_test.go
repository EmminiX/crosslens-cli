package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestReleaseInstructions(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	var pkg struct{ Name string }
	manifest, err := os.ReadFile(filepath.Join("..", "..", "npm", "crosslens", "package.json"))
	if err != nil || json.Unmarshal(manifest, &pkg) != nil || pkg.Name == "" {
		t.Fatalf("no launcher name: %v", err)
	}
	for _, marker := range []string{
		"\n## Install\n", "\nnpm install -g " + pkg.Name + " && crosslens version\n", "/releases/download/v" + version + "/",
		"--branch v" + version + " https://github.com/EmminiX/crosslens-cli.git",
		"### Build on macOS and Linux", "### Build on Windows", "https://crosslense.eu/docs",
		"go build -o \"$HOME/.local/bin/crosslens\"", "crosslens version",
		"```powershell\n", "crosslens.exe", "$env:REPO",
		"crosslens.exe prepare", "crosslens.exe packet", "crosslens.exe submit", "crosslens.exe report",
		"CROSSLENS_SIGN_PUB_SHA256", "Get-FileHash", "public key fingerprint refused",
		"minisign -V -m SHA256SUMS", "minisign -V -m provenance.json",
	} {
		if !strings.Contains(readme, marker) {
			t.Errorf("missing from release instructions: %q", marker)
		}
	}
	for _, disallowed := range []string{"<release-public-key>", "grep crosslens-<v>",
		"awaits approval", "not available yet", "candidate", "prerelease"} {
		if strings.Contains(readme, disallowed) {
			t.Errorf("unsafe command or stale availability claim: %s", disallowed)
		}
	}
	// The key fingerprint comes from another channel, never from a file served with the archive.
	if hash := regexp.MustCompile(`[0-9a-f]{64}`).FindString(readme); hash != "" {
		t.Errorf("README.md prints a SHA-256 value: %s", hash)
	}
	spec, err := os.ReadFile(filepath.Join("..", "..", "spec.md"))
	if err != nil || strings.Contains(string(spec), "candidate targets") || !strings.Contains(string(spec), "EmminiX/crosslens-cli") {
		t.Error("spec must name the public repository without a stale availability claim")
	}
}

// TestInstallBlocksStopOnFailure runs the README's npm and source install blocks with stand-in tools
// and an older crosslens on the search path: after a failed step that one must not answer.
func TestInstallBlocksStopOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT CHECKED: the stand-in tools are shell scripts")
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	block := func(marker string) string {
		for _, part := range strings.Split(string(b), "\n```sh\n")[1:] {
			if code, _, ok := strings.Cut(part, "\n```"); ok && strings.Contains(code, marker) {
				return code
			}
		}
		t.Fatalf("README.md has no sh block with %q", marker)
		return ""
	}
	bin := t.TempDir()
	for name, script := range map[string]string{
		"npm": "exit $NPM_RC", "git": "mkdir -p crosslens-source; exit $GIT_RC", "go": "exit $GO_RC",
		"crosslens": "echo version shown",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, marker, npm, git, build string
		pass                          bool
	}{
		{"npm", "npm install", "0", "0", "0", true}, {"failed npm", "npm install", "1", "0", "0", false},
		{"source", "git clone", "0", "0", "0", true}, {"failed clone", "git clone", "0", "1", "0", false},
		{"failed build", "git clone", "0", "0", "1", false},
	} {
		cmd := exec.Command("sh", "-c", block(tc.marker))
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "NPM_RC="+tc.npm, "GIT_RC="+tc.git, "GO_RC="+tc.build, "HOME="+t.TempDir(),
			"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if got := strings.Contains(string(out), "version shown"); got != tc.pass || (err == nil) != tc.pass {
			t.Errorf("%s: version shown = %t, error %v, want pass = %t\n%s", tc.name, got, err, tc.pass, out)
		}
	}
}
