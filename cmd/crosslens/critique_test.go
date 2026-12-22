package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/schema"
)

// critRun makes a T2 run with both passes sealed. B reports the same defect as A, rated lower.
func critRun(t *testing.T, tier string) string {
	t.Helper()
	repo, _ := mkrepo(t, subFiles)
	rc, out, e := do("prepare", repo, "--ref", "HEAD", "--tier", tier)
	if rc != 0 {
		t.Fatalf("prepare: %d %s %s", rc, out, e)
	}
	run := strings.TrimSpace(out)
	if rc, o, _ := do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil)); rc != 0 {
		t.Fatalf("submit A: %d %s", rc, o)
	}
	if tier == "T2" {
		low := func(e map[string]any) {
			f := e["findings"].([]any)[0].(map[string]any)
			f["bucket"], f["severity"] = "HARDENING", "P3"
		}
		if rc, o, _ := do("submit", "--run", run, "--pass", "B", subEnvelope(t, run, "B", "b.json", low)); rc != 0 {
			t.Fatalf("submit B: %d %s", rc, o)
		}
	}
	return run
}

// receiptOf serves a window on the finding and returns the receipt id.
func receiptOf(t *testing.T, run, finding string) string {
	t.Helper()
	rc, out, e := do("window", "--run", run, "--finding", finding, "--path", "svc/objects.py", "--lines", "1-5")
	if rc != 0 {
		t.Fatalf("window: %d %s %s", rc, out, e)
	}
	return jsonOf(t, out)["receipt"].(string)
}

type obj = map[string]any

func assessment(finding, decision string, receipts []string, extra obj) obj {
	a := obj{"schema": "crosslens.assessment/1", "finding": finding, "decision": decision, "reason": "because",
		"receipts": receipts, "new_bucket": nil, "new_severity": nil, "merge_into": nil, "search_adequacy": nil}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

func critiqueFile(t *testing.T, run string, as ...obj) string {
	t.Helper()
	list := []any{}
	for _, a := range as {
		list = append(list, a)
	}
	b, _ := json.Marshal(obj{"schema": "crosslens.critique/1", "run": run, "reviewer": obj{"kind": "harness", "name": "h", "model": "m"}, "assessments": list})
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func statusOf(t *testing.T, run string) obj {
	t.Helper()
	rc, out, _ := do("status", "--run", run, "--json")
	if rc != 0 {
		t.Fatalf("status: %d %s", rc, out)
	}
	return jsonOf(t, out)
}

func statuses(t *testing.T, run string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, f := range statusOf(t, run)["findings"].([]any) {
		m[f.(obj)["id"].(string)] = f.(obj)["status"].(string)
	}
	return m
}

func TestCritiqueStages(t *testing.T) {
	// A run that asked for T0 has no critique: the commands refuse with code 4.
	run := critRun(t, "T0")
	for _, args := range [][]string{{"reread", "--run", run, "--json"}, {"window", "--run", run, "--finding", "A-0001", "--path", "svc/objects.py", "--lines", "1-2"},
		{"search", "--run", run, "--finding", "A-0001", "--pattern", "models"}} {
		rc, out, _ := do(args...)
		wantRefusal(t, rc, out, 4, "no-critique-at-t0")
	}
	// While a declared pass is open nothing of a sealed pass is readable.
	repo, _ := mkrepo(t, subFiles)
	run = prep(t, repo)
	do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil))
	rc, out, _ := do("reread", "--run", run, "--json")
	wantRefusal(t, rc, out, 4, "pass-open")
	if fs := statusOf(t, run)["findings"].([]any); len(fs) != 0 {
		t.Errorf("status shows %d findings while pass B is open", len(fs))
	}
	rc, out, _ = do("converge", "--run", run)
	wantRefusal(t, rc, out, 4, "pass-open")
	// Usage.
	for _, args := range [][]string{{"reread", "--run", run}, {"window", "--run", run, "--finding", "A-0001", "--path", "x"}, {"window", "--run", run, "--finding", "A-0001", "--path", "x", "--lines", "3"},
		{"search", "--run", run, "--finding", "A-0001"}, {"report", "--run", run}, {"report", "--run", run, "--format", "pdf"}, {"report", "--run", run, "--format", "md", "--fail-on", "P9"}} {
		if rc, _, _ := do(args...); rc != 2 {
			t.Errorf("%v: exit %d, want 2", args, rc)
		}
	}
}

