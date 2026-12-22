package run

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type effect struct {
	Entity string   `json:"entity"`
	Before []string `json:"before"`
	After  string   `json:"after"`
}

type transition struct {
	ID        string   `json:"id"`
	Command   string   `json:"command"`
	Effects   []effect `json:"effects"`
	Guard     *string  `json:"guard"`
	ExitCodes []int    `json:"exit_codes"`
	Reason    string   `json:"reason"`
}

type transitions struct {
	RunStates  []string       `json:"run_states"`
	PassStates []string       `json:"pass_states"`
	Pseudo     map[string]any `json:"pseudo_states"`
	Reasons    []string       `json:"failure_reasons"`
	Rows       []transition   `json:"transitions"`
	Attempts   int            `json:"attempt_limit_per_pass"`
	Cap        int            `json:"submission_cap_per_pass"`
}

type exitCodes struct {
	Codes []struct {
		Code    int    `json:"code"`
		Meaning string `json:"meaning"`
	} `json:"codes"`
	Precedence struct {
		Contested []int `json:"contested_codes"`
		Cases     []struct {
			Applies []int `json:"applies"`
			Result  int   `json:"result"`
		} `json:"cases"`
	} `json:"precedence"`
}

func load[T any](t *testing.T, path string) T {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// specTable returns the data rows of the first table after the heading that starts with head.
func specTable(t *testing.T, head string) [][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	in, seen := false, false
	for _, ln := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(ln, head):
			in = true
		case in && strings.HasPrefix(ln, "|"):
			seen = true
			c := strings.Split(strings.Trim(ln, "| "), " | ")
			if !strings.HasPrefix(c[0], "---") && !strings.HasPrefix(c[0], "Code") && !strings.HasPrefix(c[0], "Event") {
				rows = append(rows, c)
			}
		case in && seen:
			return rows
		}
	}
	t.Fatalf("no table under %q", head)
	return nil
}

// problems lists every way the transition table breaks the rules of spec section 7.3.
func problems(tb transitions, codes []int) []string {
	var out []string
	ids := map[string]bool{}
	known := map[string][]string{
		"run":         append([]string{"none", "converged", "unchanged"}, tb.RunStates...),
		"pass":        append([]string{"none", "unchanged"}, tb.PassStates...),
		"assessments": {"none", "stored"},
	}
	for _, r := range tb.Rows {
		if ids[r.ID] {
			out = append(out, r.ID+": duplicate id")
		}
		ids[r.ID] = true
		for _, c := range r.ExitCodes {
			if !slices.Contains(codes, c) {
				out = append(out, fmt.Sprintf("%s: exit code %d is not in the exit table", r.ID, c))
			}
		}
		for _, e := range r.Effects {
			for _, s := range append([]string{e.After}, e.Before...) {
				if !slices.Contains(known[e.Entity], s) {
					out = append(out, fmt.Sprintf("%s: %s state %q is not declared", r.ID, e.Entity, s))
				}
			}
			if e.Entity == "pass" && e.After == "abandoned" && slices.Contains(e.Before, "sealed") {
				out = append(out, r.ID+": a sealed pass cannot be abandoned")
			}
			if e.Entity == "run" && slices.Contains([]string{"complete", "partial", "failed", "abandoned"}, e.After) &&
				slices.ContainsFunc(e.Before, func(s string) bool { return s != "prepared" }) {
				out = append(out, r.ID+": a run reaches a final state only from prepared")
			}
			if e.Entity == "pass" && e.Before[0] == "failed" && e.After == "open" && (r.Guard == nil || !strings.Contains(*r.Guard, "not contamination")) {
				out = append(out, r.ID+": a failed pass reopens without excluding contamination")
			}
		}
	}
	return out
}

// want is one row of spec section 7.3, written out by hand. It is the contract the data file is
// held to, so nothing in it is read from the file under test.
type want struct {
	id, command, reason string
	effects             []effect
	guard               string // "" means the row has no guard, otherwise the exact guard text
	codes               []int
}

