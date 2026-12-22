package render

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/converge"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/schema"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// h07 is the finding of the H-07 fixture: Markdown links, HTML and terminal escape sequences in
// its title and claim.
func h07(t *testing.T) pass.StoredFinding {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "submissions", "h07-escape.json"))
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Findings []pass.StoredFinding `json:"findings"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatal(err)
	}
	f := env.Findings[0]
	f.Status, f.PolicySeverity, f.ProofReceipts, f.Fingerprint, f.EvidenceDigest = "confirmed", f.Severity, []string{}, strings.Repeat("a", 64), strings.Repeat("b", 64)
	return f
}

func input(t *testing.T, f pass.StoredFinding, tier string) Input {
	t.Helper()
	m := state.Manifest{Tool: "0.1.0-dev", Run: "run-1", Tier: tier, Passes: []string{"A"}, Lenses: map[string]string{"A": "contract"}, Policy: "sha256:" + strings.Repeat("c", 64)}
	m.Digest, m.Commit = "sha256:"+strings.Repeat("d", 64), strings.Repeat("e", 40)
	m.Selected = []snapshot.File{{Path: "service/passwords.py", Size: 10, SHA256: strings.Repeat("f", 64)}}
	m.Excluded = []snapshot.Excluded{{Path: "docs/ctl\x1b[31m\nname.md", Reason: "binary", Class: "policy", Size: 3}}
	sp := &pass.StoredPass{Pass: "A", Reviewer: json.RawMessage(`{"kind":"harness","name":"h","model":"m"}`), Findings: []pass.StoredFinding{f}}
	sp.Coverage = nil
	return Input{Manifest: m, Passes: map[string]*pass.StoredPass{"A": sp}, PassStates: map[string]state.PassState{"A": {State: "sealed"}},
		Result: converge.Result{Schema: "crosslens.converged/1", ReachedTier: tier, RunStatus: "complete", Adjudicated: true, Findings: []pass.StoredFinding{f}}}
}

// H-07: a finding whose text holds Markdown links, HTML and terminal escapes is escaped in every format.
func TestEscape(t *testing.T) {
	f := h07(t)
	rep := Build(input(t, f, "T1"))
	var s redact.Scrubber

	t.Run("H07_markdown", func(t *testing.T) {
		md := rep.Markdown(&s)
		for _, bad := range []string{"<b>", "<script", "<img", "](", "\x1b", "\x07", "\n#### [click"} {
			if strings.Contains(md, bad) {
				t.Errorf("the Markdown holds %q", bad)
			}
		}
		for _, want := range []string{"&lt;script&gt;", "\\[click here\\]\\(https&#58;//example.org/x\\)", "\\u{001b}", "&lt;img src=x onerror=alert\\(1\\)&gt;"} {
			if !strings.Contains(md, want) {
				t.Errorf("the Markdown lacks %q", want)
			}
		}
		// A path with a control character and a line break is escaped too, and breaks no line.
		if !strings.Contains(md, "`docs/ctl\\u{001b}[31m name.md`") {
			t.Error("the excluded path is not escaped")
		}
		if !strings.HasPrefix(md, TierSentence["T1"]+"\n") {
			t.Errorf("the first line is %q", strings.SplitN(md, "\n", 2)[0])
		}
		if strings.Contains(strings.ToLower(md), "clean") {
			t.Error("the report uses the word clean")
		}
	})

	t.Run("H07_json", func(t *testing.T) {
		b, err := rep.JSON(&s)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"<", ">", "\x1b", "\x07"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("the JSON holds a raw %q", bad)
			}
		}
		bs := string(rune(92)) // JSON escapes are built from a backslash, so no tool turns them into the characters
		for _, want := range []string{bs + "u003cscript" + bs + "u003e", bs + "u001b"} {
			if !strings.Contains(string(b), want) {
				t.Errorf("the JSON lacks %s", want)
			}
		}
		// Escaping loses nothing: the decoded text is the text the reviewer wrote.
		var back struct {
			Findings []struct{ Title, Claim string }
		}
		if err := json.Unmarshal(b, &back); err != nil || back.Findings[0].Title != f.Title || back.Findings[0].Claim != f.Claim {
			t.Errorf("the JSON does not round trip: %v", err)
		}
		if errs, err := schema.ValidateReport(b); err != nil || len(errs) > 0 {
			t.Errorf("the report breaks crosslens.report/1: %v %v", errs, err)
		}
	})

	t.Run("H07_sarif", func(t *testing.T) {
		b, err := rep.SARIF(&s)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateSarif(b); err != nil {
			t.Fatalf("not valid SARIF 2.1.0: %v", err)
		}
		for _, bad := range []string{"<", ">", "\x1b", "\x07"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("the SARIF holds a raw %q", bad)
			}
		}
		bs := string(rune(92))
		for _, want := range []string{bs + "u0026lt;script" + bs + "u0026gt;", bs + bs + "u{001b}"} {
			if !strings.Contains(string(b), want) {
				t.Errorf("the SARIF lacks %s", want)
			}
		}
	})
}

func TestTierLine(t *testing.T) {
	in := input(t, h07(t), "T1")
	in.Manifest.Tier = "T2"
	rep := Build(in)
	var s redact.Scrubber
	first := strings.SplitN(rep.Markdown(&s), "\n", 2)[0]
	if first != TierSentence["T1"]+" Requested T2, reached T1." {
		t.Errorf("first line %q", first)
	}
	if rep.TierNote == nil || *rep.TierNote != "Requested T2, reached T1" {
		t.Errorf("tier note %v", rep.TierNote)
	}
}

func TestThreshold(t *testing.T) {
	mk := func(status, sev string) pass.StoredFinding {
		return pass.StoredFinding{Status: status, PolicySeverity: sev}
	}
	fs := []pass.StoredFinding{mk("confirmed", "P2"), mk("merged", "P0"), mk("dropped", "P0"), mk("unresolved", "P0"), mk("unadjudicated", "P1")}
	for _, c := range []struct {
		reached, failOn string
		want            bool
	}{
		{"T2", "P1", false}, // only the P2 is counted
		{"T2", "P2", true},  // confirmed at P2 is at or above P2
		{"T2", "P3", true},  //
		{"T2", "", false},   // no threshold
		{"T0", "P1", true},  // at T0 unadjudicated counts
		{"T0", "P0", false}, // and the P0s that are merged, dropped or unresolved do not
	} {
		if got := Exceeds(fs, c.reached, c.failOn); got != c.want {
			t.Errorf("%s --fail-on %s: %v, want %v", c.reached, c.failOn, got, c.want)
		}
	}
}

func TestAbsenceLabelAndNoFindingsLine(t *testing.T) {
	f := h07(t)
	doc := `{"patterns":["rate_limit","throttle"],"scope":"inventory","scope_reason":null}`
	if err := json.Unmarshal([]byte(doc), &f.AbsenceQuery); err != nil {
		t.Fatal(err)
	}
	f.Status = "unresolved"
	var s redact.Scrubber
	md := Build(input(t, f, "T1")).Markdown(&s)
	for _, want := range []string{"Absence claim: search-backed absence claim, not proof that the control is missing.", "Patterns: `rate_limit`, `throttle`", "Matches: unknown"} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown lacks %q", want)
		}
	}
	empty := input(t, f, "T1")
	empty.Result.Findings = nil
	md = Build(empty).Markdown(&s)
	if !strings.Contains(md, "No findings in the selected scope: 1 of 2 files, 10 of 13 bytes.") {
		t.Errorf("the empty report: %s", md)
	}
	empty.Result.RunStatus = "partial"
	if md = Build(empty).Markdown(&s); strings.Contains(md, "No findings in the selected scope") {
		t.Error("a partial run says it found nothing")
	}
}

func TestCode(t *testing.T) {
	bs := string(rune(92))
	for _, c := range []struct{ in, want string }{
		{"rate_limit", "`rate_limit`"},
		{"a`b", "``a`b``"},
		{"`a", "`` `a ``"},
		{"x``y`z", "```x``y`z```"},
		{"<b>\x1b\n", "`<b>" + bs + "u{001b} `"},
	} {
		if got := Code(c.in); got != c.want {
			t.Errorf("Code(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEscapeAutolinks(t *testing.T) {
	for _, c := range []struct{ in, bad string }{
		{"www.evil.example", "www."},
		{"see WWW.Evil.example now", "WWW."},
		{"mail me" + "@" + "evil.example", "@"},
		{"https://evil.example/x", "://"},
		{"[x](javascript:alert(1))", "]("},
	} {
		if got := Escape(c.in); strings.Contains(got, c.bad) {
			t.Errorf("Escape(%q) = %q still holds %q", c.in, got, c.bad)
		}
	}
	if got := Escape("a. b"); got != "a. b" {
		t.Errorf("plain text changed: %q", got)
	}
}

// M8: a runner pass shows observed coverage, the returned model and the T3 tier sentence built
// from the two records (spec 9 rule 5).
func TestRunnerReport(t *testing.T) {
	rec := func(provider, ret string, served ...string) *pass.RunnerRecord {
		return &pass.RunnerRecord{Provider: provider, ConfiguredModel: "cfg-x", ReturnedModel: ret, Served: served}
	}
	stored := func(t *testing.T, name string, r *pass.RunnerRecord) *pass.StoredPass {
		t.Helper()
		sp := &pass.StoredPass{}
		doc := fmt.Sprintf(`{"pass":%q,"reviewer":{"kind":"provider","name":"operator","model":"cfg-x"},
		  "coverage":[{"path":"svc/a.py","state":"read"},{"path":"svc/b.py","state":"read"}]}`, name)
		if err := json.Unmarshal([]byte(doc), sp); err != nil {
			t.Fatal(err)
		}
		sp.Runner = r
		return sp
	}
	build := func(t *testing.T, a, b *pass.RunnerRecord) Report {
		t.Helper()
		m := state.Manifest{Tool: "0.1.0-dev", Run: "run-1", Tier: "T3", Passes: []string{"A", "B"},
			Lenses: map[string]string{"A": "contract", "B": "control-flow"}, Policy: "sha256:" + strings.Repeat("c", 64)}
		m.Digest, m.Commit = "sha256:"+strings.Repeat("d", 64), strings.Repeat("e", 40)
		m.Selected = []snapshot.File{{Path: "svc/a.py", Size: 1, SHA256: strings.Repeat("f", 64)}, {Path: "svc/b.py", Size: 2, SHA256: strings.Repeat("f", 64)}}
		return Build(Input{Manifest: m, Passes: map[string]*pass.StoredPass{"A": stored(t, "A", a), "B": stored(t, "B", b)},
			PassStates: map[string]state.PassState{"A": {State: "sealed"}, "B": {State: "sealed"}},
			Result:     converge.Result{Schema: "crosslens.converged/1", ReachedTier: "T3", RunStatus: "complete", Adjudicated: true}})
	}
	observedOf := func(t *testing.T, b []byte, path string) map[string]string {
		t.Helper()
		var doc struct {
			Coverage []struct {
				Path     string
				Observed []struct{ Pass, State string }
			} `json:"coverage"`
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		for _, c := range doc.Coverage {
			if c.Path != path {
				continue
			}
			out := map[string]string{}
			for _, o := range c.Observed {
				out[o.Pass] = o.State
			}
			return out
		}
		t.Fatalf("no coverage row for %s", path)
		return nil
	}

	t.Run("observed_served_and_not_served", func(t *testing.T) {
		rep := build(t, rec("anthropic", "ret-1", "svc/a.py"), rec("openai", "ret-2", "svc/a.py", "svc/b.py"))
		b, err := rep.JSON(&redact.Scrubber{})
		if err != nil {
			t.Fatal(err)
		}
		if got := observedOf(t, b, "svc/a.py"); !reflect.DeepEqual(got, map[string]string{"A": "served", "B": "served"}) {
			t.Errorf("svc/a.py observed %v", got)
		}
		if got := observedOf(t, b, "svc/b.py"); !reflect.DeepEqual(got, map[string]string{"A": "not-served", "B": "served"}) {
			t.Errorf("svc/b.py observed %v", got)
		}
		md := rep.Markdown(&redact.Scrubber{})
		if !strings.Contains(md, "Observed: 1 of 2 selected files served in full through broker. This does not prove the reviewer read or understood them.") {
			t.Errorf("the Markdown pass line: %s", md)
		}
	})

	t.Run("harness_pass_not_observable", func(t *testing.T) {
		rep := build(t, rec("anthropic", "ret-1", "svc/a.py"), nil)
		b, err := rep.JSON(&redact.Scrubber{})
		if err != nil {
			t.Fatal(err)
		}
		if got := observedOf(t, b, "svc/a.py"); !reflect.DeepEqual(got, map[string]string{"A": "served", "B": "not-observable"}) {
			t.Errorf("observed %v", got)
		}
		if md := rep.Markdown(&redact.Scrubber{}); !strings.Contains(md, "Observed: unknown; no discovery serving record. Declared coverage is the reviewer's statement.") {
			t.Errorf("the harness pass line: %s", md)
		}
	})

	t.Run("returned_model_null_when_unconfirmed", func(t *testing.T) {
		rep := build(t, rec("anthropic", ""), rec("openai", "ret-2"))
		b, err := rep.JSON(&redact.Scrubber{})
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Passes []struct {
				ReturnedModel json.RawMessage `json:"returned_model"`
			} `json:"passes"`
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		if string(doc.Passes[0].ReturnedModel) != "null" || string(doc.Passes[1].ReturnedModel) != `"ret-2"` {
			t.Errorf("returned models %s %s", doc.Passes[0].ReturnedModel, doc.Passes[1].ReturnedModel)
		}
		if md := rep.Markdown(&redact.Scrubber{}); !strings.Contains(md, "model identity declared by the operator, not confirmed by the provider") {
			t.Errorf("the unconfirmed wording is missing: %s", md)
		}
	})

	t.Run("t3_sentence_same_model", func(t *testing.T) {
		rep := build(t, rec("anthropic", "ret-1", "svc/a.py"), rec("anthropic", "ret-1", "svc/a.py"))
		if !strings.Contains(rep.TierSentence, "Same model.") {
			t.Errorf("tier sentence %q", rep.TierSentence)
		}
		if strings.Contains(strings.ToLower(rep.TierSentence), "different models") {
			t.Errorf("the matching ids are called different models: %q", rep.TierSentence)
		}
		if first := strings.SplitN(rep.Markdown(&redact.Scrubber{}), "\n", 2)[0]; !strings.Contains(first, "Same model.") {
			t.Errorf("the Markdown first line %q", first)
		}
	})

	t.Run("t3_sentence_different_providers", func(t *testing.T) {
		rep := build(t, rec("anthropic", "ret-1", "svc/a.py"), rec("openai", "ret-1", "svc/a.py"))
		if !strings.Contains(rep.TierSentence, "Different providers.") {
			t.Errorf("tier sentence %q", rep.TierSentence)
		}
	})

	t.Run("t3_sentence_unconfirmed_different_providers", func(t *testing.T) {
		for _, rs := range [][2]*pass.RunnerRecord{{rec("anthropic", ""), rec("openai", "ret-2")}, {rec("anthropic", "ret-1"), rec("openai", "")}} {
			rep := build(t, rs[0], rs[1])
			b, err := rep.JSON(&redact.Scrubber{})
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				TierSentence string `json:"tier_sentence"`
			}
			if err := json.Unmarshal(b, &doc); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(doc.TierSentence, "Different providers.") || !strings.Contains(doc.TierSentence, "not confirmed by the provider") {
				t.Errorf("returned %q and %q: JSON tier sentence %q", rs[0].ReturnedModel, rs[1].ReturnedModel, doc.TierSentence)
			}
			if md := rep.Markdown(&redact.Scrubber{}); !strings.HasPrefix(md, doc.TierSentence) {
				t.Errorf("the Markdown does not open with the tier sentence: %q", md)
			}
		}
	})

	t.Run("json_validates_against_schema", func(t *testing.T) {
		b, err := build(t, rec("anthropic", "ret-1", "svc/a.py"), rec("openai", "ret-2", "svc/a.py", "svc/b.py")).JSON(&redact.Scrubber{})
		if err != nil {
			t.Fatal(err)
		}
		if errs, err := schema.ValidateReport(b); err != nil || len(errs) > 0 {
			t.Errorf("the runner report breaks crosslens.report/1: %v %v", errs, err)
		}
	})
}

// The Markdown shows a severity conflict's ShownValue, the group line only when Group is set,
// and every conflict register row (or None. when the register is empty).
func TestConflictShownSeverity(t *testing.T) {
	var s redact.Scrubber
	f := h07(t)
	f.Severity, f.PolicySeverity = "P3", "P2"
	g := "merged-root"
	f.Group = &g
	in := input(t, f, "T1")
	in.Result.Conflicts = []converge.Conflict{
		{Target: f.ID, Field: "severity", ShownValue: "P1", ResolutionRule: "conservative-severity"},
		{Target: f.ID, Field: "bucket", ShownValue: "BLOCKER", ResolutionRule: "more-evidence-wins"},
	}
	md := Build(in).Markdown(&s)
	line := findingStatus(md)
	if !strings.Contains(line, "severity P1") || strings.Contains(line, "severity P3") {
		t.Fatalf("finding line %q", line)
	}
	if !strings.Contains(md, "- Group: merged-root.") {
		t.Fatal("group line missing")
	}
	reg := md[strings.Index(md, "## Conflict register\n"):]
	for _, want := range []string{f.ID + ", severity:", "shown as P1", f.ID + ", bucket:", "shown as BLOCKER"} {
		if !strings.Contains(reg, want) {
			t.Errorf("register lacks %q", want)
		}
	}
	if strings.Contains(reg, "\nNone.\n") {
		t.Error("register says None")
	}

	f.Group = nil
	in = input(t, f, "T1")
	md = Build(in).Markdown(&s)
	if strings.Contains(md, "- Group:") {
		t.Error("nil group printed a group line")
	}
	if !strings.Contains(md, "## Conflict register\n\nNone.\n") {
		t.Error("empty register is not None.")
	}
}

func findingStatus(md string) string {
	for _, line := range strings.Split(md, "\n") {
		if strings.Contains(line, "Bucket ") && strings.Contains(line, "severity ") {
			return line
		}
	}
	return ""
}
