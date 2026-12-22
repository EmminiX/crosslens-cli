package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// subJWT is built here so no token-shaped literal sits in the source.
var subJWT = "eyJ" + "hbGciOiJIUzI1" + ".eyJ" + "zdWIiOjEyMzQ" + ".c2lnbmF0dXJl"

var subFiles = map[string]string{
	"svc/objects.py": "import models\n\ndef get(object_id):\n    record = models.get(object_id)\n    return record\n",
	"svc/keys.py":    "ANALYTICS_KEY = \"" + subJWT + "\"\n",
	"README.md":      "hello\n",
}

var subInv = []string{"README.md", "svc/keys.py", "svc/objects.py"}

func subFinding(id, claim string) map[string]any {
	return map[string]any{"id": id, "title": "t", "claim": claim, "bucket": "BLOCKER", "severity": "P1", "control_family": "authorization",
		"source_spans":  []any{map[string]any{"path": "svc/objects.py", "start_line": 4, "end_line": 4, "anchor": "record = models.get(object_id)", "role": "sink"}},
		"preconditions": []string{}, "absence_query": nil,
		"coverage_assertion": map[string]any{"files_read": []string{"svc/objects.py"}, "window": "w"}}
}

// subEnvelope writes a pass file for the run and returns its path.
func subEnvelope(t *testing.T, run, pass, name string, mutate func(map[string]any)) string {
	t.Helper()
	var cov []any
	for _, p := range subInv {
		cov = append(cov, map[string]any{"path": p, "state": "read", "reason": nil})
	}
	lens := map[string]string{"A": "contract", "B": "control-flow"}[pass]
	e := map[string]any{"schema": "crosslens.pass/1", "run": run, "pass": pass, "lens": lens,
		"reviewer": map[string]any{"kind": "harness", "name": "h", "model": "m"},
		"findings": []any{subFinding(pass+"-0001", "UNIQUE-CLAIM-"+pass)}, "coverage": cov}
	if mutate != nil {
		mutate(e)
	}
	b, _ := json.Marshal(e)
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func passState(t *testing.T, run, pass string) (state string, rev float64) {
	t.Helper()
	rc, out, _ := do("status", "--run", run, "--json")
	if rc != 0 {
		t.Fatalf("status: %d %s", rc, out)
	}
	m := jsonOf(t, out)
	return m["passes"].(map[string]any)[pass].(map[string]any)["state"].(string), m["revision"].(float64)
}

func tree(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			b, _ := os.ReadFile(p)
			all.Write(b)
		}
		return nil
	})
	return all.String()
}

