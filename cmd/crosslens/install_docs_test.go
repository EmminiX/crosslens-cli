package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseInstructions(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	for _, marker := range []string{
		"EmminiX/crosslens-cli", "### Install on macOS and Linux", "### Install on Windows",
		"go build -o \"$HOME/.local/bin/crosslens\"", "crosslens version",
		"```powershell\n", "$env:CROSSLENS_SOURCE", "crosslens.exe", "$env:REPO",
		"crosslens.exe prepare", "crosslens.exe packet", "crosslens.exe submit", "crosslens.exe report",
		"CROSSLENS_SIGN_PUB_SHA256", "Get-FileHash", "public key fingerprint refused",
		"minisign -V -m SHA256SUMS", "minisign -V -m provenance.json",
	} {
		if !strings.Contains(readme, marker) {
			t.Errorf("missing from release instructions: %q", marker)
		}
	}
	for _, disallowed := range []string{"<release-public-key>", "npm install -g", "grep crosslens-<v>"} {
		if strings.Contains(readme, disallowed) {
			t.Errorf("unsafe or unavailable command: %s", disallowed)
		}
	}
	spec, err := os.ReadFile(filepath.Join("..", "..", "spec.md"))
	if err != nil || strings.Contains(string(spec), "no repository\n") || !strings.Contains(string(spec), "EmminiX/crosslens-cli") {
		t.Error("spec must identify the fresh candidate without a stale availability claim")
	}
}
