package converge

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
)

const snap = "sha256:00"

// fnd builds a stored finding. A finding whose family is "rate-limiting" claims an absence.
func fnd(t *testing.T, id, family, bucket, sev, path string, a, b int, anchor string) pass.StoredFinding {
	t.Helper()
	abs := `null`
	if family == "rate-limiting" {
		abs = `{"patterns":["xxx","yyy"],"scope":"inventory","scope_reason":null}`
	}
	doc := fmt.Sprintf(`{"id":%q,"bucket":%q,"severity":%q,"control_family":%q,"status":"candidate","absence_query":%s,
	  "source_spans":[{"path":%q,"start_line":%d,"end_line":%d,"anchor":%q,"role":"sink"}]}`, id, bucket, sev, family, abs, path, a, b, anchor)
	var f pass.StoredFinding
	if err := json.Unmarshal([]byte(doc), &f); err != nil {
		t.Fatal(err)
	}
	f.PolicySeverity = sev
	f.Fingerprint = pass.Fingerprint(family, path, anchor)
	return f
}

func rc(id, finding, kind, to string) pass.Receipt {
	return pass.Receipt{ID: id, Run: "run-1", Snapshot: snap, Finding: finding, Kind: kind, IssuedTo: to}
}

func str(s string) *string { return &s }

func decide(finding, decision string) Assessment {
	return Assessment{Schema: "crosslens.assessment/1", Finding: finding, Decision: decision, Reason: "r", Receipts: []string{"R-" + finding}, Authority: "declared"}
}

func TestProposedMatchesAndTriggers(t *testing.T) {
	fs := []pass.StoredFinding{
		fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 17, 22, "record = get(id)"),
		fnd(t, "A-0002", "authorization", "BLOCKER", "P2", "svc/other.py", 3, 4, "record = get(id)"), // other file
		fnd(t, "A-0003", "authentication", "BLOCKER", "P2", "svc/o.py", 17, 22, "record = get(id)"),  // other family
		fnd(t, "B-0001", "authorization", "HARDENING", "P3", "svc/o.py", 20, 21, "return record"),    // overlaps A-0001
		fnd(t, "B-0002", "authorization", "BLOCKER", "P2", "svc/other.py", 9, 9, "record = get(id)"), // same fingerprint as A-0002
		fnd(t, "B-0003", "rate-limiting", "HARDENING", "P2", "svc/l.py", 1, 2, "route"),
	}
	m := ProposedMatches(fs)
	if want := [][2]string{{"A-0001", "B-0001"}, {"A-0002", "B-0002"}}; !reflect.DeepEqual(m, want) {
		t.Fatalf("matches %v, want %v", m, want)
	}
	tr := Triggers(fs, m)
	want := map[string][]int{
		"A-0001": {2, 4, 6}, // differs from its partner on bucket and severity, claimed at P1, in a match
		"A-0002": {6},       // in a match, partner agrees
		"A-0003": {1},       // other family: never proposed
		"B-0001": {2, 6},
		"B-0002": {6},
		"B-0003": {1, 3},
	}
	for id, w := range want {
		if !reflect.DeepEqual(tr[id], w) {
			t.Errorf("%s triggers %v, want %v", id, tr[id], w)
		}
	}
	// A pair of the same family is only proposed. It sets nothing.
	for _, f := range fs {
		if f.Group != nil || f.Status != "candidate" {
			t.Errorf("%s: a proposal changed the finding", f.ID)
		}
	}
}