var specRows = []want{
	{"T01", "prepare", "", []effect{{"run", []string{"none"}, "prepared"}, {"pass", []string{"none"}, "open"}}, "", []int{0}},
	{"T02", "packet", "", []effect{{"pass", []string{"open"}, "open"}}, "", []int{0}},
	{"T03", "submit", "", []effect{{"pass", []string{"open"}, "sealed"}}, "", []int{0}},
	{"T04", "submit", "", []effect{{"pass", []string{"open"}, "open"}}, "", []int{5}},
	{"T05", "submit", "submission-cap", []effect{{"pass", []string{"open"}, "failed"}}, "", []int{6}},
	{"T06", "submit", "", []effect{{"pass", []string{"sealed"}, "sealed"}}, "", []int{0}},
	{"T07", "submit", "contamination", []effect{{"pass", []string{"open"}, "failed"}}, "", []int{5}},
	{"T08", "run", "", []effect{{"pass", []string{"open"}, "failed"}}, "provider error, timeout, or malformed output after the retry cap", []int{3, 6}},
	{"T09", "run", "", []effect{{"pass", []string{"failed"}, "open"}}, "reason is not contamination, and fewer than two attempts so far", []int{0}},
	{"T10", "abandon", "", []effect{{"pass", []string{"open", "failed"}, "abandoned"}}, "", []int{0}},
	{"T11", "abandon", "", []effect{{"run", []string{"prepared"}, "abandoned"}}, "run not converged", []int{0}},
	{"T12", "submit", "", []effect{{"assessments", []string{"none"}, "stored"}}, "every declared pass is sealed, failed or abandoned, and at least one is sealed", []int{0}},
	{"T13", "converge", "", []effect{{"run", []string{"prepared"}, "complete"}}, "", []int{0}},
	{"T14", "converge", "", []effect{{"run", []string{"prepared"}, "partial"}}, "", []int{7}},
	{"T15", "converge", "", []effect{{"run", []string{"prepared"}, "failed"}}, "", []int{7}},
	{"T16", "converge", "", []effect{{"run", []string{"converged"}, "unchanged"}}, "", []int{0, 7}},
	{"T17", "report", "", []effect{{"run", []string{"converged"}, "unchanged"}}, "", []int{0, 7, 8}},
}

// differences lists every way the table departs from specRows and from the vocabularies of 7.3.
func differences(tb transitions, reasons []string, converged any) []string {
	var out []string
	for _, v := range []struct {
		name      string
		got, want []string
	}{
		{"run states", tb.RunStates, []string{"prepared", "complete", "partial", "failed", "abandoned"}},
		{"pass states", tb.PassStates, []string{"open", "sealed", "failed", "abandoned"}},
		{"failure reasons", reasons, []string{"submission-cap", "contamination"}},
	} {
		if !slices.Equal(v.got, v.want) {
			out = append(out, fmt.Sprintf("%s are %v, spec says %v", v.name, v.got, v.want))
		}
	}
	if fmt.Sprint(converged) != "[complete partial failed]" {
		out = append(out, fmt.Sprintf("converged is %v, spec says [complete partial failed]", converged))
	}
	if len(tb.Rows) != len(specRows) {
		return append(out, fmt.Sprintf("the table has %d rows, spec 7.3 has %d", len(tb.Rows), len(specRows)))
	}
	for i, w := range specRows {
		r := tb.Rows[i]
		if r.ID != w.id || r.Command != w.command || r.Reason != w.reason {
			out = append(out, fmt.Sprintf("row %d: id/command/reason are %s/%s/%q, spec says %s/%s/%q", i, r.ID, r.Command, r.Reason, w.id, w.command, w.reason))
		}
		if !slices.EqualFunc(r.Effects, w.effects, func(a, b effect) bool {
			return a.Entity == b.Entity && a.After == b.After && slices.Equal(a.Before, b.Before)
		}) {
			out = append(out, fmt.Sprintf("%s: effects are %v, spec says %v", w.id, r.Effects, w.effects))
		}
		if !slices.Equal(r.ExitCodes, w.codes) {
			out = append(out, fmt.Sprintf("%s: exit codes are %v, spec says %v", w.id, r.ExitCodes, w.codes))
		}
		got := ""
		if r.Guard != nil {
			got = *r.Guard
		}
		if (r.Guard == nil) != (w.guard == "") || got != w.guard {
			out = append(out, fmt.Sprintf("%s: guard is %q, spec says %q", w.id, got, w.guard))
		}
	}
	return out
}

