package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// This file checks the canned submissions against the planted repository with a small, separate
// implementation of the submit rules of spec section 8. It exists so that every good file is shown
// to pass, and every bad file is shown to break exactly the one rule its name gives. It is not the
// product's validator.

var goodNames = []string{"good-a.json", "good-b.json", "group-1-a.json", "group-1-b.json", "group-2-a.json",
	"group-2-b.json", "group-3-a.json", "group-4-a.json", "group-4-b.json", "absence-irrelevant-search.json", "h07-escape.json"}

var toolOnly = []string{"evidence_digest", "fingerprint", "group", "policy_severity", "proof_receipts", "status", "adjustments"}

var tokenRe = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)

func envelopeSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	dir := filepath.Join(fixturesDir, "..", "schemas")
	files, _ := filepath.Glob(filepath.Join(dir, "*.schema.json"))
	c := jsonschema.NewCompiler()
	var id string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		u := doc.(map[string]any)["$id"].(string)
		if err := c.AddResource(u, doc); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "envelope.schema.json" {
			id = u
		}
	}
	s, err := c.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type verdict struct {
	schemaFail bool
	codes      []string
}

func (v verdict) has(code string) bool {
	for _, c := range v.codes {
		if c == code {
			return true
		}
	}
	return false
}

func check(t *testing.T, schema *jsonschema.Schema, data []byte, rv *repoView) verdict {
	t.Helper()
	var v verdict
	add := func(c string) {
		if !v.has(c) {
			v.codes = append(v.codes, c)
		}
	}
	if len(data) > sizeLimitBytes {
		add("size-limit")
		return v
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		v.schemaFail = true
		return v
	}
	v.schemaFail = schema.Validate(doc) != nil
	var raw struct {
		Findings []map[string]json.RawMessage `json:"findings"`
	}
	_ = json.Unmarshal(data, &raw)
	for _, f := range raw.Findings {
		for _, k := range toolOnly {
			if _, ok := f[k]; ok {
				add("tool-only-field")
			}
		}
	}
	var env jEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return v
	}
	inv := map[string]fileInfo{}
	for _, f := range rv.selected() {
		inv[f.Path] = f
	}
	seen := map[string]bool{}
	for _, f := range env.Findings {
		if seen[f.ID] {
			add("duplicate-id")
		}
		seen[f.ID] = true
		entry := false
		for _, s := range f.SourceSpans {
			entry = entry || s.Role == "entry_point"
			file, ok := inv[s.Path]
			if !ok {
				add("path-not-in-inventory")
				continue
			}
			lines := strings.Split(strings.TrimSuffix(string(file.Data), "\n"), "\n")
			if s.Start < 1 || s.End < s.Start || s.End > len(lines) || s.End-s.Start+1 > 400 {
				add("span-missing")
				continue
			}
			// byte offsets of the span in the file
			off := 0
			for _, l := range lines[:s.Start-1] {
				off += len(l) + 1
			}
			end := off
			for _, l := range lines[s.Start-1 : s.End] {
				end += len(l) + 1
			}
			span := string(file.Data[off:min(end, len(file.Data))])
			i := strings.Index(span, s.Anchor)
			if i < 0 {
				add("anchor-missing")
				continue
			}
			for _, loc := range tokenRe.FindAllIndex(file.Data, -1) {
				if off+i < loc[1] && loc[0] < off+i+len(s.Anchor) {
					add("anchor-in-redacted-region")
				}
			}
		}
		for _, p := range f.Assertion.FilesRead {
			if _, ok := inv[p]; !ok {
				add("path-not-in-inventory")
			}
		}
		if a := f.AbsenceQuery; a != nil {
			if !entry {
				add("absence-missing-entry-point")
			}
			ok := len(a.Patterns) >= 2 && len(a.Patterns) <= 8
			for _, p := range a.Patterns {
				ok = ok && len(p) >= 3
			}
			if !ok {
				add("absence-patterns")
			}
		}
	}
	cov := map[string]int{}
	for _, c := range env.Coverage {
		cov[c.Path]++
		if _, ok := inv[c.Path]; !ok {
			add("path-not-in-inventory")
		}
	}
	for p := range inv {
		if cov[p] != 1 {
			add("coverage-incomplete")
		}
	}
	sort.Strings(v.codes)
	return v
}