func TestProposedMatches(t *testing.T) {
	noSpan := fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 10, 20, "anchor1")
	noSpan.SourceSpans = nil
	noSpan2 := fnd(t, "A-0002", "authorization", "BLOCKER", "P1", "svc/o.py", 10, 20, "anchor2")
	noSpan2.SourceSpans = nil

	cases := []struct {
		name string
		fs   []pass.StoredFinding
		want [][2]string
	}{
		{
			name: "spans that share exactly one line match",
			fs: []pass.StoredFinding{
				fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 10, 20, "anchor1"),
				fnd(t, "B-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 20, 30, "anchor2"),
			},
			want: [][2]string{{"A-0001", "B-0001"}},
		},
		{
			name: "adjacent spans do not match",
			fs: []pass.StoredFinding{
				fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 1, 4, "anchor1"),
				fnd(t, "B-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 5, 9, "anchor2"),
			},
			want: nil,
		},
		{
			name: "path written with backslash matches same path with slashes",
			fs: []pass.StoredFinding{
				fnd(t, "A-0001", "authorization", "BLOCKER", "P1", `svc\sub\o.py`, 10, 20, "anchor1"),
				fnd(t, "B-0001", "authorization", "BLOCKER", "P1", "svc/sub/o.py", 15, 25, "anchor2"),
			},
			want: [][2]string{{"A-0001", "B-0001"}},
		},
		{
			name: "NFD path matches NFC form",
			fs: []pass.StoredFinding{
				fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/caf\u00e9.py", 10, 20, "anchor1"),
				fnd(t, "B-0001", "authorization", "BLOCKER", "P1", "svc/cafe\u0301.py", 15, 25, "anchor2"),
			},
			want: [][2]string{{"A-0001", "B-0001"}},
		},
		{
			name: "same family but different files with different anchors does not match",
			fs: []pass.StoredFinding{
				fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/first.py", 10, 20, "anchor1"),
				fnd(t, "B-0001", "authorization", "BLOCKER", "P1", "svc/second.py", 10, 20, "anchor2"),
			},
			want: nil,
		},
		{
			name: "finding with no spans never matches",
			fs: []pass.StoredFinding{
				noSpan,
				fnd(t, "B-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 10, 20, "anchor2"),
			},
			want: nil,
		},
		{
			name: "two findings with no spans never match",
			fs: []pass.StoredFinding{
				noSpan,
				noSpan2,
			},
			want: nil,
		},
		{
			name: "result pairs are sorted by id with smaller id first whatever input order",
			fs: []pass.StoredFinding{
				fnd(t, "B-0002", "authorization", "BLOCKER", "P1", "svc/p.py", 10, 20, "anchor2"),
				fnd(t, "B-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 10, 20, "anchor2"),
				fnd(t, "A-0002", "authorization", "BLOCKER", "P1", "svc/p.py", 10, 20, "anchor1"),
				fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 10, 20, "anchor1"),
			},
			want: [][2]string{{"A-0001", "B-0001"}, {"A-0002", "B-0002"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ProposedMatches(c.fs)
			if len(c.want) == 0 {
				if len(got) != 0 {
					t.Fatalf("matches %v, want empty", got)
				}
			} else if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("matches %v, want %v", got, c.want)
			}
		})
	}
}

func checkCodes(items []Assessment, fs []pass.StoredFinding, receipts []pass.Receipt, prior []Assessment) []string {
	var out []string
	for _, e := range Check(items, "run-1", snap, fs, receipts, prior) {
		out = append(out, e.Code)
	}
	return out
}

