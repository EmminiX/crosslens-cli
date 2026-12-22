package converge

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/EmminiX/crosslens-cli/internal/pass"
)

// PassIn is one declared pass as the run holds it. Stored is set when the pass is sealed.
type PassIn struct {
	Name, State, Reason string
	Stored              *pass.StoredPass
}

// Input is everything a convergence depends on.
type Input struct {
	Tier            string // the requested tier
	CoverageMode    string // full, sample, or declared (empty is the legacy declared default)
	Passes          []PassIn
	Receipts        []pass.Receipt
	Assessments     []Assessment
	WithoutCritique bool     // the operator's explicit downgrade to the T0 rules
	CritiqueLimit   string   // the runner limit kind the critique failed on, "" when it did not
	Selected        int      // files in the inventory
	SelectedPaths   []string // the inventory paths, so observed coverage counts only the selection
	NotCaptured     int      // files of the "not captured" class
}

// CoverageSummary keeps declared and tool-served coverage separate. Nil observations mean the
// pass has no serving source, not that it served zero files.
type CoverageSummary struct {
	Selected           int   `json:"selected"`
	DeclaredRead       *int  `json:"declared_read"`
	ObservedFull       *int  `json:"observed_full"`
	FullRequirementMet *bool `json:"full_requirement_met"`
}

// Group is a target and the findings the critique merged into it (spec 8.5).
type Group struct {
	Target  string   `json:"target"`
	Members []string `json:"members"`
}

// Value is one finding's value of a disputed field.
type Value struct {
	Finding string `json:"finding"`
	Value   string `json:"value"`
}

// Conflict is one entry of the conflict register: a group whose members disagree. Policy never
// takes the lower value: policy_severity of the target stays the highest in the group.
type Conflict struct {
	Target         string  `json:"target"`
	Field          string  `json:"field"`
	Values         []Value `json:"values"`
	ResolutionRule string  `json:"resolution_rule"`
	ShownValue     string  `json:"shown_value"`
}

// Adjustment records a critique that changed bucket or severity (spec 8.2).
type Adjustment struct {
	OriginalBucket   string `json:"original_bucket"`
	OriginalSeverity string `json:"original_severity"`
	Assessment       string `json:"assessment"`
}

// Result is the converged state. Summary counts are not stored: a report computes them from the
// rows.
type Result struct {
	Schema          string                     `json:"schema"`
	ReachedTier     string                     `json:"reached_tier"`
	RunStatus       string                     `json:"run_status"`
	PartialReasons  []string                   `json:"partial_reasons"`
	LimitReached    bool                       `json:"limit_reached"`
	Adjudicated     bool                       `json:"adjudicated"`
	Findings        []pass.StoredFinding       `json:"findings"`
	Groups          []Group                    `json:"groups"`
	Conflicts       []Conflict                 `json:"conflicts"`
	ProposedMatches [][2]string                `json:"proposed_matches"`
	CoverageMode    string                     `json:"coverage_mode"`
	CoverageSummary map[string]CoverageSummary `json:"coverage_summary"`
}

// Outstanding lists the findings that still need a critique assessment, in id order.
func Outstanding(in Input) []string {
	fs := findings(in)
	have := map[string]bool{}
	for _, a := range in.Assessments {
		have[a.Finding] = true
	}
	out := []string{}
	for _, f := range fs {
		if !have[f.ID] {
			out = append(out, f.ID)
		}
	}
	return out
}

func findings(in Input) []pass.StoredFinding {
	var fs []pass.StoredFinding
	for _, p := range in.Passes {
		if p.State == "sealed" && p.Stored != nil {
			fs = append(fs, p.Stored.Findings...)
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].ID < fs[j].ID })
	return fs
}