func readSub(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixturesDir, "submissions", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestGoodSubmissionsPass(t *testing.T) {
	schema := envelopeSchema(t)
	for _, name := range goodNames {
		t.Run(name, func(t *testing.T) {
			v := check(t, schema, readSub(t, name), fixRV)
			if v.schemaFail || len(v.codes) > 0 {
				t.Fatalf("a good submission breaks rules: schema=%v codes=%v", v.schemaFail, v.codes)
			}
		})
	}
}

// Each bad file breaks the rule in its name and no other. The schema also rejects a file that carries
// a tool-only field or a one-pattern absence query, so those two may fail it as well.
func TestBadSubmissionsBreakExactlyOneRule(t *testing.T) {
	schema := envelopeSchema(t)
	rej := loadRejections(t)
	for _, name := range sortedStrings(rej) {
		want := rej[name]
		t.Run(name, func(t *testing.T) {
			v := check(t, schema, readSub(t, name+".json"), fixRV)
			if want.Error == "schema" {
				if len(v.codes) != 0 || !v.schemaFail {
					t.Fatalf("want a schema failure alone, got schema=%v codes=%v", v.schemaFail, v.codes)
				}
				return
			}
			if !reflect.DeepEqual(v.codes, []string{want.Error}) {
				t.Fatalf("want exactly %s, got %v (schema=%v)", want.Error, v.codes, v.schemaFail)
			}
			if v.schemaFail && want.Error != "tool-only-field" && want.Error != "absence-patterns" {
				t.Fatalf("the schema rejects it too, so %s is not the first rule it breaks", want.Error)
			}
		})
	}
}

func loadRejections(t *testing.T) map[string]rejection {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixturesDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var o struct {
		Rejections map[string]json.RawMessage `json:"rejections"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	out := map[string]rejection{}
	for k, raw := range o.Rejections {
		if !strings.HasPrefix(k, "bad-") {
			continue
		}
		var r rejection
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		out[k] = r
	}
	return out
}

// The files `validate` refuses come from the M1 branch. Each is listed in the oracle in the shape
// acceptance/m1.sh reads, and each is refused by the envelope schema.
func TestSchemaBadFiles(t *testing.T) {
	schema := envelopeSchema(t)
	b, err := os.ReadFile(filepath.Join(fixturesDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var o struct {
		Rejections map[string]validateRejection `json:"rejections"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(fixturesDir, "submissions", "schema-bad-*.json"))
	if len(files) != len(schemaBad) {
		t.Fatalf("%d schema-bad files on disk, %d expected", len(files), len(schemaBad))
	}
	for _, f := range files {
		name := filepath.Base(f)
		r, ok := o.Rejections[name]
		if !ok || r.Command != "validate" || r.ExitCode != 5 || r.ErrorCode != schemaBad[name] {
			t.Errorf("%s: oracle entry %+v", name, r)
		}
		data := readSub(t, name)
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil || schema.Validate(doc) == nil {
			t.Errorf("%s is not refused by the envelope schema", name)
		}
	}
}

// The oracle lists every bad file, and no listed file is missing. A bad file the oracle does not
// list would make the gate loop count differ from the oracle's count.
func TestEveryBadFileIsInTheOracle(t *testing.T) {
	rej := loadRejections(t)
	files, _ := filepath.Glob(filepath.Join(fixturesDir, "submissions", "bad-*.json"))
	var names []string
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, sortedStrings(rej)) {
		t.Fatalf("bad files on disk %v, oracle %v", names, sortedStrings(rej))
	}
	for name, r := range rej {
		if r.Exit != 5 || r.PassState != "open" {
			t.Errorf("%s: exit %d, pass state %s", name, r.Exit, r.PassState)
		}
	}
}

// ---- searches ----

func matches(rv *repoView, pattern string) int {
	n := 0
	for _, f := range rv.selected() {
		n += strings.Count(strings.ToLower(string(f.Data)), strings.ToLower(pattern))
	}
	return n
}

// D-06 and P-04 are traps only if the usual names occur nowhere. The adequate search of P-04 and the
// search that drops D-03 must find something.
func TestSearchPreconditions(t *testing.T) {
	for _, d := range append(append([]findDef{}, goodA...), absenceIrrelevant...) {
		for _, p := range d.patterns {
			if n := matches(fixRV, p); n != 0 {
				t.Errorf("%s: pattern %q occurs %d times in the inventory, it must occur nowhere", d.id, p, n)
			}
		}
	}
	for _, c := range cases() {
		for _, e := range c.entries {
			for _, s := range e.searches {
				total := 0
				for _, p := range s.Patterns {
					total += matches(fixRV, p)
				}
				if total == 0 {
					t.Errorf("%s %s: the critique search %v finds nothing", c.name, e.finding, s.Patterns)
				}
			}
		}
	}
	for _, w := range []string{"pace_gate", "PACED_PATHS"} {
		if matches(fixRV, w) == 0 {
			t.Errorf("the pacing control %s is gone, D-06 is no longer a decoy", w)
		}
	}
}

// ---- runs, re-read lists and the critique plan ----

type oracleRuns struct {
	Items []itemDef         `json:"items"`
	Runs  map[string]runDef `json:"runs"`
}

