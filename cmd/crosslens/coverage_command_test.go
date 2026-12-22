package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/schema"
)

func TestCoverageCommand(t *testing.T) {
	newRun := func(t *testing.T) (string, string) {
		t.Helper()
		repo, _ := mkrepo(t, subFiles)
		return prep(t, repo, "--coverage", "full"), repo
	}
	window := func(t *testing.T, run, pn, path, lines string) string {
		t.Helper()
		rc, out, err := do("window", "--run", run, "--pass", pn, "--path", path, "--lines", lines)
		if rc != 0 {
			t.Fatalf("window: %d %s %s", rc, out, err)
		}
		return out
	}
	t.Run("restart_union", func(t *testing.T) {
		run, _ := newRun(t)
		window(t, run, "A", "README.md", "1-1")
		window(t, run, "A", "README.md", "1-400")
		b, err := os.ReadFile(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, coverageFile("A")))
		if err != nil || !strings.Contains(string(b), "C-A-0002") {
			t.Fatalf("log: %v %s", err, b)
		}
	})
	t.Run("closed_pass", func(t *testing.T) {
		run, _ := newRun(t)
		if rc, out, _ := do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil)); rc != 0 {
			t.Fatal(out)
		}
		rc, out, _ := do("window", "--run", run, "--pass", "A", "--path", "README.md", "--lines", "1-1")
		wantRefusal(t, rc, out, exitState, "pass-not-open")
	})
	t.Run("invalid_selection", func(t *testing.T) {
		run, _ := newRun(t)
		for _, args := range [][]string{{"--path", "README.md", "--lines", "1-1"}, {"--pass", "A", "--finding", "A-0001", "--path", "README.md", "--lines", "1-1"}} {
			rc, _, _ := do(append([]string{"window", "--run", run}, args...)...)
			if rc != exitUsage {
				t.Errorf("%v: %d", args, rc)
			}
		}
	})
	t.Run("empty_file", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"empty.txt": ""})
		run := prep(t, repo, "--coverage", "full")
		out := window(t, run, "A", "empty.txt", "1-400")
		if !strings.Contains(out, `"total_lines":0`) || !strings.Contains(out, `"end_line":0`) {
			t.Fatal(out)
		}
	})
	t.Run("no_peer_leak", func(t *testing.T) {
		run, _ := newRun(t)
		window(t, run, "A", "README.md", "1-1")
		if rc, out, _ := do("submit", "--run", run, "--pass", "B", subEnvelope(t, run, "B", "b.json", nil)); rc != 0 || strings.Contains(out, "C-A-") {
			t.Fatalf("%d %s", rc, out)
		}
	})
	t.Run("corrupt_log", func(t *testing.T) {
		run, _ := newRun(t)
		window(t, run, "A", "README.md", "1-1")
		p := filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, coverageFile("A"))
		b, _ := os.ReadFile(p)
		os.WriteFile(p, append(b, 'x'), 0o600)
		rc, out, _ := do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil))
		wantRefusal(t, rc, out, exitState, "state-corrupt")
	})
	t.Run("tool_field_rejected", func(t *testing.T) {
		run, _ := newRun(t)
		f := subEnvelope(t, run, "A", "a.json", func(e map[string]any) { e["discovery_served"] = []string{"README.md"} })
		if rc, _, _ := do("submit", "--run", run, "--pass", "A", f); rc != exitValidation {
			t.Fatal(rc)
		}
	})
	t.Run("coverage_id_contamination", func(t *testing.T) {
		run, _ := newRun(t)
		window(t, run, "A", "README.md", "1-1")
		f := subEnvelope(t, run, "B", "b.json", func(e map[string]any) { e["findings"].([]any)[0].(map[string]any)["claim"] = "copied C-A-0001" })
		rc, out, _ := do("submit", "--run", run, "--pass", "B", f)
		wantRefusal(t, rc, out, exitValidation, "contamination")
	})
	t.Run("oversized_coverage_id_contamination", func(t *testing.T) {
		run, _ := newRun(t)
		window(t, run, "A", "README.md", "1-1")
		f := subEnvelope(t, run, "B", "big.json", nil)
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, append(append(b, strings.Repeat(" ", schema.MaxEnvelopeBytes)...), []byte(" C-A-0001")...), 0o600); err != nil {
			t.Fatal(err)
		}
		rc, out, _ := do("submit", "--run", run, "--pass", "B", f)
		wantRefusal(t, rc, out, exitValidation, "contamination")
		if state, _ := passState(t, run, "B"); state != "failed" {
			t.Fatalf("pass B is %s", state)
		}
	})
	t.Run("coverage_id_edges", func(t *testing.T) {
		for _, id := range []string{"C-A-9999", "C-A-10000"} {
			if ok, err := pass.ContaminatedReader(strings.NewReader(id), &pass.Other{CoverageIDs: []string{id}}); err != nil || !ok {
				t.Errorf("%s: %v %v", id, ok, err)
			}
		}
	})
	t.Run("zero_served_is_empty_list", func(t *testing.T) {
		run, _ := newRun(t)
		if rc, out, _ := do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil)); rc != 0 {
			t.Fatal(out)
		}
		b, err := os.ReadFile(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, passFile("A")))
		if err != nil || !strings.Contains(string(b), `"discovery_served":[]`) {
			t.Fatalf("stored: %v %s", err, b)
		}
	})
	t.Run("idempotent_seal", func(t *testing.T) {
		run, _ := newRun(t)
		window(t, run, "A", "README.md", "1-1")
		f := subEnvelope(t, run, "A", "a.json", nil)
		rc, one, _ := do("submit", "--run", run, "--pass", "A", f)
		rc2, two, _ := do("submit", "--run", run, "--pass", "A", f)
		if rc != 0 || rc2 != 0 || one != two {
			t.Fatalf("%d %d %s %s", rc, rc2, one, two)
		}
		var v map[string]any
		json.Unmarshal([]byte(one), &v)
	})
}