// Converge settles the findings and decides the run status (spec 7.3, 7.4, 7.5 and 7.6). The caller
// has checked that no declared pass is open and that, when a critique is needed, no assessment is
// outstanding.
func Converge(in Input) Result {
	fs := findings(in)
	sealed := 0
	for _, p := range in.Passes {
		if p.State == "sealed" {
			sealed++
		}
	}
	r := Result{Schema: "crosslens.converged/1", PartialReasons: []string{}, Findings: fs, Groups: []Group{}, Conflicts: []Conflict{}, CoverageMode: coverageMode(in.CoverageMode), CoverageSummary: CoverageSummaries(in)}
	r.Adjudicated = !in.WithoutCritique && in.Tier != "T0"
	r.ReachedTier = "T0"
	if r.Adjudicated && sealed > 0 {
		// T3 is computed from what happened, never asserted from what was asked (D4): both declared
		// passes must be sealed with a runner record.
		runners := 0
		for _, p := range in.Passes {
			if p.State == "sealed" && p.Stored != nil && p.Stored.Runner != nil {
				runners++
			}
		}
		if runners >= 2 {
			r.ReachedTier = "T3"
		} else {
			r.ReachedTier = map[int]string{1: "T1", 2: "T2"}[sealed]
		}
	}
	r.ProposedMatches = ProposedMatches(fs)

	if r.Adjudicated {
		r.Findings, r.Groups, r.Conflicts = adjudicate(fs, in)
	} else {
		for i := range r.Findings {
			f := &r.Findings[i]
			f.Status = "unadjudicated"
			if e := f.SecurityEvidence; e != nil && e.Verdict != "confirmed" {
				f.Status = Status(*f, Assessment{})
			}
		}
	}

	var why []string
	for _, p := range in.Passes {
		switch {
		case p.State == "failed":
			why = append(why, fmt.Sprintf("pass %s failed: %s", p.Name, p.Reason))
			if p.Reason == "submission-cap" || strings.HasPrefix(p.Reason, "limit-") {
				r.LimitReached = true
			}
		case p.State == "abandoned":
			why = append(why, fmt.Sprintf("pass %s was abandoned", p.Name))
		case p.State == "sealed" && p.Stored != nil:
			if n := p.Stored.Ledger.Declared["skipped"] + p.Stored.Ledger.Declared["failed"]; n > 0 {
				why = append(why, fmt.Sprintf("pass %s did not read %d of %d selected files", p.Name, n, in.Selected))
			}
		}
	}
	if r.CoverageMode == "sample" {
		why = append(why, "coverage mode sample")
	}
	if r.CoverageMode == "full" {
		for _, p := range in.Passes {
			s := r.CoverageSummary[p.Name]
			if s.FullRequirementMet == nil || !*s.FullRequirementMet {
				served := 0
				if s.ObservedFull != nil {
					served = *s.ObservedFull
				}
				why = append(why, fmt.Sprintf("pass %s: full coverage unmet (%d/%d files served in full)", p.Name, served, in.Selected))
			}
		}
	}
	if in.NotCaptured > 0 {
		why = append(why, fmt.Sprintf("%d files were not captured", in.NotCaptured))
	}
	if in.CritiqueLimit != "" {
		r.LimitReached = true
		why = append(why, "the critique failed on the "+in.CritiqueLimit+" limit")
	}
	if in.WithoutCritique && in.Tier != "T0" {
		why = append(why, "the operator converged without a critique")
	}
	if sealed > 0 && r.ReachedTier != in.Tier {
		why = append(why, fmt.Sprintf("requested %s, reached %s", in.Tier, r.ReachedTier))
	}
	r.PartialReasons = append(r.PartialReasons, why...)
	switch {
	case sealed == 0:
		r.RunStatus = "failed"
	case len(why) > 0:
		r.RunStatus = "partial"
	default:
		r.RunStatus = "complete"
	}
	return r
}

func coverageMode(mode string) string {
	if mode == "" {
		return "declared"
	}
	return mode
}

// CoverageSummaries calculates independent per-pass counts without pooling runner, discovery, or
// critique evidence. It is also used by status while a peer remains open. ObservedFull counts
// distinct served paths that are in the selected set: a repeated or out-of-scope path does not
// raise it.
func CoverageSummaries(in Input) map[string]CoverageSummary {
	out := map[string]CoverageSummary{}
	full := coverageMode(in.CoverageMode) == "full"
	selected := map[string]bool{}
	for _, p := range in.SelectedPaths {
		selected[p] = true
	}
	for _, p := range in.Passes {
		s := CoverageSummary{Selected: in.Selected}
		if p.State == "sealed" && p.Stored != nil {
			declared := p.Stored.Ledger.Declared["read"]
			s.DeclaredRead = &declared
			var served []string
			known := false
			if p.Stored.Runner != nil {
				served, known = p.Stored.Runner.Served, true
			} else if p.Stored.DiscoveryServed != nil {
				served, known = *p.Stored.DiscoveryServed, true
			}
			if known {
				n := 0
				seen := map[string]bool{}
				for _, path := range served {
					if selected[path] && !seen[path] {
						seen[path] = true
						n++
					}
				}
				s.ObservedFull = &n
			}
		}
		if full {
			ok := s.DeclaredRead != nil && s.ObservedFull != nil && *s.DeclaredRead == in.Selected && *s.ObservedFull == in.Selected
			s.FullRequirementMet = &ok
		}
		out[p.Name] = s
	}
	return out
}

