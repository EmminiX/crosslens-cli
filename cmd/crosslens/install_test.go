package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// fakeHarness puts an executable called name on PATH that prints out, and returns a fresh home.
func fakeHarness(t *testing.T, name, out string) string {
	t.Helper()
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	bin := t.TempDir()
	script := "#!/bin/sh\necho '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return t.TempDir()
}

func call(args ...string) (int, string, string) {
	var o, e bytes.Buffer
	rc := run(args, &o, &e)
	return rc, o.String(), e.String()
}

func TestInstallAndDoctor(t *testing.T) {
	t.Run("install_then_doctor", func(t *testing.T) {
		home := fakeHarness(t, "claude", "2.1.4 (Claude Code)")
		if rc, out, errs := call("doctor", "--harness", "claude-code", "--home", home, "--json"); rc != 0 {
			t.Fatalf("doctor before install: %d %s %s", rc, out, errs)
		} else {
			var r map[string]any
			json.Unmarshal([]byte(out), &r)
			if r["bundle"] != "absent" || r["status"] != "unverified" || r["live_session"] != false {
				t.Fatalf("doctor before install: %s", out)
			}
		}
		rc, out, errs := call("install", "--harness", "claude-code", "--home", home)
		if rc != 0 {
			t.Fatalf("install: %d %s %s", rc, out, errs)
		}
		var res struct {
			BundleDigest string `json:"bundle_digest"`
		}
		json.Unmarshal([]byte(out), &res)
		rc, out, errs = call("doctor", "--harness", "claude-code", "--home", home, "--json")
		var r struct {
			Bundle, Status  string
			BundleDigest    string `json:"bundle_digest"`
			HarnessVersion2 string `json:"harness_version"`
			MatchesBinary   bool   `json:"matches_binary"`
		}
		json.Unmarshal([]byte(out), &r)
		if rc != 0 || r.Bundle != "present" || r.BundleDigest != res.BundleDigest || r.HarnessVersion2 != "2.1.4" || !r.MatchesBinary {
			t.Fatalf("doctor after install: %d %s %s", rc, out, errs)
		}
		// An edited file shows as modified.
		os.WriteFile(filepath.Join(home, ".claude/skills/crosslens/SKILL.md"), []byte("edited\n"), 0o644)
		_, out, _ = call("doctor", "--harness", "claude-code", "--home", home, "--json")
		json.Unmarshal([]byte(out), &r)
		if r.Bundle != "modified" {
			t.Fatalf("edited bundle: %s", out)
		}
	})
	t.Run("unknown_version_is_exit_3", func(t *testing.T) {
		home := fakeHarness(t, "codex", "codex-cli 0.1.0")
		rc, out, _ := call("install", "--harness", "codex-cli", "--home", home)
		if rc != 3 || !bytes.Contains([]byte(out), []byte(`"unknown-harness-version"`)) {
			t.Fatalf("install: %d %s", rc, out)
		}
		if rc, out, _ := call("doctor", "--harness", "codex-cli", "--home", home, "--json"); rc != 3 || !bytes.Contains([]byte(out), []byte(`"error":"unknown-harness-version"`)) {
			t.Fatalf("doctor: %d %s", rc, out)
		}
		if ents, _ := os.ReadDir(home); len(ents) != 0 {
			t.Fatal("a refused install wrote files")
		}
	})
	t.Run("usage", func(t *testing.T) {
		if rc, _, _ := call("install"); rc != exitUsage {
			t.Fatalf("install with no harness: %d", rc)
		}
		if rc, out, _ := call("install", "--harness", "plain-api", "--home", t.TempDir()); rc != 3 || !bytes.Contains([]byte(out), []byte("unsupported-harness")) {
			t.Fatalf("plain-api: %d %s", rc, out)
		}
	})
	t.Run("unsupported_harness_lists_options", func(t *testing.T) {
		for _, command := range []string{"install", "doctor"} {
			rc, out, errs := call(command, "--harness", "unknown", "--home", t.TempDir())
			if rc != 3 || !bytes.Contains([]byte(out+errs), []byte("claude-code, codex-cli, hermes, kimi, pi")) {
				t.Errorf("%s: exit %d, stdout %s, stderr %s", command, rc, out, errs)
			}
		}
	})
}
