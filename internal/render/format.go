package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	"github.com/EmminiX/crosslens-cli/internal/runner"
	"github.com/EmminiX/crosslens-cli/internal/sarif"
)

// JSON renders the report as crosslens.report/1. Every string, and every key, goes through the
// redaction step first. The result has sorted keys, so two reports can be compared, and the
// encoder escapes <, > and & so the text stays inert if it is ever embedded in markup. s is the
// redaction step that has learned the snapshot.
func (r Report) JSON(s *redact.Scrubber) ([]byte, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	clean, _, err := s.JSON(raw)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(clean))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// SARIF renders the report as SARIF 2.1.0 from the same Report value, through the same redaction
// step s. Findings that are not confirmed, unadjudicated or unresolved are not results.
func (r Report) SARIF(s *redact.Scrubber) ([]byte, error) {
	findings := make([]pass.StoredFinding, 0, len(r.Findings))
	for _, f := range r.Findings {
		if f.SecurityEvidence == nil || f.SecurityEvidence.Verdict == "confirmed" {
			findings = append(findings, f)
		}
	}
	r.Findings = findings
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var sr sarif.Report
	if err := json.Unmarshal(raw, &sr); err != nil {
		return nil, err
	}
	return sarif.WriteWith(s, sr)
}

// md builds the Markdown report. Every untrusted string is redacted, then escaped.
type md struct {
	b strings.Builder
	s *redact.Scrubber
}

func (m *md) f(format string, a ...any) { fmt.Fprintf(&m.b, format+"\n", a...) }

// t is untrusted text made safe.
func (m *md) t(s string) string {
	c, _ := m.s.String(s)
	return Escape(c)
}

// c is untrusted text as a code span.
func (m *md) c(s string) string {
	r, _ := m.s.String(s)
	return Code(r)
}

func (m *md) list(xs []string) string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = m.c(x)
	}
	return strings.Join(out, ", ")
}

