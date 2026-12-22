// Package converge settles the findings of a run (spec 7.4, 7.5, 7.6, 8.3 and 8.5): proposed
// matches and re-read triggers, the rules an assessment must meet, groups from adjudicated merges,
// the conflict register, policy severity and the run status.
//
// Nothing here reads a file or the clock. The same inputs give the same result, in any order.
package converge

import (
	"sort"

	"github.com/EmminiX/crosslens-cli/internal/pass"
)

// Rank orders severities: a lower number is more severe.
var rank = map[string]int{"P0": 0, "P1": 1, "P2": 2, "P3": 3}

// MoreSevere reports whether severity a outranks b.
func MoreSevere(a, b string) bool { return rank[a] < rank[b] }

// ProposedMatches lists the pairs of findings that might describe one defect: the same control
// family and either the same fingerprint or first spans that overlap in the same file (spec 8.5).
// A pair is only a proposal. It never sets a group, never counts as agreement and confirms
// nothing. Pairs are ordered by finding id.
func ProposedMatches(fs []pass.StoredFinding) [][2]string {
	out := [][2]string{}
	for i := range fs {
		for j := i + 1; j < len(fs); j++ {
			a, b := fs[i], fs[j]
			if (a.SecurityEvidence != nil && a.Severity == "") || (b.SecurityEvidence != nil && b.Severity == "") {
				continue
			}
			if a.ControlFamily != b.ControlFamily {
				continue
			}
			if a.Fingerprint != "" && a.Fingerprint == b.Fingerprint || overlap(a, b) {
				p := [2]string{a.ID, b.ID}
				if p[1] < p[0] {
					p[0], p[1] = p[1], p[0]
				}
				out = append(out, p)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out
}

func overlap(a, b pass.StoredFinding) bool {
	if len(a.SourceSpans) == 0 || len(b.SourceSpans) == 0 {
		return false
	}
	x, y := a.SourceSpans[0], b.SourceSpans[0]
	return pass.NormalisePath(x.Path) == pass.NormalisePath(y.Path) && x.StartLine <= y.EndLine && y.StartLine <= x.EndLine
}

// Triggers returns, for each finding, the re-read triggers of spec 7.4 that apply, in order. Trigger
// 5, a span or anchor corrected at submit, never holds: submit rejects a bad citation and corrects
// nothing. At T1 to T3 trigger 1 or trigger 6 holds for every finding, so every finding needs a
// critique assessment.
func Triggers(fs []pass.StoredFinding, matches [][2]string) map[string][]int {
	by := map[string]pass.StoredFinding{}
	for _, f := range fs {
		by[f.ID] = f
	}
	partners := map[string][]string{}
	for _, m := range matches {
		partners[m[0]] = append(partners[m[0]], m[1])
		partners[m[1]] = append(partners[m[1]], m[0])
	}
	out := map[string][]int{}
	for _, f := range fs {
		t := []int{}
		ps := partners[f.ID]
		if len(ps) == 0 {
			t = append(t, 1)
		}
		for _, p := range ps {
			if o := by[p]; o.Bucket != f.Bucket || o.Severity != f.Severity {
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
		if len(ps) > 0 {
			t = append(t, 6)
		}
		out[f.ID] = t
	}
	return out
}