func TestCritiqueFlow(t *testing.T) {
	run := critRun(t, "T2")
	rc, out, _ := do("reread", "--run", run, "--json")
	if rc != 0 {
		t.Fatalf("reread: %d %s", rc, out)
	}
	rr := jsonOf(t, out)
	if m := rr["proposed_matches"].([]any); len(m) != 1 || m[0].([]any)[0] != "A-0001" || m[0].([]any)[1] != "B-0001" {
		t.Errorf("proposed matches %v", m)
	}
	if got := rr["reread"].([]any)[0].(obj)["triggers"]; len(got.([]any)) != 3 {
		t.Errorf("A-0001 triggers %v, want 2 4 6", got)
	}
	// Nothing is confirmed by a proposal.
	for id, st := range statuses(t, run) {
		if st != "candidate" {
			t.Errorf("%s is %s before the critique", id, st)
		}
	}

	// Windows and searches issue receipts and leave a revision each.
	ra, rb := receiptOf(t, run, "A-0001"), receiptOf(t, run, "B-0001")
	rc, out, _ = do("search", "--run", run, "--finding", "A-0001", "--pattern", "models.get", "--pattern", "return record")
	if rc != 0 || jsonOf(t, out)["result_count"].(float64) != 2 {
		t.Fatalf("search: %d %s", rc, out)
	}
	rc, out, _ = do("window", "--run", run, "--finding", "A-0009", "--path", "svc/objects.py", "--lines", "1-2")
	wantRefusal(t, rc, out, 3, "unknown-finding")
	rc, out, _ = do("window", "--run", run, "--finding", "A-0001", "--path", "svc/keys.py", "--lines", "1-1")
	if rc != 0 || strings.Contains(out, subJWT) || !strings.Contains(out, "REDACTED") {
		t.Errorf("a secret was served: %d %s", rc, out)
	}
	rc, out, _ = do("window", "--run", run, "--finding", "A-0001", "--path", ".."+"/x", "--lines", "1-1")
	wantRefusal(t, rc, out, 9, "path-escape")

	// A critique that uses a receipt of the other finding is rejected whole.
	bad := critiqueFile(t, run, assessment("A-0001", "keep", []string{rb}, nil), assessment("B-0001", "merge", []string{rb}, obj{"merge_into": "A-0001"}))
	rc, out, _ = do("submit", "--run", run, "--critique", bad)
	wantRefusal(t, rc, out, 5, "receipt-unbound")
	for id, st := range statuses(t, run) {
		if st != "candidate" {
			t.Errorf("%s is %s after a rejected critique", id, st)
		}
	}

	good := critiqueFile(t, run, assessment("B-0001", "merge", []string{rb}, obj{"merge_into": "A-0001", "reason": "the same missing check"}), assessment("A-0001", "keep", []string{ra}, nil))
	rc, out, _ = do("submit", "--run", run, "--critique", good)
	if rc != 0 {
		t.Fatalf("critique: %d %s", rc, out)
	}
	_, rev := passState(t, run, "A")
	if rc2, out2, _ := do("submit", "--run", run, "--critique", good); rc2 != 0 || out2 != out {
		t.Errorf("a byte-identical critique: %d %s", rc2, out2)
	}
	if _, rev2 := passState(t, run, "A"); rev2 != rev {
		t.Error("a resubmitted critique added a revision")
	}

	rc, out, _ = do("converge", "--run", run)
	if rc != 0 {
		t.Fatalf("converge: %d %s", rc, out)
	}
	if st := statuses(t, run); st["A-0001"] != "confirmed" || st["B-0001"] != "merged" {
		t.Errorf("statuses %v", st)
	}
	_, rev = passState(t, run, "A")
	if rc2, _, _ := do("converge", "--run", run); rc2 != 0 {
		t.Errorf("converge again: %d", rc2)
	}
	if _, rev2 := passState(t, run, "A"); rev2 != rev {
		t.Error("converging again added a revision")
	}

	// The report validates against the published schema, and the exit code follows the precedence.
	outFile := filepath.Join(t.TempDir(), "r.json")
	if rc, o, e := do("report", "--run", run, "--format", "json", "--out", outFile); rc != 0 {
		t.Fatalf("report: %d %s %s", rc, o, e)
	}
	b, _ := os.ReadFile(outFile)
	if errs, err := schema.ValidateReport(b); err != nil || len(errs) > 0 {
		t.Errorf("the report breaks the schema: %v %v", errs, err)
	}
	// --compare embeds the marks and refuses a file that is missing or not a report.
	if rc, html, _ := do("report", "--run", run, "--format", "html", "--compare", outFile); rc != 0 || !strings.Contains(html, `id="compare-data"`) {
		t.Fatalf("compare: exit %d, compare-data present %v", rc, strings.Contains(html, `id="compare-data"`))
	} else {
		start := strings.Index(html, `id="compare-data" type="application/json">`) + len(`id="compare-data" type="application/json">`)
		var marks struct {
			New   []string `json:"new"`
			Fixed []string `json:"fixed"`
		}
		end := start + strings.Index(html[start:], "</script>")
		if err := json.Unmarshal([]byte(html[start:end]), &marks); err != nil {
			t.Fatalf("compare marks: %v", err)
		}
		if len(marks.New) != 0 || len(marks.Fixed) != 0 {
			t.Errorf("a report compared with itself has new %v fixed %v", marks.New, marks.Fixed)
		}
	}
	rc, out, _ = do("report", "--run", run, "--format", "html", "--compare", filepath.Join(t.TempDir(), "missing.json"))
	wantRefusal(t, rc, out, 3, "compare-unreadable")
	for _, body := range []string{`{"schema":"other/1"}`, "not json"} {
		bad := filepath.Join(t.TempDir(), "bad.json")
		if err := os.WriteFile(bad, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		rc, out, _ = do("report", "--run", run, "--format", "html", "--compare", bad)
		wantRefusal(t, rc, out, 3, "compare-not-report")
	}
	var rep struct {
		RunStatus string `json:"run_status"`
		Findings  []struct{ ID, Status string }
		Groups    []struct {
			Target  string
			Members []string
		}
		Conflicts []struct {
			Field          string
			ShownValue     string `json:"shown_value"`
			ResolutionRule string `json:"resolution_rule"`
		}
	}
	json.Unmarshal(b, &rep)
	if rep.RunStatus != "complete" || len(rep.Groups) != 1 || len(rep.Conflicts) != 2 || rep.Conflicts[0].ResolutionRule != "conservative-severity" || rep.Conflicts[0].ShownValue != "P3" {
		t.Errorf("report: %+v", rep)
	}
	for _, c := range []struct {
		failOn string
		want   int
	}{{"", 0}, {"P0", 0}, {"P1", 8}, {"P3", 8}} {
		args := []string{"report", "--run", run, "--format", "md"}
		if c.failOn != "" {
			args = append(args, "--fail-on", c.failOn)
		}
		if rc, _, _ := do(args...); rc != c.want {
			t.Errorf("--fail-on %q: exit %d, want %d", c.failOn, rc, c.want)
		}
	}
	// The report is never written inside the target.
	repo := strings.TrimSuffix(statusOf(t, run)["manifest"].(obj)["repo"].(string), "/")
	rc, out, _ = do("report", "--run", run, "--format", "json", "--out", filepath.Join(repo, "r.json"))
	wantRefusal(t, rc, out, 3, "inside-target")
	if _, err := os.Stat(filepath.Join(repo, "r.json")); err == nil {
		t.Error("a report was written inside the target")
	}
	if rc, out, _ := do("report", "--run", run, "--format", "sarif"); rc != 0 || !strings.Contains(out, `"version": "2.1.0"`) {
		t.Errorf("sarif: exit %d, want 0 and a SARIF 2.1.0 log", rc)
	}
}

func TestCritiqueMergeTargetDiagnostics(t *testing.T) {
	run := critRun(t, "T2")
	ra, rb := receiptOf(t, run, "A-0001"), receiptOf(t, run, "B-0001")
	bad := critiqueFile(t, run,
		assessment("A-0001", "merge", []string{ra}, obj{"merge_into": "A-0001"}),
		assessment("B-0001", "merge", []string{rb}, obj{"merge_into": "A-0001"}),
	)
	rc, out, stderr := do("submit", "--run", run, "--critique", bad)
	if rc != 5 {
		t.Fatalf("submit: exit %d, stdout %s, stderr %s", rc, out, stderr)
	}
	errs := jsonOf(t, out)["errors"].([]any)
	if len(errs) != 2 {
		t.Fatalf("errors %s", out)
	}
	for _, want := range []string{
		"finding A-0001 cannot merge into A-0001: target must be a different finding",
		"finding B-0001 cannot merge into A-0001: target must be confirmed, got candidate",
	} {
		if !strings.Contains(out, want) || !strings.Contains(stderr, want) {
			t.Errorf("diagnostic missing %q: stdout %s stderr %s", want, out, stderr)
		}
	}
	for id, status := range statuses(t, run) {
		if status != "candidate" {
			t.Errorf("%s is %s after rejected critique", id, status)
		}
	}
}

func TestConvergeNeedsTheCritique(t *testing.T) {
	run := critRun(t, "T1")
	rc, out, _ := do("converge", "--run", run)
	wantRefusal(t, rc, out, 4, "assessments-outstanding")
	rc, out, _ = do("report", "--run", run, "--format", "md")
	wantRefusal(t, rc, out, 4, "not-converged")
	// The operator's explicit downgrade: partial, every finding unadjudicated, nothing confirmed.
	if rc, _, _ := do("converge", "--run", run, "--without-critique"); rc != 7 {
		t.Fatalf("converge --without-critique: exit %d, want 7", rc)
	}
	for id, st := range statuses(t, run) {
		if st != "unadjudicated" {
			t.Errorf("%s is %s", id, st)
		}
	}
	rc, o, _ := do("report", "--run", run, "--format", "md")
	if rc != 7 || !strings.HasPrefix(o, "Single-pass audit.") || !strings.Contains(strings.SplitN(o, "\n", 2)[0], "Requested T1, reached T0") {
		t.Errorf("report: exit %d, first line %q", rc, strings.SplitN(o, "\n", 2)[0])
	}
}

func TestTrueT0(t *testing.T) {
	run := critRun(t, "T0")
	if rc, _, _ := do("converge", "--run", run); rc != 0 {
		t.Fatalf("converge: %d", rc)
	}
	if st := statusOf(t, run); st["run_status"] != "complete" {
		t.Errorf("run status %v", st["run_status"])
	}
	rc, o, _ := do("report", "--run", run, "--format", "md", "--fail-on", "P1")
	if rc != 8 || !strings.HasPrefix(o, "Single-pass audit.") || strings.Contains(strings.SplitN(o, "\n", 2)[0], "Requested") {
		t.Errorf("report: exit %d, first line %q", rc, strings.SplitN(o, "\n", 2)[0])
	}
}

// Exit 6 belongs to the command that reached the limit. Later commands say 7, and the JSON keeps
// run_status, limit_reached and threshold_exceeded apart.
func TestPrecedence(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo)
	if rc, o, _ := do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil)); rc != 0 {
		t.Fatalf("submit A: %d %s", rc, o)
	}
	bad := subEnvelope(t, run, "B", "b.json", func(e map[string]any) {
		e["findings"].([]any)[0].(map[string]any)["source_spans"].([]any)[0].(map[string]any)["anchor"] = "not in the span at all"
	})
	for i := 1; i <= 5; i++ {
		want := 5
		if i == 5 {
			want = 6
		}
		if rc, _, _ := do("submit", "--run", run, "--pass", "B", bad); rc != want {
			t.Fatalf("rejection %d: exit %d, want %d", i, rc, want)
		}
	}
	ra := receiptOf(t, run, "A-0001")
	if rc, o, _ := do("submit", "--run", run, "--critique", critiqueFile(t, run, assessment("A-0001", "keep", []string{ra}, nil))); rc != 0 {
		t.Fatalf("critique: %d %s", rc, o)
	}
	if rc, _, _ := do("converge", "--run", run); rc != 7 {
		t.Fatalf("converge: want 7, got %d", rc)
	}
	rc, out, _ := do("report", "--run", run, "--format", "json", "--fail-on", "P1")
	if rc != 7 {
		t.Fatalf("report: want 7 (not 6, not 8), got %d", rc)
	}
	m := jsonOf(t, out)
	if m["run_status"] != "partial" || m["limit_reached"] != true || m["threshold_exceeded"] != true {
		t.Errorf("run_status %v, limit_reached %v, threshold_exceeded %v", m["run_status"], m["limit_reached"], m["threshold_exceeded"])
	}
	rc, out, _ = do("report", "--run", run, "--format", "md")
	if first := strings.SplitN(out, "\n", 2)[0]; rc != 7 || !strings.Contains(first, "Single reviewer with a recorded re-read") || !strings.Contains(first, "Requested T2, reached T1") {
		t.Errorf("first line %q (exit %d)", first, rc)
	}
}