func TestSubmit(t *testing.T) {
	t.Run("seals_and_is_idempotent", func(t *testing.T) {
		repo, _ := mkrepo(t, subFiles)
		run := prep(t, repo)
		f := subEnvelope(t, run, "A", "a.json", nil)
		rc, out, _ := do("submit", "--run", run, "--pass", "A", f)
		if rc != 0 || jsonOf(t, out)["pass_state"] != "sealed" {
			t.Fatalf("submit: %d %s", rc, out)
		}
		st, rev := passState(t, run, "A")
		if st != "sealed" {
			t.Fatalf("pass A is %s", st)
		}
		rc2, out2, _ := do("submit", "--run", run, "--pass", "A", f)
		if rc2 != 0 || out2 != out {
			t.Errorf("a byte-identical resubmit: %d %q, first %q", rc2, out2, out)
		}
		if _, rev2 := passState(t, run, "A"); rev2 != rev {
			t.Errorf("a resubmit added a revision: %v then %v", rev, rev2)
		}
		// Other bytes to a sealed pass: the pass is not open.
		other := subEnvelope(t, run, "A", "a2.json", func(e map[string]any) { e["findings"] = []any{subFinding("A-0001", "changed")} })
		rc, out, _ = do("submit", "--run", run, "--pass", "A", other)
		wantRefusal(t, rc, out, 4, "pass-not-open")
		// The sealed pass and its receipts are in the state directory, as digests and locations.
		all := tree(t, filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run))
		for _, want := range []string{"evidence_digest", "crosslens.receipt/1", `"issued_to": "A"`} {
			if !strings.Contains(all, want) {
				t.Errorf("state lacks %s", want)
			}
		}
	})

	t.Run("rejection_keeps_nothing_and_the_fifth_fails_the_pass", func(t *testing.T) {
		repo, _ := mkrepo(t, subFiles)
		run := prep(t, repo)
		bad := subEnvelope(t, run, "A", "bad.json", func(e map[string]any) {
			e["findings"].([]any)[0].(map[string]any)["source_spans"].([]any)[0].(map[string]any)["anchor"] = "not in the span at all"
		})
		for i := 1; i <= 4; i++ {
			rc, out, _ := do("submit", "--run", run, "--pass", "A", bad)
			wantRefusal(t, rc, out, 5, "anchor-missing")
			if st, _ := passState(t, run, "A"); st != "open" {
				t.Fatalf("rejection %d left the pass %s", i, st)
			}
		}
		if _, err := os.Stat(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, "pass-A.json")); err == nil {
			t.Error("a rejected file was kept")
		}
		rc, out, _ := do("submit", "--run", run, "--pass", "A", bad)
		wantRefusal(t, rc, out, 6, "submission-cap")
		if st, _ := passState(t, run, "A"); st != "failed" {
			t.Fatalf("the fifth rejection left the pass %s", st)
		}
		good := subEnvelope(t, run, "A", "a.json", nil)
		rc, out, _ = do("submit", "--run", run, "--pass", "A", good)
		wantRefusal(t, rc, out, 4, "pass-not-open")
	})

	t.Run("redacted_region_and_the_state_directory", func(t *testing.T) {
		repo, state := mkrepo(t, subFiles)
		run := prep(t, repo)
		bad := subEnvelope(t, run, "A", "bad.json", func(e map[string]any) {
			e["findings"].([]any)[0] = map[string]any{"id": "A-0001", "title": "t", "claim": "c", "bucket": "CONFIG_HAZARD", "severity": "P2",
				"control_family": "secrets-handling", "preconditions": []string{}, "absence_query": nil,
				"source_spans":       []any{map[string]any{"path": "svc/keys.py", "start_line": 1, "end_line": 1, "anchor": `ANALYTICS_KEY = "eyJ`, "role": "config"}},
				"coverage_assertion": map[string]any{"files_read": []string{"svc/keys.py"}, "window": "w"}}
		})
		rc, out, errs := do("submit", "--run", run, "--pass", "A", bad)
		wantRefusal(t, rc, out, 5, "anchor-in-redacted-region")
		good := subEnvelope(t, run, "A", "a.json", func(e map[string]any) {
			e["findings"].([]any)[0].(map[string]any)["claim"] = "the key " + subJWT + " is committed"
		})
		if rc, out, _ := do("submit", "--run", run, "--pass", "A", good); rc != 0 {
			t.Fatalf("submit: %d %s", rc, out)
		}
		do("packet", "--run", run, "--pass", "A", "--out", filepath.Join(t.TempDir(), "p.json"))
		for name, s := range map[string]string{"state": tree(t, state), "stdout": out, "stderr": errs} {
			if strings.Contains(s, subJWT) {
				t.Errorf("the secret is in the %s", name)
			}
		}
	})

	t.Run("diagnostics_are_redacted", func(t *testing.T) {
		repo, _ := mkrepo(t, subFiles)
		run := prep(t, repo)
		f := subEnvelope(t, run, "A", "a.json", func(e map[string]any) { e["findings"].([]any)[0].(map[string]any)[subJWT] = 1 })
		rc, out, errs := do("submit", "--run", run, "--pass", "A", f)
		wantRefusal(t, rc, out, 5, "schema")
		sum := sha256.Sum256([]byte(subJWT))
		token := "/findings/0/" + hex.EncodeToString(sum[:8])
		if strings.Contains(out+errs, subJWT) || !strings.Contains(out, token) {
			t.Errorf("a field name from the file reached the diagnostics: %s", out)
		}
	})

	t.Run("usage_and_unbuilt_forms", func(t *testing.T) {
		repo, _ := mkrepo(t, subFiles)
		run := prep(t, repo)
		f := subEnvelope(t, run, "A", "a.json", nil)
		for _, args := range [][]string{
			{"submit", "--run", run, f},
			{"submit", "--run", run, "--pass", "C", f},
			{"packet", "--run", run, "--pass", "A"},
			{"packet", "--run", run, "--out", "x"},
		} {
			if rc, _, _ := do(args...); rc != 2 {
				t.Errorf("%v: exit %d, want 2", args, rc)
			}
		}
		// The critique packet is now implemented. It is refused while a pass is open.
		if rc, _, _ := do("packet", "--run", run, "--critique", "--out", "x"); rc != 4 {
			t.Errorf("packet --critique: exit %d, want 4 (pass-open)", rc)
		}
		rc, out, _ := do("submit", "--run", run, "--critique", f)
		wantRefusal(t, rc, out, 4, "pass-open")
		rc, out, _ = do("submit", "--run", run, "--pass", "A", filepath.Join(t.TempDir(), "none.json"))
		if rc != 3 {
			t.Errorf("an unreadable file: exit %d %s", rc, out)
		}
		rc, out, _ = do("submit", "--run", "run-nope", "--pass", "A", f)
		wantRefusal(t, rc, out, 4, "run-not-found")
	})
}