func TestCheck(t *testing.T) {
	fs := []pass.StoredFinding{
		fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 1, 2, "one one one"),
		fnd(t, "A-0002", "authorization", "BLOCKER", "P2", "svc/p.py", 1, 2, "two two two"),
		fnd(t, "A-0003", "authorization", "HARDENING", "P3", "svc/q.py", 1, 2, "three three"),
		fnd(t, "B-0001", "rate-limiting", "HARDENING", "P2", "svc/l.py", 1, 2, "route route"),
	}
	var rs []pass.Receipt
	for _, f := range fs {
		rs = append(rs, rc("R-"+f.ID, f.ID, "window", "critique"), rc("S-"+f.ID, f.ID, "span", f.ID[:1]))
	}
	rs = append(rs, pass.Receipt{ID: "R-X", Run: "run-2", Snapshot: snap, Finding: "A-0001", Kind: "window", IssuedTo: "critique"})
	with := func(a Assessment, mut func(*Assessment)) Assessment { mut(&a); return a }
	cases := []struct {
		name  string
		items []Assessment
		want  string // the error code, or "" for none
	}{
		{"keep", []Assessment{decide("A-0001", "keep")}, ""},
		{"unknown finding", []Assessment{decide("A-0099", "keep")}, "assessment-transition"},
		{"a second assessment for one finding", []Assessment{decide("A-0001", "keep"), decide("A-0001", "drop")}, "assessment-transition"},
		{"a receipt of another run", []Assessment{with(decide("A-0001", "keep"), func(a *Assessment) { a.Receipts = []string{"R-X"} })}, "receipt-unbound"},
		{"a receipt of another finding", []Assessment{with(decide("A-0001", "keep"), func(a *Assessment) { a.Receipts = []string{"R-A-0002"} })}, "receipt-unbound"},
		{"a receipt that does not exist", []Assessment{with(decide("A-0001", "keep"), func(a *Assessment) { a.Receipts = []string{"R-0999"} })}, "receipt-unbound"},
		{"a drop on the citation receipt alone", []Assessment{with(decide("A-0001", "drop"), func(a *Assessment) { a.Receipts = []string{"S-A-0001"} })}, "assessment-missing-receipt"},
		{"unresolved needs no receipt", []Assessment{with(decide("A-0001", "unresolved"), func(a *Assessment) { a.Receipts = nil })}, ""},
		{"downgrade to a lower severity", []Assessment{with(decide("A-0001", "downgrade"), func(a *Assessment) { a.NewSeverity = str("P2") })}, ""},
		{"downgrade to the same severity", []Assessment{with(decide("A-0001", "downgrade"), func(a *Assessment) { a.NewSeverity = str("P1") })}, "assessment-transition"},
		{"downgrade to a higher severity", []Assessment{with(decide("A-0002", "downgrade"), func(a *Assessment) { a.NewSeverity = str("P0") })}, "assessment-transition"},
		{"rebucket", []Assessment{with(decide("A-0002", "rebucket"), func(a *Assessment) { a.NewBucket = str("CONFIG_HAZARD") })}, ""},
		{"rebucket to the same bucket", []Assessment{with(decide("A-0002", "rebucket"), func(a *Assessment) { a.NewBucket = str("BLOCKER") })}, "assessment-transition"},
		{"rebucket a P1 into a bucket capped at P2", []Assessment{with(decide("A-0001", "rebucket"), func(a *Assessment) { a.NewBucket = str("HARDENING") })}, "assessment-transition"},
		{"rebucket a P1 with a severity that fits", []Assessment{with(decide("A-0001", "rebucket"), func(a *Assessment) { a.NewBucket = str("HARDENING"); a.NewSeverity = str("P2") })}, ""},
		{"an absence keep with no statement on the search", []Assessment{decide("B-0001", "keep")}, "assessment-adequacy"},
		{"an absence keep with an inadequate search", []Assessment{with(decide("B-0001", "keep"), func(a *Assessment) { a.SearchAdequacy = str("inadequate") })}, ""},
		{"an absence drop needs no statement", []Assessment{decide("B-0001", "drop")}, ""},
		{"merge into a kept finding", []Assessment{decide("A-0001", "keep"), with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0001") })}, ""},
		{"the same merge, the other way round in the file", []Assessment{with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0001") }), decide("A-0001", "keep")}, ""},
		{"merge into itself", []Assessment{with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0002") })}, "assessment-merge-target"},
		{"merge into a finding that does not exist", []Assessment{with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0099") })}, "assessment-merge-target"},
		{"merge into a dropped finding", []Assessment{decide("A-0001", "drop"), with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0001") })}, "assessment-merge-target"},
		{"merge into an unresolved finding", []Assessment{decide("A-0001", "unresolved"), with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0001") })}, "assessment-merge-target"},
		{"merge into a finding still a candidate", []Assessment{with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0001") })}, "assessment-merge-target"},
		{"merge into a merged finding", []Assessment{decide("A-0001", "keep"), with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0001") }),
			with(decide("A-0003", "merge"), func(a *Assessment) { a.MergeInto = str("A-0002") })}, "assessment-merge-target"},
		{"merge into an absence claim the search cannot confirm", []Assessment{with(decide("B-0001", "keep"), func(a *Assessment) { a.SearchAdequacy = str("inadequate") }),
			with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("B-0001") })}, "assessment-merge-target"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := checkCodes(c.items, fs, rs, nil)
			if c.want == "" && len(got) != 0 || c.want != "" && (len(got) != 1 || got[0] != c.want) {
				t.Errorf("codes %v, want %q", got, c.want)
			}
			// The result does not depend on the order of the file.
			rev := slices.Clone(c.items)
			slices.Reverse(rev)
			if again := checkCodes(rev, fs, rs, nil); !reflect.DeepEqual(slices.Sorted(slices.Values(again)), slices.Sorted(slices.Values(got))) {
				t.Errorf("reversed file gives %v, forward gives %v", again, got)
			}
		})
	}
	t.Run("a finding already assessed in an earlier file", func(t *testing.T) {
		prior := []Assessment{decide("A-0001", "keep")}
		if got := checkCodes([]Assessment{decide("A-0001", "drop")}, fs, rs, prior); len(got) != 1 || got[0] != "assessment-transition" {
			t.Errorf("codes %v", got)
		}
		// A later file may merge into a finding kept by an earlier one.
		m := with(decide("A-0002", "merge"), func(a *Assessment) { a.MergeInto = str("A-0001") })
		if got := checkCodes([]Assessment{m}, fs, rs, prior); len(got) != 0 {
			t.Errorf("codes %v", got)
		}
	})
	t.Run("an absence merge says why its target is refused", func(t *testing.T) {
		source := fnd(t, "B-0001", "rate-limiting", "HARDENING", "P2", "svc/a.py", 1, 2, "route")
		target := fnd(t, "B-0002", "rate-limiting", "HARDENING", "P2", "svc/b.py", 1, 2, "route")
		sourceMerge := with2(decide("B-0001", "merge"), "adequate")
		sourceMerge.MergeInto = str("B-0002")
		targetKeep := with2(decide("B-0002", "keep"), "adequate")
		target.AbsenceQuery.Scope = "svc"

		errs := Check([]Assessment{sourceMerge, targetKeep}, "run-1", snap, []pass.StoredFinding{source, target}, []pass.Receipt{
			rc("R-B-0001", "B-0001", "window", "critique"),
			rc("R-B-0002", "B-0002", "window", "critique"),
		}, nil)
		if len(errs) != 1 || errs[0].Code != "assessment-merge-target" || errs[0].Rule != "finding B-0001 cannot merge into B-0002: target must be confirmed, got unresolved" {
			t.Fatalf("errors %#v", errs)
		}

		target.AbsenceQuery.Scope = "inventory"
		if errs := Check([]Assessment{sourceMerge, targetKeep}, "run-1", snap, []pass.StoredFinding{source, target}, []pass.Receipt{
			rc("R-B-0001", "B-0001", "window", "critique"),
			rc("R-B-0002", "B-0002", "window", "critique"),
		}, nil); len(errs) != 0 {
			t.Fatalf("known-good absence merge errors %#v", errs)
		}
	})
}

func TestStatus(t *testing.T) {
	abs := fnd(t, "B-0001", "rate-limiting", "HARDENING", "P2", "svc/l.py", 1, 2, "route route")
	plain := fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 1, 2, "one one one")
	for _, c := range []struct {
		f    pass.StoredFinding
		a    Assessment
		want string
	}{
		{plain, decide("A-0001", "keep"), "confirmed"},
		{plain, decide("A-0001", "drop"), "dropped"},
		{plain, decide("A-0001", "merge"), "merged"},
		{plain, decide("A-0001", "unresolved"), "unresolved"},
		{abs, with2(decide("B-0001", "keep"), "adequate"), "confirmed"},
		{abs, with2(decide("B-0001", "keep"), "inadequate"), "unresolved"},
		{abs, decide("B-0001", "keep"), "unresolved"},
	} {
		if got := Status(c.f, c.a); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.f.ID, c.a.Decision, got, c.want)
		}
	}
}

func with2(a Assessment, adequacy string) Assessment { a.SearchAdequacy = &adequacy; return a }

func sealed(name string, fs ...pass.StoredFinding) PassIn {
	sp := &pass.StoredPass{Pass: name, Findings: fs}
	sp.Ledger.Declared = map[string]int{"read": 3}
	return PassIn{Name: name, State: "sealed", Stored: sp}
}

func TestConverge(t *testing.T) {
	a1 := fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 17, 22, "record = get(id)")
	b1 := fnd(t, "B-0001", "authorization", "HARDENING", "P3", "svc/o.py", 20, 21, "return record")
	a2 := fnd(t, "A-0002", "logging", "BLOCKER", "P2", "svc/p.py", 1, 2, "log token")
	rs := []pass.Receipt{rc("R-1", "A-0001", "window", "critique"), rc("R-2", "A-0001", "window", "critique"), rc("R-3", "B-0001", "window", "critique"), rc("R-4", "A-0002", "window", "critique")}
	as := func(f, d string, ids ...string) Assessment { a := decide(f, d); a.Receipts = ids; return a }
	merge := func(f, into string, ids ...string) Assessment {
		a := as(f, "merge", ids...)
		a.MergeInto = &into
		return a
	}
	base := func() Input {
		return Input{Tier: "T2", Passes: []PassIn{sealed("A", a1, a2), sealed("B", b1)}, Receipts: rs, Selected: 3,
			Assessments: []Assessment{as("A-0001", "keep", "R-1", "R-2"), merge("B-0001", "A-0001", "R-3"), as("A-0002", "keep", "R-4")}}
	}

	t.Run("full T2: a group, a conflict won by evidence, policy takes the highest", func(t *testing.T) {
		r := Converge(base())
		if r.RunStatus != "complete" || r.ReachedTier != "T2" || len(r.PartialReasons) != 0 {
			t.Fatalf("%s %s %v", r.RunStatus, r.ReachedTier, r.PartialReasons)
		}
		if !reflect.DeepEqual(r.Groups, []Group{{"A-0001", []string{"B-0001"}}}) {
			t.Errorf("groups %v", r.Groups)
		}
		// A-0001 has two windows and B-0001 one, so more evidence wins: the target shows P1.
		// The bucket differs as well (BLOCKER and HARDENING), so the register has a second entry.
		if len(r.Conflicts) != 2 || r.Conflicts[0].Field != "severity" || r.Conflicts[0].ResolutionRule != "more-evidence-wins" || r.Conflicts[0].ShownValue != "P1" ||
			r.Conflicts[1].Field != "bucket" || r.Conflicts[1].ShownValue != "BLOCKER" {
			t.Errorf("conflicts %+v", r.Conflicts)
		}
		got := map[string]string{}
		for _, f := range r.Findings {
			got[f.ID] = f.Status + "/" + f.PolicySeverity
		}
		if want := (map[string]string{"A-0001": "confirmed/P1", "A-0002": "confirmed/P2", "B-0001": "merged/P3"}); !reflect.DeepEqual(got, want) {
			t.Errorf("findings %v", got)
		}
		if g := r.Findings[0].Group; g == nil || *g != "A-0001" {
			t.Errorf("group of the target %v", g)
		}
		// Convergence is deterministic, and the order of the assessments does not matter.
		in := base()
		slices.Reverse(in.Assessments)
		if again := Converge(in); !reflect.DeepEqual(again, r) {
			t.Error("a reversed assessment list changed the result")
		}
	})

	t.Run("a merge cannot hide a defect", func(t *testing.T) {
		// The P1 finding is merged into the P3 target. Policy keeps P1, and on equal evidence the target shows P3.
		in := Input{Tier: "T2", Passes: []PassIn{sealed("A", a1), sealed("B", b1)}, Receipts: rs, Selected: 3,
			Assessments: []Assessment{merge("A-0001", "B-0001", "R-1"), as("B-0001", "keep", "R-3")}}
		r := Converge(in)
		var target pass.StoredFinding
		for _, f := range r.Findings {
			if f.ID == "B-0001" {
				target = f
			}
		}
		if target.Status != "confirmed" || target.PolicySeverity != "P1" || target.Severity != "P3" {
			t.Errorf("target %s severity %s policy %s", target.Status, target.Severity, target.PolicySeverity)
		}
		c := r.Conflicts[0]
		if c.ResolutionRule != "conservative-severity" || c.ShownValue != "P3" || len(c.Values) != 2 {
			t.Errorf("conflict %+v", c)
		}
		// The buckets differ too (BLOCKER and HARDENING): a second entry, with the same fields.
		if len(r.Conflicts) != 2 || r.Conflicts[1].Field != "bucket" || r.Conflicts[1].ShownValue != "HARDENING" || len(r.Conflicts[1].Values) != 2 {
			t.Errorf("conflicts %+v", r.Conflicts)
		}
	})

	t.Run("bucket tie when top evidence counts are equal", func(t *testing.T) {
		a := fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 17, 22, "record = get(id)")
		b := fnd(t, "B-0001", "authorization", "HARDENING", "P1", "svc/o.py", 17, 22, "record = get(id)")
		c := fnd(t, "C-0001", "authorization", "CONFIG_HAZARD", "P1", "svc/o.py", 17, 22, "record = get(id)")
		rs := []pass.Receipt{
			rc("R-A1", "A-0001", "window", "critique"),
			rc("R-B1", "B-0001", "window", "critique"),
			rc("R-B2", "B-0001", "window", "critique"),
			rc("R-B3", "B-0001", "window", "critique"),
			rc("R-C1", "C-0001", "window", "critique"),
			rc("R-C2", "C-0001", "window", "critique"),
			rc("R-C3", "C-0001", "window", "critique"),
		}
		in := Input{
			Tier: "T2", Passes: []PassIn{sealed("A", a), sealed("B", b), sealed("C", c)}, Receipts: rs, Selected: 3,
			Assessments: []Assessment{
				as("A-0001", "keep", "R-A1"),
				merge("B-0001", "A-0001", "R-B1", "R-B2", "R-B3"),
				merge("C-0001", "A-0001", "R-C1", "R-C2", "R-C3"),
			},
		}
		r := Converge(in)
		if len(r.Conflicts) != 1 || r.Conflicts[0].Field != "bucket" ||
			r.Conflicts[0].ResolutionRule != "agreement-adjudicated" || r.Conflicts[0].ShownValue != "BLOCKER" {
			t.Fatalf("conflicts %+v", r.Conflicts)
		}
	})

	t.Run("a downgrade is recorded as an adjustment", func(t *testing.T) {
		d := as("A-0002", "downgrade", "R-4")
		d.NewSeverity = str("P3")
		in := Input{Tier: "T1", Passes: []PassIn{sealed("A", a2)}, Receipts: rs, Selected: 3, Assessments: []Assessment{d}}
		r := Converge(in)
		f := r.Findings[0]
		adj, _ := f.Adjustments.(Adjustment)
		if f.Severity != "P3" || f.PolicySeverity != "P3" || adj != (Adjustment{"BLOCKER", "P2", "A-0002"}) {
			t.Errorf("severity %s policy %s adjustments %+v", f.Severity, f.PolicySeverity, f.Adjustments)
		}
	})

	t.Run("a lost pass: reached tier is computed, never asserted", func(t *testing.T) {
		in := base()
		in.Passes = []PassIn{sealed("A", a1, a2), {Name: "B", State: "abandoned"}}
		in.Assessments = []Assessment{as("A-0001", "keep", "R-1"), as("A-0002", "keep", "R-4")}
		r := Converge(in)
		if r.RunStatus != "partial" || r.ReachedTier != "T1" || r.LimitReached || !slices.Contains(r.PartialReasons, "requested T2, reached T1") {
			t.Errorf("%s %s %v", r.RunStatus, r.ReachedTier, r.PartialReasons)
		}
		in.Passes[1] = PassIn{Name: "B", State: "failed", Reason: "submission-cap"}
		if r := Converge(in); !r.LimitReached || r.RunStatus != "partial" {
			t.Errorf("a pass failed by the submission cap: %s, limit reached %v", r.RunStatus, r.LimitReached)
		}
	})

	t.Run("without a critique every finding is unadjudicated and nothing is confirmed", func(t *testing.T) {
		in := base()
		in.Assessments, in.WithoutCritique = nil, true
		r := Converge(in)
		if r.RunStatus != "partial" || r.ReachedTier != "T0" || len(r.Groups) != 0 {
			t.Errorf("%s %s groups %v", r.RunStatus, r.ReachedTier, r.Groups)
		}
		for _, f := range r.Findings {
			if f.Status != "unadjudicated" {
				t.Errorf("%s is %s", f.ID, f.Status)
			}
		}
		// A run that asked for T0 is complete at T0.
		in.Tier, in.WithoutCritique, in.Passes = "T0", false, in.Passes[:1]
		if r := Converge(in); r.RunStatus != "complete" || r.ReachedTier != "T0" {
			t.Errorf("true T0: %s %s %v", r.RunStatus, r.ReachedTier, r.PartialReasons)
		}
	})

	t.Run("L-2 unread files keep a reached tier partial", func(t *testing.T) {
		for _, state := range []string{"skipped", "failed"} {
			in := base()
			in.Passes[1].Stored.Ledger.Declared[state] = 1
			r := Converge(in)
			if r.RunStatus != "partial" || r.ReachedTier != in.Tier ||
				!slices.Contains(r.PartialReasons, "pass B did not read 1 of 3 selected files") {
				t.Errorf("%s: got %s at %s with %v", state, r.RunStatus, r.ReachedTier, r.PartialReasons)
			}
		}
	})

	t.Run("scope rules end the run partial", func(t *testing.T) {
		in := base()
		in.NotCaptured = 4
		in.Passes[0].Stored.Ledger.Declared["skipped"] = 2
		r := Converge(in)
		joined := strings.Join(r.PartialReasons, "|")
		if r.RunStatus != "partial" || !strings.Contains(joined, "4 files were not captured") || !strings.Contains(joined, "did not read 2 of 3") {
			t.Errorf("%s %v", r.RunStatus, r.PartialReasons)
		}
		if r := Converge(Input{Tier: "T1", Passes: []PassIn{{Name: "A", State: "failed", Reason: "contamination"}}}); r.RunStatus != "failed" {
			t.Errorf("no sealed pass: %s", r.RunStatus)
		}
	})

	t.Run("outstanding assessments are listed", func(t *testing.T) {
		in := base()
		in.Assessments = in.Assessments[:1]
		if got := Outstanding(in); !reflect.DeepEqual(got, []string{"A-0002", "B-0001"}) {
			t.Errorf("outstanding %v", got)
		}
	})
}

// M8: the reached tier is computed from what happened. T3 needs both declared passes sealed with
// a runner record, whatever tier was requested (D4).
func TestReachedTier(t *testing.T) {
	a1 := fnd(t, "A-0001", "authorization", "BLOCKER", "P1", "svc/o.py", 17, 22, "record = get(id)")
	b1 := fnd(t, "B-0001", "authorization", "HARDENING", "P3", "svc/o.py", 20, 21, "return record")
	rs := []pass.Receipt{rc("R-A-0001", "A-0001", "window", "critique"), rc("R-B-0001", "B-0001", "window", "critique")}
	runnerSealed := func(name string, fs ...pass.StoredFinding) PassIn {
		p := sealed(name, fs...)
		p.Stored.Runner = &pass.RunnerRecord{Provider: "anthropic", ConfiguredModel: "cfg", ReturnedModel: "ret",
			Served: []string{"svc/o.py"}}
		return p
	}
	base := func() Input {
		return Input{Tier: "T3", Passes: []PassIn{runnerSealed("A", a1), runnerSealed("B", b1)}, Receipts: rs, Selected: 3,
			Assessments: []Assessment{decide("A-0001", "keep"), decide("B-0001", "keep")}}
	}

	t.Run("two_runner_passes_reach_T3", func(t *testing.T) {
		if r := Converge(base()); r.ReachedTier != "T3" {
			t.Errorf("reached %s, want T3", r.ReachedTier)
		}
	})

	t.Run("requested_T2_still_reaches_T3", func(t *testing.T) {
		in := base()
		in.Tier = "T2"
		if r := Converge(in); r.ReachedTier != "T3" {
			t.Errorf("requested T2 with two runner passes reached %s, want T3 (computed, never asserted)", r.ReachedTier)
		}
	})

	t.Run("one_harness_pass_stays_T2", func(t *testing.T) {
		in := base()
		in.Passes[1] = sealed("B", b1)
		if r := Converge(in); r.ReachedTier != "T2" {
			t.Errorf("reached %s, want T2", r.ReachedTier)
		}
	})

	t.Run("without_critique_stays_T0", func(t *testing.T) {
		in := base()
		in.WithoutCritique = true
		if r := Converge(in); r.ReachedTier != "T0" {
			t.Errorf("reached %s, want T0", r.ReachedTier)
		}
	})

	t.Run("limit_reason_is_limit_reached", func(t *testing.T) {
		in := base()
		in.Passes[1] = PassIn{Name: "B", State: "failed", Reason: "limit-budget"}
		if r := Converge(in); !r.LimitReached {
			t.Error("a pass failed by a runner limit did not set LimitReached")
		}
		in.Passes[1].Reason = "contamination"
		if r := Converge(in); r.LimitReached {
			t.Error("an ordinary failure set LimitReached")
		}
	})
}