func TestAbandon(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo)
	do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil))
	rc, out, _ := do("abandon", "--run", run, "--pass", "A")
	wantRefusal(t, rc, out, 4, "pass-sealed")
	if rc, _, _ := do("abandon", "--run", run, "--pass", "B"); rc != 0 {
		t.Errorf("abandon B: %d", rc)
	}
	if st, _ := passState(t, run, "B"); st != "abandoned" {
		t.Errorf("pass B is %s", st)
	}
	rc, out, _ = do("submit", "--run", run, "--pass", "B", subEnvelope(t, run, "B", "b.json", nil))
	wantRefusal(t, rc, out, 4, "pass-not-open")
	if rc, _, _ := do("abandon", "--run", run); rc != 0 {
		t.Errorf("abandon the run: %d", rc)
	}
	if statusOf(t, run)["run_status"] != "abandoned" {
		t.Error("the run is not abandoned")
	}
	rc, out, _ = do("converge", "--run", run)
	wantRefusal(t, rc, out, 4, "run-abandoned")
}

// Run state keeps no raw secret: a critique reason and a search pattern are redacted before they are
// stored, and a guess at a secret is not confirmed by a count.
func TestStateKeepsNoRawSecret(t *testing.T) {
	run := critRun(t, "T1")
	for _, pat := range []string{subJWT, subJWT[:12]} {
		rc, out, _ := do("search", "--run", run, "--finding", "A-0001", "--pattern", pat, "--pattern", "models")
		wantRefusal(t, rc, out, 3, "pattern-overlaps-secret")
		if strings.Contains(out, "result_count") || strings.Contains(out, pat) {
			t.Errorf("the refusal gives a count or echoes the pattern: %s", out)
		}
	}
	fresh := "gh" + "p_" + strings.Repeat("Ab1", 12) // a token shape that is not in the repository
	if rc, out, _ := do("search", "--run", run, "--finding", "A-0001", "--pattern", fresh); rc != 0 || strings.Contains(out, fresh) {
		t.Fatalf("search for a fresh shape: %d %s", rc, out)
	}
	r := receiptOf(t, run, "A-0001")
	reason := "the key " + subJWT + " is in the file"
	reason += " and it starts " + subJWT[:14] + "..."
	f := critiqueFile(t, run, assessment("A-0001", "keep", []string{r}, obj{"reason": reason}))
	if rc, o, _ := do("submit", "--run", run, "--critique", f); rc != 0 {
		t.Fatalf("critique: %d %s", rc, o)
	}
	if all := tree(t, filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run)); strings.Contains(all, subJWT[:12]) || strings.Contains(all, fresh[:12]) {
		t.Error("the state directory holds a raw secret, its leading part or a secret-shaped pattern")
	}
}