func TestSealing(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo)
	out := filepath.Join(t.TempDir(), "a-packet.json")
	if rc, o, e := do("packet", "--run", run, "--pass", "A", "--out", out); rc != 0 {
		t.Fatalf("packet A: %d %s %s", rc, o, e)
	}
	var pa struct{ Canary string }
	b, _ := os.ReadFile(out)
	json.Unmarshal(b, &pa)
	if !strings.HasPrefix(pa.Canary, "CANARY-") {
		t.Fatalf("packet A has no canary: %s", b)
	}
	// The same pass gets the same canary again.
	out2 := filepath.Join(t.TempDir(), "a2.json")
	do("packet", "--run", run, "--pass", "A", "--out", out2)
	var pa2 struct{ Canary string }
	b2, _ := os.ReadFile(out2)
	json.Unmarshal(b2, &pa2)
	if pa2.Canary != pa.Canary {
		t.Error("a second packet for pass A has another canary")
	}
	if rc, o, _ := do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil)); rc != 0 {
		t.Fatalf("submit A: %d %s", rc, o)
	}

	t.Run("no_command_returns_the_text_of_a_sealed_pass", func(t *testing.T) {
		outB := filepath.Join(t.TempDir(), "b-packet.json")
		for _, args := range [][]string{{"status", "--run", run}, {"status", "--run", run, "--json"}, {"preview", "--run", run}, {"preview", "--run", run, "--json"},
			{"packet", "--run", run, "--pass", "B", "--out", outB}, {"submit", "--run", run, "--pass", "B", filepath.Join(t.TempDir(), "x")}} {
			_, o, e := do(args...)
			for _, s := range []string{o, e} {
				if strings.Contains(s, "UNIQUE-CLAIM-A") || strings.Contains(s, pa.Canary) {
					t.Errorf("%v shows pass A", args)
				}
			}
		}
		pb, _ := os.ReadFile(outB)
		for _, bad := range []string{pa.Canary, "UNIQUE-CLAIM-A", "A-0001", "R-0001"} {
			if strings.Contains(string(pb), bad) {
				t.Errorf("packet B holds %s", bad)
			}
		}
		var pbd struct{ Canary string }
		json.Unmarshal(pb, &pbd)
		if !strings.HasPrefix(pbd.Canary, "CANARY-") || pbd.Canary == pa.Canary {
			t.Errorf("packet B canary %q", pbd.Canary)
		}
	})

	t.Run("canary_past_the_size_cap_still_fails_the_pass", func(t *testing.T) {
		repo2, _ := mkrepo(t, subFiles)
		run2 := prep(t, repo2)
		outA := filepath.Join(t.TempDir(), "pa.json")
		do("packet", "--run", run2, "--pass", "A", "--out", outA)
		var pk struct{ Canary string }
		b, _ := os.ReadFile(outA)
		json.Unmarshal(b, &pk)
		if rc, o, _ := do("submit", "--run", run2, "--pass", "A", subEnvelope(t, run2, "A", "a.json", nil)); rc != 0 {
			t.Fatalf("submit A: %d %s", rc, o)
		}
		big := subEnvelope(t, run2, "B", "big.json", nil)
		f, _ := os.OpenFile(big, os.O_APPEND|os.O_WRONLY, 0o644)
		f.Write(append(bytes.Repeat([]byte(" "), 6<<20), []byte(pk.Canary)...))
		f.Close()
		rc, o, _ := do("submit", "--run", run2, "--pass", "B", big)
		wantRefusal(t, rc, o, 5, "contamination")
		if st, _ := passState(t, run2, "B"); st != "failed" {
			t.Fatalf("pass B is %s", st)
		}
	})

	t.Run("pass_b_with_the_canary_of_a_fails", func(t *testing.T) {
		f := subEnvelope(t, run, "B", "b.json", func(e map[string]any) {
			e["findings"].([]any)[0].(map[string]any)["claim"] = "copied " + pa.Canary
		})
		rc, o, _ := do("submit", "--run", run, "--pass", "B", f)
		wantRefusal(t, rc, o, 5, "contamination")
		if st, _ := passState(t, run, "B"); st != "failed" {
			t.Fatalf("pass B is %s", st)
		}
		if st, _ := passState(t, run, "A"); st != "sealed" {
			t.Errorf("pass A is %s", st)
		}
		clean := subEnvelope(t, run, "B", "b2.json", nil)
		rc, o, _ = do("submit", "--run", run, "--pass", "B", clean)
		wantRefusal(t, rc, o, 4, "pass-not-open")
		refused := filepath.Join(t.TempDir(), "p")
		rc, o, _ = do("packet", "--run", run, "--pass", "B", "--out", refused)
		wantRefusal(t, rc, o, 4, "pass-not-open")
		if ents, _ := os.ReadDir(filepath.Dir(refused)); len(ents) != 0 {
			t.Error("a refused packet left a file behind")
		}
	})
}