// Markdown renders the report for a person. The tier sentence is the first line, with the
// requested tier when it differs. Observed evidence and model assessment are under separate
// headings, and no report uses the word that says a run found nothing wrong (spec 7.6).
func (r Report) Markdown(s *redact.Scrubber) string {
	m := &md{s: s}
	first := r.TierSentence
	if r.TierNote != nil {
		first += " " + *r.TierNote + "."
	}
	m.f("%s\n", first)
	m.f("# crosslens report\n")
	m.f("Run %s, commit %s, snapshot %s, tool %s.\n", m.c(r.Run), m.c(r.Manifest.ResolvedSHA), m.c(r.Manifest.Snapshot), m.t(r.Manifest.ToolVersion))
	m.f("- Run status: **%s**", r.RunStatus)
	for _, why := range r.PartialReasons {
		m.f("  - %s", m.t(why))
	}
	m.f("- Requested tier %s, reached tier %s.", r.RequestedTier, r.ReachedTier)
	m.f("- Limit reached: %v. Threshold exceeded: %v.\n", r.LimitReached, r.ThresholdExceeded)

	m.f("## Scope\n")
	m.f("| Class | Files | Bytes |\n|---|---|---|")
	sc := r.Scope
	m.f("| Selected | %d | %d |", sc.Selected.Files, sc.Selected.Bytes)
	m.f("| Excluded by the operator | %d | %d |", sc.ExcludedByOperator.Files, sc.ExcludedByOperator.Bytes)
	m.f("| Excluded by policy | %d | %d |", sc.ExcludedByPolicy.Files, sc.ExcludedByPolicy.Bytes)
	m.f("| Not captured | %d | %d |\n", sc.NotCaptured.Files, sc.NotCaptured.Bytes)
	for _, x := range r.Manifest.Exclusions {
		m.f("- %s: %s (%s)", m.c(x.Path), m.t(x.Reason), x.Class)
	}
	m.f("")

	m.f("## Coverage\n")
	for _, p := range r.Passes {
		read := 0
		for _, c := range r.Coverage {
			for _, d := range c.Declared {
				if d.Pass == p.Pass && d.State == "read" {
					read++
				}
			}
		}
		observed, identity := "unknown; no discovery serving record. Declared coverage is the reviewer's statement", ""
		if p.observedSource != "" {
			served := 0
			for _, c := range r.Coverage {
				for _, o := range c.Observed {
					if o.Pass == p.Pass && o.State == "served" {
						served++
					}
				}
			}
			observed = fmt.Sprintf("%d of %d selected files served in full through %s. This does not prove the reviewer read or understood them", served, len(r.Coverage), p.observedSource)
		}
		if p.rec != nil {
			identity = fmt.Sprintf(" Model identity: %s.", m.t(runner.Identity{Provider: p.rec.Provider,
				Configured: p.rec.ConfiguredModel, Returned: p.rec.ReturnedModel}.Wording()))
		}
		m.f("- Pass %s, lens %s, %s, reviewer %s / %s: declared read %d of %d selected files.%s Observed: %s.",
			p.Pass, p.Lens, p.State, m.t(p.Reviewer.Name), m.t(p.Reviewer.Model), read, len(r.Coverage), identity, observed)
	}
	m.f("")

	by := map[string][]pass.StoredFinding{}
	for _, f := range r.Findings {
		group := f.Status
		if e := f.SecurityEvidence; e != nil && e.Verdict != "confirmed" {
			group = e.Verdict
		}
		by[group] = append(by[group], f)
	}
	sev := func(fs []pass.StoredFinding) {
		sort.SliceStable(fs, func(i, j int) bool {
			if fs[i].PolicySeverity != fs[j].PolicySeverity {
				return fs[i].PolicySeverity < fs[j].PolicySeverity
			}
			return fs[i].ID < fs[j].ID
		})
	}
	var live []pass.StoredFinding
	live = append(live, by["confirmed"]...)
	live = append(live, by["unadjudicated"]...)
	sev(live)
	m.f("## Findings\n")
	if len(r.Findings) == 0 && r.RunStatus == "complete" {
		sc := r.Scope
		total := sc.Selected.Files + sc.ExcludedByOperator.Files + sc.ExcludedByPolicy.Files + sc.NotCaptured.Files
		bytes := sc.Selected.Bytes + sc.ExcludedByOperator.Bytes + sc.ExcludedByPolicy.Bytes + sc.NotCaptured.Bytes
		m.f("No findings in the selected scope: %d of %d files, %d of %d bytes.\n", sc.Selected.Files, total, sc.Selected.Bytes, bytes)
	}
	if r.ReachedTier == "T0" && len(live) > 0 {
		m.f("These findings are unadjudicated: the model's assessment stands as written and was not checked.\n")
	}
	last := ""
	for _, f := range live {
		if f.PolicySeverity != last {
			last = f.PolicySeverity
			m.f("### %s\n", last)
		}
		m.finding(r, f)
	}
	for _, sec := range []struct{ status, title string }{{"needs_validation", "Needs validation"}, {"rejected", "Rejected"}, {"unresolved", "Unresolved"}, {"dropped", "Dropped"}, {"merged", "Merged into a group"}} {
		fs := by[sec.status]
		if len(fs) == 0 {
			continue
		}
		sev(fs)
		m.f("## %s\n", sec.title)
		for _, f := range fs {
			m.finding(r, f)
		}
	}

	m.f("## Groups\n")
	if len(r.Groups) == 0 {
		m.f("None. A group exists only where the critique merged findings into one root cause.\n")
	}
	for _, g := range r.Groups {
		m.f("- %s with %s", m.t(g.Target), m.list(g.Members))
	}
	m.f("\n## Conflict register\n")
	if len(r.Conflicts) == 0 {
		m.f("None.\n")
	}
	for _, c := range r.Conflicts {
		var vs []string
		for _, v := range c.Values {
			vs = append(vs, fmt.Sprintf("%s %s", m.t(v.Finding), m.t(v.Value)))
		}
		m.f("- %s, %s: %s. Resolved by %s, shown as %s. Policy keeps the highest severity of the group.", m.t(c.Target), c.Field, strings.Join(vs, "; "), c.ResolutionRule, m.t(c.ShownValue))
	}
	m.f("\n## Limits and spend\n")
	m.f("- Limit reached: %v.", r.LimitReached)
	m.f("- %s.\n", m.t(r.Spend.Statement))
	m.f("## What this report does not say\n")
	m.f("An audit found what it found. The absence of findings is not proof of the absence of defects, and no tier means the repository is secure.")
	return m.b.String()
}

