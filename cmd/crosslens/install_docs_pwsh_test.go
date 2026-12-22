package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// powershellBlock returns the README's PowerShell block that holds marker, as a reader copies it.
func powershellBlock(t *testing.T, marker string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range strings.Split(string(b), "\n```powershell\n")[1:] {
		if block, _, ok := strings.Cut(part, "\n```"); ok && strings.Contains(block, marker) {
			return block
		}
	}
	t.Fatalf("README.md has no PowerShell block with %q", marker)
	return ""
}

func requireTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("NOT CHECKED: %s is not installed, so this README PowerShell block was not run", tool)
		}
	}
}

// pwsh runs block in dir, pasted (standard input, one statement at a time) or saved (-File).
func pwsh(t *testing.T, how, block, dir string, env ...string) string {
	t.Helper()
	cmd := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", "-")
	cmd.Stdin = strings.NewReader(block + "\n\n")
	if how == "saved" {
		file := filepath.Join(t.TempDir(), "block.ps1")
		if err := os.WriteFile(file, []byte(block+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd = exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-File", file)
	}
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	out, _ := cmd.CombinedOutput() // a refusal exits non-zero; the text decides
	return string(out)
}

// TestWindowsInstallStopsAsOneUnit: a failed clone or build must not reach the version check, which
// an older installed crosslens would answer with the expected text.
func TestWindowsInstallStopsAsOneUnit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT CHECKED: the stand-in git, go and crosslens.exe are shell scripts, which Windows cannot run")
	}
	block := powershellBlock(t, "git clone")
	requireTools(t, "pwsh")
	bin := t.TempDir()
	for name, script := range map[string]string{
		"git":           "mkdir -p crosslens-source; exit $GIT_RC",
		"go":            "exit $GO_RC",
		"crosslens.exe": "echo crosslens 0.1.0",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, git, build string
		pass             bool
	}{{"good", "0", "0", true}, {"failed clone", "1", "0", false}, {"failed build", "0", "1", false}} {
		for _, how := range []string{"pasted", "saved"} {
			out := pwsh(t, how, block, t.TempDir(), "GIT_RC="+tc.git, "GO_RC="+tc.build, "HOME="+t.TempDir(),
				"CROSSLENS_SOURCE=mirror", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			if got := strings.Contains(out, "crosslens 0.1.0"); got != tc.pass {
				t.Errorf("%s, %s: version shown = %t, want %t\n%s", tc.name, how, got, tc.pass, out)
			}
		}
	}
}

// TestWindowsDownloadCheckStopsAsOneUnit runs the README block on good and on forged downloads.
func TestWindowsDownloadCheckStopsAsOneUnit(t *testing.T) {
	block := powershellBlock(t, "minisign -V")
	requireTools(t, "pwsh", "minisign")
	const archive = "crosslens-0.1.0-win32-x64.zip"
	const success = "Checksum matches " + archive
	keys := t.TempDir()
	run := func(dir string, name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	for _, k := range []string{"good", "evil"} {
		run(keys, "minisign", "-G", "-W", "-p", k+".pub", "-s", k+".key")
	}
	pub, err := os.ReadFile(filepath.Join(keys, "good.pub"))
	if err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(pub))
	for _, tc := range []struct {
		name, pin, sums, provenance string // the key that signs each file
		listed                      string // the archive content SHA256SUMS lists
		pass                        bool
	}{
		{"good download", pin, "good", "good", "archive", true},
		{"wrong pin", strings.Repeat("0", 64), "good", "good", "archive", false},
		{"no pin", "", "good", "good", "archive", false},
		{"forged checksums", pin, "evil", "good", "archive", false},
		{"forged provenance", pin, "good", "evil", "archive", false},
		{"changed archive", pin, "good", "good", "another archive", false},
	} {
		dir := t.TempDir()
		for name, data := range map[string]string{
			"release.pub": string(pub), archive: "archive", "provenance.json": "{}\n",
			"SHA256SUMS": fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(tc.listed)), archive),
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		run(dir, "minisign", "-S", "-s", filepath.Join(keys, tc.sums+".key"), "-m", "SHA256SUMS")
		run(dir, "minisign", "-S", "-s", filepath.Join(keys, tc.provenance+".key"), "-m", "provenance.json")
		for _, how := range []string{"pasted", "saved"} {
			out := pwsh(t, how, block, dir, "CROSSLENS_SIGN_PUB_SHA256="+tc.pin)
			if got := strings.Contains(out, success); got != tc.pass {
				t.Errorf("%s, %s: success text shown = %t, want %t\n%s", tc.name, how, got, tc.pass, out)
			}
		}
	}
}