func TestPacketCommand(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo)
	for _, dir := range []string{repo, filepath.Join(repo, "svc")} {
		out := filepath.Join(dir, "packet.json")
		rc, o, _ := do("packet", "--run", run, "--pass", "A", "--out", out)
		wantRefusal(t, rc, o, 3, "inside-target")
		if _, err := os.Stat(out); err == nil {
			t.Errorf("a packet was written inside the target at %s", out)
		}
	}
	_, o0, _ := do("status", "--run", run, "--json")
	runDir := jsonOf(t, o0)["state_dir"].(string)
	for _, name := range []string{"manifest.json", "state.json", "new.json"} {
		rc, o, e := do("packet", "--run", run, "--pass", "A", "--out", filepath.Join(runDir, name))
		wantRefusal(t, rc, o, 3, "inside-run-dir")
		if strings.Contains(e, "audited repository") {
			t.Errorf("the run directory case blames the repository: %s", e)
		}
	}
	if rc, o, _ := do("status", "--run", run, "--json"); rc != 0 {
		t.Fatalf("the run was damaged: %d %s", rc, o)
	}
	alias := filepath.Join(filepath.Dir(repo), "alias")
	os.Symlink(repo, alias)
	rc, o, _ := do("packet", "--run", run, "--pass", "A", "--out", filepath.Join(alias, "p.json"))
	wantRefusal(t, rc, o, 3, "inside-target")
	if _, err := os.Stat(filepath.Join(repo, "p.json")); err == nil {
		t.Error("a packet was written through a link into the target")
	}
	// A dangling link into the target as --out is refused, and nothing is created in the target.
	outside := t.TempDir()
	dangling := filepath.Join(outside, "dangling.json")
	os.Symlink(filepath.Join(repo, "planted.json"), dangling)
	rc, o, _ = do("packet", "--run", run, "--pass", "A", "--out", dangling)
	wantRefusal(t, rc, o, 3, "out-is-link")
	if _, err := os.Lstat(filepath.Join(repo, "planted.json")); err == nil {
		t.Error("a packet was created in the target through a dangling link")
	}
	// An existing file keeps no old mode, and nothing is left beside it.
	old := filepath.Join(outside, "old.json")
	os.WriteFile(old, []byte("old"), 0o644)
	if rc, o, _ := do("packet", "--run", run, "--pass", "A", "--out", old); rc != 0 {
		t.Fatalf("packet over an existing file: %d %s", rc, o)
	}
	if fi, _ := os.Stat(old); fi.Mode().Perm() != 0o600 {
		t.Errorf("an existing --out kept mode %v", fi.Mode().Perm())
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 2 {
		t.Errorf("leftover files beside the packet: %d entries", len(ents))
	}
	// A pass the run does not declare.
	rc, o, _ = do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
	one := strings.TrimSpace(o)
	rc, o, _ = do("packet", "--run", one, "--pass", "B", "--out", filepath.Join(t.TempDir(), "p"))
	wantRefusal(t, rc, o, 4, "pass-not-declared")
	// The packet records its issue and holds no source text.
	out := filepath.Join(t.TempDir(), "p.json")
	if rc, o, _ := do("packet", "--run", one, "--pass", "A", "--out", out); rc != 0 {
		t.Fatalf("packet: %d %s", rc, o)
	}
	b, _ := os.ReadFile(out)
	if strings.Contains(string(b), "models.get") || strings.Contains(string(b), subJWT) {
		t.Error("the packet holds source content")
	}
	if fi, _ := os.Stat(out); fi.Mode().Perm() != 0o600 {
		t.Errorf("packet mode %v", fi.Mode().Perm())
	}
	_, o, _ = do("status", "--run", one, "--json")
	if jsonOf(t, o)["passes"].(map[string]any)["A"].(map[string]any)["packets_issued"] != float64(1) {
		t.Errorf("the issue is not recorded: %s", o)
	}
}