// finding prints one finding: the observed evidence apart from the model's assessment.
func (m *md) finding(r Report, f pass.StoredFinding) {
	m.f("#### %s %s\n", m.t(f.ID), m.t(f.Title))
	shown := f.Severity
	for _, c := range r.Conflicts {
		if c.Target == f.ID && c.Field == "severity" {
			shown = c.ShownValue
		}
	}
	if e := f.SecurityEvidence; e == nil {
		m.f("- Status: %s. Bucket %s, severity %s, policy severity %s. Control family %s.", f.Status, f.Bucket, m.t(shown), f.PolicySeverity, m.t(f.ControlFamily))
	} else {
		m.f("- Security review verdict: %s. Crosslens adjudication: %s.", m.t(e.Verdict), m.t(f.Status))
		switch e.Verdict {
		case "confirmed":
			m.f("- Likelihood %s. Demonstrated impact %s. Overall severity %s.", m.t(e.Likelihood), m.t(e.Impact), m.t(e.Severity))
			if b := e.Boundary; b != nil {
				m.f("- Lower-trust actor: %s. Input: %s. Defeated control: %s.", m.t(b.Actor), m.t(b.Input), m.t(b.Control))
				m.f("- Boundary crossed: %s. Affected resource: %s. Concrete result: %s.", m.t(b.BoundaryCrossed), m.t(b.AffectedResource), m.t(b.Result))
			}
		case "needs_validation":
			m.f("- Unseen fact: %s.", m.t(e.UnseenFact))
			m.f("- Owner check: %s.", m.t(e.OwnerCheck))
		case "rejected":
			m.f("- Reason: %s.", m.t(e.Reason))
		}
	}
	if f.Group != nil {
		m.f("- Group: %s.", m.t(*f.Group))
	}
	m.f("- Claim (as the reviewer wrote it): %s", m.t(f.Claim))
	m.f("\n##### Observed evidence\n\nRecorded by the tool.\n")
	for _, sp := range f.SourceSpans {
		m.f("- Span %s lines %d to %d, role %s, checked against the snapshot.", m.c(sp.Path), sp.StartLine, sp.EndLine, sp.Role)
	}
	for _, id := range f.ProofReceipts {
		m.receipt(r, id)
	}
	var as *struct{ reason, decision string }
	for _, a := range r.Assessments {
		if a.Finding != f.ID {
			continue
		}
		as = &struct{ reason, decision string }{a.Reason, a.Decision}
		for _, id := range a.Receipts {
			m.receipt(r, id)
		}
		if a.SearchAdequacy != nil {
			m.f("- Declared search adequacy: %s.", *a.SearchAdequacy)
		}
	}
	if q := f.AbsenceQuery; q != nil {
		count := "unknown"
		for _, id := range f.ProofReceipts {
			for _, rc := range r.Receipts {
				if rc.ID == id && rc.Kind == "search" && rc.ResultCount != nil {
					count = fmt.Sprint(*rc.ResultCount)
				}
			}
		}
		m.f("\nAbsence claim: %s.\n", sarif.AbsenceLabel)
		m.f("- Patterns: %s. Scope: %s. Matches: %s.", m.list(q.Patterns), m.c(q.Scope), count)
	}
	if as != nil {
		m.f("\n##### Model assessment\n\nDeclared by the model, not observed by the tool: %s. %s", as.decision, m.t(as.reason))
	}
	m.f("")
}

func (m *md) receipt(r Report, id string) {
	for _, rc := range r.Receipts {
		if rc.ID != id {
			continue
		}
		switch rc.Kind {
		case "window":
			for _, sp := range rc.ServedSpans {
				m.f("- Receipt %s: window %s lines %d to %d served, %d redactions.", rc.ID, m.c(sp.Path), sp.StartLine, sp.EndLine, sp.Redactions)
			}
		case "search":
			n := 0
			if rc.ResultCount != nil {
				n = *rc.ResultCount
			}
			m.f("- Receipt %s: search for %s over %s, %d matching lines.", rc.ID, m.list(rc.Query.Patterns), m.c(rc.Query.Scope), n)
		default:
			m.f("- Receipt %s: the cited span was checked at submit.", rc.ID)
		}
	}
}