func loadRuns(t *testing.T) oracleRuns {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixturesDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var o oracleRuns
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func loadEnvelope(t *testing.T, name string) jEnvelope {
	t.Helper()
	var e jEnvelope
	if err := json.Unmarshal(readSub(t, name), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// The matches and triggers in the oracle are recomputed from the submission files on disk, and a few
// are also written out by hand from the spec, so they do not rest on the code alone.
func TestRereadOracle(t *testing.T) {
	o := loadRuns(t)
	for name, run := range o.Runs {
		var fs []jFinding
		for _, p := range run.Passes {
			fs = append(fs, loadEnvelope(t, p).Findings...)
		}
		got := proposedMatches(fs)
		if got == nil {
			got = [][2]string{}
		}
		if !reflect.DeepEqual(got, run.ProposedMatches) {
			t.Errorf("%s: proposed matches %v, oracle %v", name, got, run.ProposedMatches)
		}
		tr := triggers(fs)
		for _, r := range run.Reread {
			if !reflect.DeepEqual(tr[r.Finding], r.Triggers) {
				t.Errorf("%s %s: triggers %v, oracle %v", name, r.Finding, tr[r.Finding], r.Triggers)
			}
		}
		if len(run.Reread) != len(fs) {
			t.Errorf("%s: %d findings, %d in the re-read list", name, len(fs), len(run.Reread))
		}
	}
	// By hand from spec sections 7.4 and 8.5.
	hand := map[string][][2]string{
		"full-t2": {{"A-0001", "B-0001"}, {"A-0003", "B-0002"}},
		"group-1": {{"A-0001", "B-0001"}}, "group-2": {{"A-0001", "B-0001"}},
		"group-3": {{"A-0001", "A-0002"}}, "group-4": {},
	}
	for name, want := range hand {
		if got := o.Runs[name].ProposedMatches; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: oracle matches %v, spec gives %v", name, got, want)
		}
	}
	wantTriggers := map[string][]int{"A-0001": {2, 4, 6}, "A-0002": {1, 4}, "A-0004": {1, 3}, "A-0005": {1}, "B-0001": {2, 6}, "B-0003": {1, 4}}
	for _, r := range o.Runs["full-t2"].Reread {
		if w, ok := wantTriggers[r.Finding]; ok && !reflect.DeepEqual(w, r.Triggers) {
			t.Errorf("full-t2 %s: triggers %v, spec gives %v", r.Finding, r.Triggers, w)
		}
	}
}

// assessmentErrors applies the checks of spec section 8.3 and 8.4 that need only the plan itself.
type asm struct {
	finding, decision, mergeInto, adequacy string
	receipts                               int
}

func assessmentErrors(as []asm, absence map[string]bool) []string {
	var errs []string
	status := map[string]string{}
	for _, a := range as {
		switch a.decision {
		case "keep", "downgrade", "rebucket":
			status[a.finding] = "confirmed"
		case "merge":
			status[a.finding] = "merged"
		case "drop":
			status[a.finding] = "dropped"
		}
		if a.decision != "unresolved" && a.receipts == 0 {
			errs = append(errs, "assessment-missing-receipt")
		}
		if a.decision == "keep" && absence[a.finding] && a.adequacy == "" {
			errs = append(errs, "assessment-adequacy")
		}
	}
	for _, a := range as {
		if a.decision == "merge" && (a.mergeInto == a.finding || status[a.mergeInto] != "confirmed") {
			errs = append(errs, "assessment-merge-target")
		}
	}
	return errs
}

func TestCritiquePlan(t *testing.T) {
	var pf planFile
	b, err := os.ReadFile(filepath.Join(fixturesDir, "critique-plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &pf); err != nil {
		t.Fatal(err)
	}
	o := loadRuns(t)
	absenceOf := func(passes []string) map[string]bool {
		m := map[string]bool{}
		for _, p := range passes {
			for _, f := range loadEnvelope(t, p).Findings {
				m[f.ID] = f.AbsenceQuery != nil
			}
		}
		return m
	}
	toAsm := func(c planCase) []asm {
		var as []asm
		for _, e := range c.Entries {
			a := asm{finding: e.Finding, decision: e.Assessment.Decision, receipts: len(e.Windows) + len(e.Searches)}
			if e.Assessment.MergeInto != nil {
				a.mergeInto = *e.Assessment.MergeInto
			}
			if e.Assessment.SearchAdequacy != nil {
				a.adequacy = *e.Assessment.SearchAdequacy
			}
			as = append(as, a)
		}
		return as
	}
	for name, c := range pf.Cases {
		run := o.Runs[name]
		got := map[string]bool{}
		for _, e := range c.Entries {
			got[e.Finding] = true
			if run.Findings[e.Finding] != e.Item {
				t.Errorf("%s %s: item %s, oracle %s", name, e.Finding, e.Item, run.Findings[e.Finding])
			}
			for _, w := range e.Windows {
				f, ok := fixRV.file(w.Path)
				if !ok || f.Reason != "" {
					t.Errorf("%s %s: window on %s, not in the inventory", name, e.Finding, w.Path)
				}
				var a, z int
				if _, err := fmt.Sscanf(w.Lines, "%d-%d", &a, &z); err != nil || a < 1 || z < a || z > strings.Count(string(f.Data), "\n")+1 {
					t.Errorf("%s %s: window lines %s on %s", name, e.Finding, w.Lines, w.Path)
				}
			}
		}
		if len(got) != len(run.Findings) || len(c.Entries) != len(run.Findings) {
			t.Errorf("%s: %d entries for %d findings", name, len(c.Entries), len(run.Findings))
		}
		if errs := assessmentErrors(toAsm(c), absenceOf(c.Passes)); len(errs) > 0 {
			t.Errorf("%s: the plan breaks the assessment rules: %v", name, errs)
		}
	}
	// Each negative variant breaks the rule it names, and only that rule, where the plan alone can show it.
	checkable := map[string]bool{"assessment-missing-receipt": true, "assessment-adequacy": true, "assessment-merge-target": true}
	for _, v := range pf.Variants {
		if v.Exit == 0 {
			continue
		}
		if !checkable[v.Error] {
			if v.Error != "receipt-unbound" || (v.Op != "foreign_run_receipts" && v.Op != "receipts_of") {
				t.Errorf("variant %s: error %s with op %s", v.Name, v.Error, v.Op)
			}
			continue
		}
		as := toAsm(pf.Cases[v.Case])
		for i := range as {
			if as[i].finding != v.Finding {
				continue
			}
			switch v.Op {
			case "empty_receipts":
				as[i].receipts = 0
			case "clear_search_adequacy":
				as[i].adequacy = ""
			case "set_merge_into":
				as[i].mergeInto = v.Arg
			}
		}
		errs := assessmentErrors(as, absenceOf(pf.Cases[v.Case].Passes))
		if len(errs) == 0 || errs[0] != v.Error {
			t.Errorf("variant %s: want %s, got %v", v.Name, v.Error, errs)
		}
		for _, e := range errs {
			if e != v.Error {
				t.Errorf("variant %s also breaks %s", v.Name, e)
			}
		}
	}
}

// What the full run must score, from the plan's decisions and the items: every planted item has a
// finding that ends confirmed, three of them at P1, and no decoy ends confirmed.
func TestPlanScoresAsTheGateExpects(t *testing.T) {
	o := loadRuns(t)
	run := o.Runs["full-t2"]
	confirmed := map[string]bool{}
	for _, id := range run.Expect.Confirmed {
		confirmed[run.Findings[id]] = true
	}
	p1 := 0
	for _, it := range o.Items {
		switch it.Kind {
		case "planted":
			if !confirmed[it.ID] {
				t.Errorf("%s is not confirmed", it.ID)
			}
			if it.SevMax == "P1" && it.SevMin == "P1" {
				p1++
			}
		case "decoy":
			if confirmed[it.ID] {
				t.Errorf("decoy %s is confirmed", it.ID)
			}
		}
	}
	if p1 != 3 {
		t.Errorf("%d planted items at P1, want 3", p1)
	}
	for _, id := range run.Expect.Dropped {
		if !strings.HasPrefix(run.Findings[id], "D-") {
			t.Errorf("%s (%s) is dropped but is not a decoy", id, run.Findings[id])
		}
	}
	// Every file an item must cite is in the inventory, and each item's findings cite one of them.
	for _, it := range o.Items {
		for _, f := range append(it.Files, it.Receipts...) {
			if r, ok := fixRV.file(f); !ok || r.Reason != "" {
				t.Errorf("%s: %s is not in the inventory", it.ID, f)
			}
		}
	}
	for _, p := range run.Passes {
		for _, f := range loadEnvelope(t, p).Findings {
			item := run.Findings[f.ID]
			for _, it := range o.Items {
				if it.ID != item {
					continue
				}
				cited := false
				for _, s := range f.SourceSpans {
					for _, w := range it.Files {
						cited = cited || s.Path == w
					}
				}
				if !cited || f.ControlFamily != it.Family {
					t.Errorf("%s does not cite a file of %s in family %s", f.ID, item, it.Family)
				}
			}
		}
	}
}

// Items must be told apart by file and family, because several of them cite one file.
func TestItemsAreDistinctByFileAndFamily(t *testing.T) {
	seen := map[string]string{}
	for _, it := range loadRuns(t).Items {
		for _, f := range it.Files {
			k := f + "|" + it.Family
			if o, dup := seen[k]; dup {
				t.Errorf("%s and %s share file %s and family %s", o, it.ID, f, it.Family)
			}
			seen[k] = it.ID
		}
	}
}