func TestTwoRunsAtOnce(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	r1, r2 := prep(t, repo), prep(t, repo)
	f := subEnvelope(t, r1, "A", "a.json", nil)
	elsewhere := t.TempDir()
	here, _ := os.Getwd()
	os.Chdir(elsewhere)
	defer os.Chdir(here)
	if rc, o, _ := do("submit", "--run", r1, "--pass", "A", f); rc != 0 {
		t.Fatalf("submit: %d %s", rc, o)
	}
	if st, _ := passState(t, r1, "A"); st != "sealed" {
		t.Errorf("first run: %s", st)
	}
	if st, _ := passState(t, r2, "A"); st != "open" {
		t.Errorf("second run: %s", st)
	}
	// An envelope for the first run is not valid for the second.
	rc, o, _ := do("submit", "--run", r2, "--pass", "A", f)
	wantRefusal(t, rc, o, 5, "schema")
}

func TestSubmitEmptyAndMissingPath(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo)
	// Test empty path
	rc, out, errs := do("submit", "--run", run, "--pass", "A", "")
	if rc != exitInput {
		t.Fatalf("empty path: exit %d, want %d", rc, exitInput)
	}
	if out != "" {
		t.Errorf("empty path: stdout should be empty, got %q", out)
	}
	if !strings.Contains(errs, "no file given") {
		t.Errorf("empty path: stderr should contain 'no file given', got %q", errs)
	}
	// Test missing file
	rc, out, errs = do("submit", "--run", run, "--pass", "A", "nonexistent.json")
	if rc != exitInput {
		t.Fatalf("missing file: exit %d, want %d", rc, exitInput)
	}
	if out != "" {
		t.Errorf("missing file: stdout should be empty, got %q", out)
	}
	if !strings.Contains(errs, `"nonexistent.json"`) {
		t.Errorf("missing file: stderr should contain the path in quotes, got %q", errs)
	}
	if !strings.Contains(errs, "no such file") {
		t.Errorf("missing file: stderr should contain 'no such file', got %q", errs)
	}
	// Test empty path with --critique
	rc, out, errs = do("submit", "--run", run, "--pass", "A", "--critique", "")
	if rc != exitInput {
		t.Fatalf("empty path with --critique: exit %d, want %d", rc, exitInput)
	}
	if out != "" {
		t.Errorf("empty path with --critique: stdout should be empty, got %q", out)
	}
	if !strings.Contains(errs, "no file given") {
		t.Errorf("empty path with --critique: stderr should contain 'no file given', got %q", errs)
	}
	// Test missing file with --critique
	rc, out, errs = do("submit", "--run", run, "--pass", "A", "--critique", "nonexistent.json")
	if rc != exitInput {
		t.Fatalf("missing file with --critique: exit %d, want %d", rc, exitInput)
	}
	if out != "" {
		t.Errorf("missing file with --critique: stdout should be empty, got %q", out)
	}
	if !strings.Contains(errs, `"nonexistent.json"`) {
		t.Errorf("missing file with --critique: stderr should contain the path in quotes, got %q", errs)
	}
	if !strings.Contains(errs, "no such file") {
		t.Errorf("missing file with --critique: stderr should contain 'no such file', got %q", errs)
	}
}

// A packet whose file cannot be put in place is not counted: the run must not count a packet the
// operator never got.
func TestPacketRenameFailureIsNotCounted(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo)
	out := filepath.Join(t.TempDir(), "taken")
	if err := os.MkdirAll(filepath.Join(out, "inner"), 0o755); err != nil { // a directory: the rename onto it fails
		t.Fatal(err)
	}
	rc, o, _ := do("packet", "--run", run, "--pass", "A", "--out", out)
	wantRefusal(t, rc, o, 3, "out-not-writable")
	_, o, _ = do("status", "--run", run, "--json")
	if n := jsonOf(t, o)["passes"].(map[string]any)["A"].(map[string]any)["packets_issued"]; n != nil {
		t.Errorf("a packet that was never delivered is counted: packets_issued %v", n)
	}
}