// A converged run is unchanged: window, search and a critique file are the wrong stage.
func TestConvergedRunIsUnchanged(t *testing.T) {
	run := critRun(t, "T1")
	if rc, _, _ := do("converge", "--run", run, "--without-critique"); rc != 7 {
		t.Fatalf("converge: %d", rc)
	}
	for _, args := range [][]string{
		{"window", "--run", run, "--finding", "A-0001", "--path", "svc/objects.py", "--lines", "1-2"},
		{"search", "--run", run, "--finding", "A-0001", "--pattern", "models"},
		{"submit", "--run", run, "--critique", critiqueFile(t, run, assessment("A-0001", "drop", []string{"R-0001"}, nil))},
	} {
		rc, out, _ := do(args...)
		wantRefusal(t, rc, out, 4, "run-converged")
	}
	if rc, _, _ := do("converge", "--run", run); rc != 7 {
		t.Errorf("converging again: %d", rc)
	}
}

func TestStatusThreshold(t *testing.T) {
	run := critRun(t, "T0")
	do("converge", "--run", run)
	for _, c := range []struct {
		failOn string
		want   bool
	}{{"", false}, {"P0", false}, {"P1", true}} {
		args := []string{"status", "--run", run, "--json"}
		if c.failOn != "" {
			args = append(args, "--fail-on", c.failOn)
		}
		if got := statusOf2(t, args)["threshold_exceeded"]; got != c.want {
			t.Errorf("--fail-on %q: threshold_exceeded %v", c.failOn, got)
		}
	}
}

