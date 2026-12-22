package main

import (
	"regexp"
	"sort"
	"strings"
)

// The shapes of a pass envelope, as the schemas in schemas/ define them. They are used to write
// the canned submissions and to read them back.

type jSpan struct {
	Path   string `json:"path"`
	Start  int    `json:"start_line"`
	End    int    `json:"end_line"`
	Anchor string `json:"anchor"`
	Role   string `json:"role"`
}

type jAbsence struct {
	Patterns    []string `json:"patterns"`
	Scope       string   `json:"scope"`
	ScopeReason *string  `json:"scope_reason"`
}

type jAssertion struct {
	FilesRead []string `json:"files_read"`
	Window    string   `json:"window"`
}

type jFinding struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Claim         string     `json:"claim"`
	Bucket        string     `json:"bucket"`
	Severity      string     `json:"severity"`
	ControlFamily string     `json:"control_family"`
	SourceSpans   []jSpan    `json:"source_spans"`
	Preconditions []string   `json:"preconditions"`
	AbsenceQuery  *jAbsence  `json:"absence_query"`
	Assertion     jAssertion `json:"coverage_assertion"`
}

type jReviewer struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Model string `json:"model"`
}

type jCoverage struct {
	Path   string  `json:"path"`
	State  string  `json:"state"`
	Reason *string `json:"reason"`
}

type jEnvelope struct {
	Schema   string      `json:"schema"`
	Run      string      `json:"run"`
	Pass     string      `json:"pass"`
	Lens     string      `json:"lens"`
	Reviewer jReviewer   `json:"reviewer"`
	Findings []jFinding  `json:"findings"`
	Coverage []jCoverage `json:"coverage"`
}

var spaceRun = regexp.MustCompile(`\s+`)

// fingerprint is the matching key of spec section 8.2: control family, normalised path of the
// first span and its normalised anchor. Bucket, severity and line numbers are not inputs.
func fingerprint(f jFinding) string {
	s := f.SourceSpans[0]
	return f.ControlFamily + "|" + s.Path + "|" + spaceRun.ReplaceAllString(strings.TrimSpace(s.Anchor), " ")
}

func overlap(a, b jSpan) bool {
	return a.Path == b.Path && a.Start <= b.End && b.Start <= a.End
}

// proposedMatches lists, sorted, every pair of findings that spec section 8.5 proposes as a match:
// the same control family and either the same fingerprint or overlapping first spans.
func proposedMatches(fs []jFinding) [][2]string {
	var out [][2]string
	for i := range fs {
		for j := i + 1; j < len(fs); j++ {
			x, y := fs[i], fs[j]
			if x.ControlFamily == y.ControlFamily && (fingerprint(x) == fingerprint(y) || overlap(x.SourceSpans[0], y.SourceSpans[0])) {
				p := [2]string{x.ID, y.ID}
				if p[0] > p[1] {
					p[0], p[1] = p[1], p[0]
				}
				out = append(out, p)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0]+out[i][1] < out[j][0]+out[j][1] })
	return out
}

// triggers returns, per finding, the re-read triggers of spec section 7.4 that apply. Trigger 5
// (a span or anchor corrected at submit) never applies to a canned submission, which is exact.
func triggers(fs []jFinding) map[string][]int {
	byID := map[string]jFinding{}
	for _, f := range fs {
		byID[f.ID] = f
	}
	partners := map[string][]string{}
	for _, m := range proposedMatches(fs) {
		partners[m[0]] = append(partners[m[0]], m[1])
		partners[m[1]] = append(partners[m[1]], m[0])
	}
	out := map[string][]int{}
	for _, f := range fs {
		var t []int
		p := partners[f.ID]
		if len(p) == 0 {
			t = append(t, 1)
		}
		for _, o := range p {
			if byID[o].Bucket != f.Bucket || byID[o].Severity != f.Severity {
				t = append(t, 2)
				break
			}
		}
		if f.AbsenceQuery != nil {
			t = append(t, 3)
		}
		if f.Severity == "P0" || f.Severity == "P1" {
			t = append(t, 4)
		}
		if len(p) > 0 {
			t = append(t, 6)
		}
		out[f.ID] = t
	}
	return out
}