// adjudicate applies the assessments: statuses, adjustments, groups from merges, policy severity
// and the conflict register.
func adjudicate(fs []pass.StoredFinding, in Input) ([]pass.StoredFinding, []Group, []Conflict) {
	as := map[string]Assessment{}
	for _, a := range in.Assessments {
		as[a.Finding] = a
	}
	rc := map[string]pass.Receipt{}
	for _, r := range in.Receipts {
		rc[r.ID] = r
	}
	evidence := func(id string) int {
		n := 0
		for _, rid := range as[id].Receipts {
			if r := rc[rid]; r.IssuedTo == "critique" && (r.Kind == "window" || r.Kind == "search") {
				n++
			}
		}
		return n
	}
	idx := map[string]int{}
	for i := range fs {
		f := &fs[i]
		idx[f.ID] = i
		a := as[f.ID]
		f.Status = Status(*f, a)
		b, s := Adjusted(*f, a)
		if b != f.Bucket || s != f.Severity {
			f.Adjustments = Adjustment{OriginalBucket: f.Bucket, OriginalSeverity: f.Severity, Assessment: f.ID}
		}
		f.Bucket, f.Severity, f.PolicySeverity = b, s, s
	}
	members := map[string][]string{}
	for _, f := range fs {
		if a := as[f.ID]; a.Decision == "merge" && a.MergeInto != nil {
			members[*a.MergeInto] = append(members[*a.MergeInto], f.ID)
		}
	}
	targets := make([]string, 0, len(members))
	for t := range members {
		targets = append(targets, t)
	}
	sort.Strings(targets)
	var groups []Group
	var conflicts []Conflict
	for _, t := range targets {
		ms := members[t]
		sort.Strings(ms)
		groups = append(groups, Group{t, ms})
		all := append([]string{t}, ms...)
		sort.Strings(all)
		for _, id := range all {
			g := t
			fs[idx[id]].Group = &g
		}
		// Policy takes the highest severity of the group, so a merge cannot hide a defect.
		tf := &fs[idx[t]]
		for _, id := range ms {
			if severity := fs[idx[id]].Severity; MoreSevere(severity, tf.PolicySeverity) && !aboveImpact(*tf, severity) {
				tf.PolicySeverity = severity
			}
		}
		// One entry for each field the group disagrees on, severity first: it is what policy reads.
		for _, field := range []string{"severity", "bucket"} {
			if c, ok := conflict(t, field, all, fs, idx, evidence); ok {
				conflicts = append(conflicts, c)
			}
		}
	}
	if groups == nil {
		groups = []Group{}
	}
	if conflicts == nil {
		conflicts = []Conflict{}
	}
	return fs, groups, conflicts
}

// conflict records a disagreement on one field inside a group (spec 7.5). More observed evidence
// wins. On equal evidence a severity conflict shows the lower severity and the register keeps the
// higher one. A bucket conflict on equal evidence shows the target's bucket, the one the critique
// kept.
func conflict(target, field string, ids []string, fs []pass.StoredFinding, idx map[string]int, evidence func(string) int) (Conflict, bool) {
	get := func(id string) string { return fs[idx[id]].Severity }
	if field == "bucket" {
		get = func(id string) string { return fs[idx[id]].Bucket }
	}
	vals := map[string]bool{}
	for _, id := range ids {
		vals[get(id)] = true
	}
	if len(vals) < 2 {
		return Conflict{}, false
	}
	c := Conflict{Target: target, Field: field}
	best := -1
	for _, id := range ids {
		c.Values = append(c.Values, Value{id, get(id)})
		best = max(best, evidence(id))
	}
	var top []string
	for _, id := range ids {
		if evidence(id) == best {
			top = append(top, get(id))
		}
	}
	// ponytail: top evidence tie when top values disagree
	tie := slices.ContainsFunc(top, func(v string) bool { return v != top[0] })
	switch {
	case field == "severity":
		// The lowest severity among the findings with the most evidence.
		c.ShownValue = slices.MaxFunc(top, func(a, b string) int { return rank[a] - rank[b] })
		c.ResolutionRule = "more-evidence-wins"
		if tie {
			c.ResolutionRule = "conservative-severity"
		}
	default:
		c.ShownValue, c.ResolutionRule = get(target), "agreement-adjudicated"
		if !tie && evidence(target) != best {
			c.ShownValue, c.ResolutionRule = top[0], "more-evidence-wins"
		}
	}
	return c, true
}