func statusOf2(t *testing.T, args []string) obj {
	t.Helper()
	rc, out, _ := do(args...)
	if rc != 0 {
		t.Fatalf("%v: %d %s", args, rc, out)
	}
	return jsonOf(t, out)
}

// A password that is the word of the marker ("REDACTED") must not hang a window or a critique.
func TestMarkerWordPasswordTerminates(t *testing.T) {
	files := map[string]string{}
	for k, v := range subFiles {
		files[k] = v
	}
	files["README.md"] = "dsn = postgres://admin:REDACTED" + "@db.test/x\n"
	repo, _ := mkrepo(t, files)
	rc, out, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T1")
	if rc != 0 {
		t.Fatalf("prepare: %d %s", rc, out)
	}
	run := strings.TrimSpace(out)
	do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil))
	done := make(chan string, 1)
	go func() {
		_, o, _ := do("window", "--run", run, "--finding", "A-0001", "--path", "README.md", "--lines", "1-1")
		done <- o
	}()
	select {
	case o := <-done:
		if strings.Contains(o, "REDACTED@") {
			t.Errorf("the password is served: %s", o)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("window did not return")
	}
	r := receiptOf(t, run, "A-0001")
	f := critiqueFile(t, run, assessment("A-0001", "keep", []string{r}, obj{"reason": "the dsn has the password REDACTED in it"}))
	ch := make(chan int, 1)
	go func() { rc, _, _ := do("submit", "--run", run, "--critique", f); ch <- rc }()
	select {
	case rc := <-ch:
		if rc != 0 {
			t.Errorf("critique: exit %d", rc)
		}
		// The stored reason holds one marker, not a garbled or nested one.
		all := tree(t, filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run))
		if !strings.Contains(all, "the dsn has the password { secret removed } in it") || strings.Contains(all, "{{") {
			t.Errorf("the stored reason is not one clean marker")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("submit --critique did not return")
	}
}