func TestExitCodesMatchSpec(t *testing.T) {
	ec := load[exitCodes](t, "testdata/exit-codes.json")
	rows := specTable(t, "### 7.2 Exit codes")
	if len(ec.Codes) != 10 || len(rows) != 10 {
		t.Fatalf("want 10 codes in the table and the spec, got %d and %d", len(ec.Codes), len(rows))
	}
	for i, c := range ec.Codes {
		spec := strings.ReplaceAll(rows[i][1], "`", "")
		if n, _ := strconv.Atoi(rows[i][0]); c.Code != i || n != i || c.Meaning != spec {
			t.Errorf("code %d: table %q, spec %q", i, c.Meaning, spec)
		}
	}
}

// precedenceProblems lists every way the precedence data departs from spec 7.2: the contested
// codes are 6, 7 and 8 in that order, and every combination of two or more has one case, lowest wins.
func precedenceProblems(ec exitCodes) []string {
	var out []string
	if !slices.Equal(ec.Precedence.Contested, []int{6, 7, 8}) {
		return []string{fmt.Sprintf("contested codes are %v, spec 7.2 says [6 7 8]", ec.Precedence.Contested)}
	}
	want := 0
	for mask := 1; mask < 8; mask++ {
		var applies []int
		for i, c := range ec.Precedence.Contested {
			if mask&(1<<i) != 0 {
				applies = append(applies, c)
			}
		}
		if len(applies) < 2 {
			continue
		}
		want++
		found := false
		for _, c := range ec.Precedence.Cases {
			if slices.Equal(c.Applies, applies) {
				found = true
				if c.Result != slices.Min(applies) {
					out = append(out, fmt.Sprintf("%v: result %d, lowest is %d", applies, c.Result, slices.Min(applies)))
				}
			}
		}
		if !found {
			out = append(out, fmt.Sprintf("no case for %v", applies))
		}
	}
	if len(ec.Precedence.Cases) != want {
		out = append(out, fmt.Sprintf("want %d cases, got %d", want, len(ec.Precedence.Cases)))
	}
	return out
}

func TestPrecedenceIsLowestWins(t *testing.T) {
	if p := precedenceProblems(load[exitCodes](t, "testdata/exit-codes.json")); len(p) != 0 {
		t.Errorf("precedence data: %v", p)
	}
}

// The reviewer's probe: a changed domain with cases that are self-consistent over it.
func TestPrecedenceRejectsAChangedDomain(t *testing.T) {
	ec := load[exitCodes](t, "testdata/exit-codes.json")
	ec.Precedence.Contested = []int{1, 2, 3}
	type c = struct {
		Applies []int `json:"applies"`
		Result  int   `json:"result"`
	}
	ec.Precedence.Cases = []c{{[]int{1, 2}, 1}, {[]int{1, 3}, 1}, {[]int{2, 3}, 2}, {[]int{1, 2, 3}, 1}}
	if len(precedenceProblems(ec)) == 0 {
		t.Error("contested codes [1 2 3] were accepted")
	}
}

