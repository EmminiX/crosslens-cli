package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// repoFile is a path inside the repository, from this package directory.
func repoFile(parts ...string) string {
	return filepath.Join(append([]string{"..", ".."}, parts...)...)
}

var (
	scoreOnce sync.Once
	scoreBin  string
	scoreErr  error
)

// The executable is shared across tests, so its lifetime is the package test run.
func TestMain(m *testing.M) {
	status := m.Run()
	if scoreBin != "" {
		if err := os.RemoveAll(filepath.Dir(scoreBin)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 1
		}
	}
	os.Exit(status)
}

// scorer builds the scoring tool from this tree once and returns a Scorer that runs it against the
// oracle, so a record's claim is replayed by the same rule the report checks use.
func scorer(t *testing.T) Scorer {
	t.Helper()
	scoreOnce.Do(func() {
		dir, err := os.MkdirTemp("", "crosslens-score-")
		if err != nil {
			scoreErr = err
			return
		}
		scoreBin = filepath.Join(dir, "score")
		if out, err := exec.Command("go", "build", "-o", scoreBin, repoFile("tools", "score")).CombinedOutput(); err != nil {
			scoreErr = &exec.ExitError{Stderr: out}
		}
	})
	if scoreErr != nil {
		t.Fatalf("cannot build the scoring tool: %v", scoreErr)
	}
	return func(report []byte) (Score, error) {
		f := filepath.Join(t.TempDir(), "report.json")
		if err := os.WriteFile(f, report, 0o600); err != nil {
			return Score{}, err
		}
		// Exit 1 means the report has scoring problems; the JSON is still on stdout.
		out, err := exec.Command(scoreBin, "--report", f, "--expected", repoFile("fixtures", "expected.json"), "--json").Output()
		var s Score
		if jerr := json.Unmarshal(out, &s); jerr != nil {
			return s, err
		}
		return s, nil
	}
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// repo is a throwaway repository root holding one record and its evidence.
type repo struct {
	root string
	rec  map[string]any
}

func (r *repo) write(t *testing.T, rel string, b []byte) {
	t.Helper()
	p := filepath.Join(r.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// goodRepo writes a record for claude-code on linux whose evidence is the stored report fixture, a
// transcript that names the run, and the scorer's own output for that report.
func goodRepo(t *testing.T) *repo {
	t.Helper()
	report, err := os.ReadFile("testdata/report.json")
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{root: t.TempDir()}
	score, err := scorer(t)(report)
	if err != nil {
		t.Fatal(err)
	}
	scoreJSON, _ := json.Marshal(score)
	transcript := []byte("> /crosslens audit the fixture repository\nrun run-0001 prepared\nsubmit: sealed\n")
	dir := "compat/evidence/claude-code-linux/"
	r.write(t, dir+"transcript.txt", transcript)
	r.write(t, dir+"report.json", report)
	r.write(t, dir+"score.json", scoreJSON)
	r.rec = map[string]any{
		"schema": "crosslens.compat.harness/1", "surface": "claude-code", "platform": "linux",
		"surface_version": "2.1.4", "crosslens_version": "0.1.0", "date": "2026-10-09", "run": "run-0001",
		"install_root": ".claude/skills/crosslens", "invocation": "/crosslens audit the fixture repository",
		"submitted_by": "model", "author_role": "implementer", "evidence_reviewer_role": "reviewer",
		"bundle_digest": "sha256:" + strings.Repeat("0", 64), "vendor_default_skills": []string{}, "notes": []string{},
		"evidence": []map[string]string{
			{"path": dir + "transcript.txt", "kind": "transcript", "sha256": sha(transcript)},
			{"path": dir + "report.json", "kind": "report", "sha256": sha(report)},
			{"path": dir + "score.json", "kind": "scorer-output", "sha256": sha(scoreJSON)},
		},
		"checks": map[string]any{
			"W1": map[string]any{"passed": true}, "W2": map[string]any{"passed": true}, "W3": map[string]any{"passed": true},
			"W4": map[string]any{"passed": true, "planted_p1": 3, "decoys_confirmed": 0},
		},
	}
	return r
}

func (r *repo) verify(t *testing.T) []string {
	t.Helper()
	root, err := os.OpenRoot(r.root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b, _ := json.Marshal(r.rec)
	return VerifyRecord(root, r.rec["surface"].(string)+"-"+r.rec["platform"].(string)+".json", b, scorer(t))
}

func wantCode(t *testing.T, got []string, code string) {
	t.Helper()
	if len(got) == 0 {
		t.Fatalf("a record that should fail %s passed", code)
	}
	for _, p := range got {
		if strings.HasPrefix(p, code+":") {
			return
		}
	}
	t.Fatalf("problems %v, want one with code %s", got, code)
}

func TestRecords(t *testing.T) {
	t.Run("good_record_is_silent", func(t *testing.T) {
		if p := goodRepo(t).verify(t); len(p) != 0 {
			t.Fatalf("good record flagged: %v", p)
		}
	})
	t.Run("wrong_evidence_digest", func(t *testing.T) {
		r := goodRepo(t)
		r.rec["evidence"].([]map[string]string)[1]["sha256"] = strings.Repeat("a", 64)
		wantCode(t, r.verify(t), "evidence-digest")
	})
	t.Run("evidence_edited_after_recording", func(t *testing.T) {
		r := goodRepo(t)
		r.write(t, "compat/evidence/claude-code-linux/transcript.txt", []byte("edited\n"))
		wantCode(t, r.verify(t), "evidence-digest")
	})
	t.Run("missing_evidence_file", func(t *testing.T) {
		r := goodRepo(t)
		os.Remove(filepath.Join(r.root, "compat/evidence/claude-code-linux/score.json"))
		wantCode(t, r.verify(t), "evidence-missing")
	})
	t.Run("evidence_over_the_cap", func(t *testing.T) {
		r := goodRepo(t)
		r.write(t, "compat/evidence/claude-code-linux/transcript.txt", make([]byte, maxEvidenceBytes+1))
		got := r.verify(t)
		wantCode(t, got, "evidence-missing")
		if !strings.Contains(strings.Join(got, "\n"), "larger than 16777216 bytes") {
			t.Fatalf("problems %v, want the size-cap message", got)
		}
	})
	t.Run("evidence_exactly_at_the_cap", func(t *testing.T) {
		r := goodRepo(t)
		r.write(t, "compat/evidence/claude-code-linux/transcript.txt", make([]byte, maxEvidenceBytes))
		got := r.verify(t)
		wantCode(t, got, "evidence-digest")
		if strings.Contains(strings.Join(got, "\n"), "larger than") {
			t.Fatalf("a file of exactly the cap was refused: %v", got)
		}
	})
	t.Run("score_mismatch", func(t *testing.T) {
		// The stored report finds three P1 items and every digest matches. The record claims two: only
		// the replayed score can catch it.
		r := goodRepo(t)
		r.rec["checks"].(map[string]any)["W4"] = map[string]any{"passed": true, "planted_p1": 2, "decoys_confirmed": 0}
		wantCode(t, r.verify(t), "score-mismatch")
	})
	t.Run("score_mismatch_report_does_not_find_p1", func(t *testing.T) {
		// A report that finds nothing, stored honestly with right digests, cannot back a pass.
		r := goodRepo(t)
		empty, _ := os.ReadFile(repoFile("schemas", "examples", "report.valid.json"))
		r.write(t, "compat/evidence/claude-code-linux/report.json", empty)
		r.rec["evidence"].([]map[string]string)[1]["sha256"] = sha(empty)
		wantCode(t, r.verify(t), "score-mismatch")
	})
	t.Run("no_evidence_reviewer", func(t *testing.T) {
		r := goodRepo(t)
		r.rec["evidence_reviewer_role"] = "  "
		wantCode(t, r.verify(t), "reviewer")
	})
	t.Run("reviewer_is_the_author", func(t *testing.T) {
		r := goodRepo(t)
		r.rec["evidence_reviewer_role"] = "Implementer"
		wantCode(t, r.verify(t), "reviewer")
	})
	t.Run("run_id_not_in_transcript", func(t *testing.T) {
		r := goodRepo(t)
		tr := []byte("run run-00011 prepared\n")
		r.write(t, "compat/evidence/claude-code-linux/transcript.txt", tr)
		r.rec["evidence"].([]map[string]string)[0]["sha256"] = sha(tr)
		wantCode(t, r.verify(t), "run-id")
	})
	t.Run("run_id_differs_from_report", func(t *testing.T) {
		r := goodRepo(t)
		r.rec["run"] = "run-0002"
		tr := []byte("run run-0002 prepared\n")
		r.write(t, "compat/evidence/claude-code-linux/transcript.txt", tr)
		r.rec["evidence"].([]map[string]string)[0]["sha256"] = sha(tr)
		wantCode(t, r.verify(t), "run-id")
	})
	t.Run("stored_status_breaks_schema", func(t *testing.T) {
		r := goodRepo(t)
		r.rec["status"] = "verified"
		wantCode(t, r.verify(t), "record-schema")
	})
	t.Run("evidence_outside_its_directory", func(t *testing.T) {
		r := goodRepo(t)
		r.rec["evidence"].([]map[string]string)[0]["path"] = "compat/evidence/other/transcript.txt"
		wantCode(t, r.verify(t), "evidence-path")
	})
	t.Run("evidence_link_leaving_the_tree", func(t *testing.T) {
		r := goodRepo(t)
		outside := filepath.Join(t.TempDir(), "x")
		os.WriteFile(outside, []byte("x"), 0o644)
		p := filepath.Join(r.root, "compat/evidence/claude-code-linux/transcript.txt")
		os.Remove(p)
		if err := os.Symlink(outside, p); err != nil {
			t.Skip(err)
		}
		wantCode(t, r.verify(t), "evidence-missing")
	})
}

func TestDerive(t *testing.T) {
	rec := func(mod func(*Record)) []Record {
		r := Record{Schema: "crosslens.compat.harness/1", Surface: "claude-code", Platform: "linux", CrosslensVersion: "0.1.3",
			AuthorRole: "implementer", EvidenceReviewerRole: "reviewer", Evidence: []Evidence{{}},
			Checks: map[string]Check{"W1": {Passed: true}, "W2": {Passed: true}, "W3": {Passed: true}, "W4": {Passed: true}}}
		if mod != nil {
			mod(&r)
		}
		return []Record{r}
	}
	cases := map[string]struct {
		recs []Record
		want string
	}{
		"no_record":           {nil, StatusUnverified},
		"all_four":            {rec(nil), StatusVerified},
		"install_only":        {rec(func(r *Record) { r.Checks["W2"] = Check{} }), StatusInstallVerified},
		"w1_failed":           {rec(func(r *Record) { r.Checks["W1"] = Check{} }), StatusUnverified},
		"other_minor_ignored": {rec(func(r *Record) { r.CrosslensVersion = "0.2.0" }), StatusUnverified},
		"other_platform":      {rec(func(r *Record) { r.Platform = "macos" }), StatusUnverified},
		"reviewer_missing":    {rec(func(r *Record) { r.EvidenceReviewerRole = "" }), StatusUnverified},
		"reviewer_is_author":  {rec(func(r *Record) { r.EvidenceReviewerRole = "implementer" }), StatusUnverified},
		"no_evidence":         {rec(func(r *Record) { r.Evidence = nil }), StatusUnverified},
		"api_install_not_a_tier": {rec(func(r *Record) {
			r.Schema = "crosslens.compat.api/1"
			r.Checks = map[string]Check{"A1": {Passed: true}}
		}), StatusUnverified},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Derive(tc.recs, "claude-code", "linux", "0.1"); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

// A test-only record, with evidence of the shape a real macOS install run leaves, proves the
// install-verified derivation for Kimi Code without a public claim: no record for Kimi Code ships
// under compat/ until the licence holder's real doctor run is committed.
func TestKimiInstallVerifiedFixture(t *testing.T) {
	dir := repoFile("internal", "bundle", "testdata", "kimi-fixture")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b, err := os.ReadFile(filepath.Join(dir, "kimi-macos.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range VerifyRecord(root, "kimi-macos.json", b, scorer(t)) {
		t.Error(p)
	}
	rec, err := ParseRecord(b)
	if err != nil {
		t.Fatal(err)
	}
	// The committed record, from a real install on macOS, derives install-verified there only.
	shipped, err := LoadRecords(os.DirFS(repoFile()), "compat/records")
	if err != nil {
		t.Fatal(err)
	}
	if st := Derive(shipped, "kimi", "macos", Series); st != StatusInstallVerified {
		t.Fatalf("shipped kimi macos derived %q", st)
	}
	if st := Derive(shipped, "kimi", "linux", Series); st != StatusUnverified {
		t.Fatalf("shipped kimi linux derived %q", st)
	}
	rec.Platform = Platform() // the fixture stands for the host the test runs on
	if st := Derive([]Record{rec}, "kimi", Platform(), Series); st != StatusInstallVerified {
		t.Fatalf("derived %q", st)
	}
	clearConfigDirs(t)
	o := Options{Harness: "kimi", Home: t.TempDir(), Detect: fixed("2.1.1\n")}
	if d := Doctor(o, []Record{rec}); d.Status != StatusInstallVerified || d.LiveSession {
		t.Fatalf("doctor: %+v", d)
	}
	want := "| Kimi Code | " + Platform() + " | install verified, not yet run in a live session | 2.1.1 | 2026-10-11 |"
	if tab := Table([]Record{rec}, Series); !strings.Contains(tab, want) {
		t.Fatalf("row %q missing:\n%s", want, tab)
	}
}