// The report command renders SARIF with the scrubber that learned the snapshot. submit already
// masks what it stores, so the run is given a raw learned value through the state writer itself
// (a committed revision, as any command makes one), and the SARIF must mask it where a fresh
// scrubber would not know it: the password has no shape of its own outside the URL.
func TestReportSarifUsesTheLearnedScrubber(t *testing.T) {
	const pw = "Qx7vLm2pRt9wZk4n"
	files := map[string]string{}
	for k, v := range subFiles {
		files[k] = v
	}
	files["README.md"] = "dsn = postgres://admin:" + pw + "@" + "db.test/x\n"
	repo, _ := mkrepo(t, files)
	rc, out, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
	if rc != 0 {
		t.Fatalf("prepare: %d %s", rc, out)
	}
	run := strings.TrimSpace(out)
	if rc, o, _ := do("submit", "--run", run, "--pass", "A", subEnvelope(t, run, "A", "a.json", nil)); rc != 0 {
		t.Fatalf("submit A: %d %s", rc, o)
	}
	if rc, o, _ := do("converge", "--run", run); rc != 0 {
		t.Fatalf("converge: %d %s", rc, o)
	}
	dir, err := state.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	r, err := state.Open(dir, run)
	if err != nil {
		t.Fatal(err)
	}
	err = r.Update("test", func(tx *state.Tx) error {
		for _, name := range []string{passFile("A"), convergedFile} {
			b, err := tx.Read(name)
			if err != nil {
				return err
			}
			b = bytes.ReplaceAll(b, []byte("UNIQUE-CLAIM-A"), []byte("the password is "+pw+" in the readme"))
			if err := tx.Write(name, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("giving the run a raw learned value: %v", err)
	}
	rc, doc, e := do("report", "--run", run, "--format", "sarif")
	if rc != 0 {
		t.Fatalf("report: %d %s", rc, e)
	}
	if strings.Contains(doc, pw) {
		t.Errorf("the SARIF holds the learned value:\n%s", doc)
	}
	if !strings.Contains(doc, "{REDACTED-") {
		t.Errorf("the SARIF holds no redaction marker:\n%s", doc)
	}
}

func TestRereadSecurityEvidenceAndCritiqueImpactLimit(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	rc, out, errText := do("prepare", repo, "--ref", "HEAD", "--tier", "T1", "--lens", "A=security")
	if rc != 0 {
		t.Fatalf("prepare: %d %s %s", rc, out, errText)
	}
	run := strings.TrimSpace(out)
	file := subEnvelope(t, run, "A", "security.json", func(e obj) {
		e["lens"] = "security"
		f := e["findings"].([]any)[0].(obj)
		delete(f, "severity")
		f["security_evidence"] = obj{
			"verdict": "confirmed", "likelihood": "low", "impact": "low", "severity": "low",
			"boundary": obj{
				"actor": "Fixture reader", "input": "Synthetic sample selection",
				"control": "Fixture read policy", "boundary_crossed": "Fixture reader to sample catalogue",
				"affected_resource": "One synthetic sample title", "result": "A synthetic title is visible",
			},
		}
		lead := subFinding("A-0002", "Fixture configuration needs owner observation")
		delete(lead, "severity")
		lead["security_evidence"] = obj{"verdict": "needs_validation", "unseen_fact": "Whether the fixture opt-in is enabled", "owner_check": "Read the sample setting"}
		e["findings"] = append(e["findings"].([]any), lead)
	})
	if rc, out, errText := do("submit", "--run", run, "--pass", "A", file); rc != 0 {
		t.Fatalf("submit: %d %s %s", rc, out, errText)
	}
	rc, out, errText = do("reread", "--run", run, "--json")
	if rc != 0 {
		t.Fatalf("reread: %d %s %s", rc, out, errText)
	}
	worklist := jsonOf(t, out)["reread"].([]any)
	confirmed := worklist[0].(obj)["security_evidence"].(obj)
	lead := worklist[1].(obj)
	if confirmed["verdict"] != "confirmed" || confirmed["impact"] != "low" ||
		lead["security_evidence"].(obj)["verdict"] != "needs_validation" {
		t.Fatalf("security evidence missing from worklist: %v", worklist)
	}
	if _, ok := lead["severity"]; ok {
		t.Fatalf("needs_validation worklist row has a severity: %v", lead)
	}

	receipt := receiptOf(t, run, "A-0001")
	send := func(priority string) (int, string) {
		p := critiqueFile(t, run, assessment("A-0001", "rebucket", []string{receipt},
			obj{"new_bucket": "CONFIG_HAZARD", "new_severity": priority}))
		rc, out, _ := do("submit", "--run", run, "--critique", p)
		return rc, out
	}
	rc, out = send("P0")
	wantRefusal(t, rc, out, 5, "assessment-transition")
	if !strings.Contains(out, "security-impact") {
		t.Fatalf("expected security-impact refusal: %s", out)
	}
	if rc, out := send("P3"); rc != 0 {
		t.Fatalf("rebucket at the impact ceiling: %d %s", rc, out)
	}
}