func TestTransitionTable(t *testing.T) {
	tb := load[transitions](t, "testdata/transitions.json")
	ec := load[exitCodes](t, "testdata/exit-codes.json")
	var codes []int
	for _, c := range ec.Codes {
		codes = append(codes, c.Code)
	}
	if rows := specTable(t, "### 7.3 Statuses and transitions"); len(tb.Rows) != len(rows) {
		t.Fatalf("spec has %d transition rows, the table %d", len(rows), len(tb.Rows))
	}
	if tb.Attempts != 2 || tb.Cap != 5 {
		t.Errorf("attempt limit %d and submission cap %d, spec says 2 and 5", tb.Attempts, tb.Cap)
	}
	if p := problems(tb, codes); len(p) != 0 {
		t.Errorf("the table breaks its own rules: %v", p)
	}
	if d := differences(tb, tb.Reasons, tb.Pseudo["converged"]); len(d) != 0 {
		t.Errorf("the table departs from spec 7.3: %v", d)
	}
}

// Each change below keeps the table consistent with its own rules and still departs from the spec.
func TestTransitionContractRejectsPlantedChanges(t *testing.T) {
	cases := map[string]func(*transitions){
		"accepted submit ends open":    func(tb *transitions) { tb.Rows[2].Effects[0].After = "open" },
		"rejected submit exits 0":      func(tb *transitions) { tb.Rows[3].ExitCodes = []int{0} },
		"abandon takes a sealed pass":  func(tb *transitions) { tb.Rows[9].Effects[0].Before = append(tb.Rows[9].Effects[0].Before, "sealed") },
		"a row is dropped":             func(tb *transitions) { tb.Rows = tb.Rows[1:] },
		"a pass state is invented":     func(tb *transitions) { tb.PassStates = append(tb.PassStates, "paused") },
		"cap failure loses its reason": func(tb *transitions) { tb.Rows[4].Reason = "" },
		"reopen loses its guard":       func(tb *transitions) { tb.Rows[8].Guard = nil },
		"reopen guard is a near miss": func(tb *transitions) {
			g := "reason is not contamination, and fewer than three attempts so far"
			tb.Rows[8].Guard = &g
		},
		"converged pseudo-state widens": func(tb *transitions) { tb.Pseudo["converged"] = []any{"complete", "partial", "failed", "prepared"} },
	}
	good := load[transitions](t, "testdata/transitions.json")
	if d := differences(good, good.Reasons, good.Pseudo["converged"]); len(d) != 0 {
		t.Fatalf("the real table is not silent: %v", d)
	}
	for name, mutate := range cases {
		tb := load[transitions](t, "testdata/transitions.json")
		mutate(&tb)
		if len(differences(tb, tb.Reasons, tb.Pseudo["converged"])) == 0 {
			t.Errorf("%s: not reported", name)
		}
	}
}

// The checker is silent on the real table (above) and reports each planted violation.
func TestTransitionCheckerCatchesPlantedViolations(t *testing.T) {
	base := load[transitions](t, "testdata/transitions.json")
	codes := []int{0, 3, 5, 6, 7, 8}
	plant := func(r transition) transitions {
		b := base
		b.Rows = append(slices.Clone(base.Rows), r)
		return b
	}
	cases := map[string]transition{
		"duplicate id":       {ID: "T01"},
		"unknown exit code":  {ID: "T90", ExitCodes: []int{42}},
		"undeclared state":   {ID: "T91", Effects: []effect{{"pass", []string{"open"}, "paused"}}},
		"sealed to abandon":  {ID: "T92", Effects: []effect{{"pass", []string{"sealed"}, "abandoned"}}},
		"final from sealed":  {ID: "T93", Effects: []effect{{"run", []string{"complete"}, "partial"}}},
		"reopen contaminate": {ID: "T94", Effects: []effect{{"pass", []string{"failed"}, "open"}}},
	}
	for name, r := range cases {
		if len(problems(plant(r), codes)) == 0 {
			t.Errorf("%s: not reported", name)
		}
	}
	if p := problems(base, codes); len(p) != 0 {
		t.Errorf("the real table is not silent: %v", p)
	}
}
