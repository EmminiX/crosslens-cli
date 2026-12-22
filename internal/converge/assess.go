package converge

import (
	"fmt"
	"slices"

	"github.com/EmminiX/crosslens-cli/internal/evidence"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/schema"
)

// Reviewer is the identity a critique declares for itself.
type Reviewer struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Model string `json:"model"`
}

// Assessment is a model's declared judgment about one finding (spec 8.3), as the tool stores it:
// with authority "declared" and the declared reviewer. The tool never calls it observed.
type Assessment struct {
	Schema         string   `json:"schema"`
	Finding        string   `json:"finding"`
	Decision       string   `json:"decision"`
	Reason         string   `json:"reason"`
	Receipts       []string `json:"receipts"`
	NewBucket      *string  `json:"new_bucket"`
	NewSeverity    *string  `json:"new_severity"`
	MergeInto      *string  `json:"merge_into"`
	SearchAdequacy *string  `json:"search_adequacy"`
	Authority      string   `json:"authority"`
	Reviewer       Reviewer `json:"reviewer"`
}

// Status is the status an assessment gives its finding. An absence claim reaches confirmed only
// when the critique judged the search adequate and the search covered the whole inventory (spec
// 8.4): the highest it can reach otherwise is unresolved. A merge makes the finding merged. The
// graph rule for the target is checked separately.
func Status(f pass.StoredFinding, a Assessment) string {
	if e := f.SecurityEvidence; e != nil {
		switch e.Verdict {
		case "rejected":
			return "dropped"
		case "needs_validation":
			return "unresolved"
		}
	}
	switch a.Decision {
	case "drop":
		return "dropped"
	case "merge":
		return "merged"
	case "unresolved":
		return "unresolved"
	}
	if q := f.AbsenceQuery; q != nil && (a.SearchAdequacy == nil || *a.SearchAdequacy != "adequate" || q.Scope != "inventory") {
		return "unresolved"
	}
	return "confirmed"
}

// capped is true for the buckets whose severity cannot exceed P2.
func capped(bucket string) bool { return bucket == "HARDENING" || bucket == "FUTURE_FOOTGUN" }

// aboveImpact applies only to confirmed security evidence.
func aboveImpact(f pass.StoredFinding, severity string) bool {
	if e := f.SecurityEvidence; e != nil && e.Verdict == "confirmed" {
		return MoreSevere(severity, pass.SecurityPriority(e.Impact))
	}
	return false
}

// Adjusted is the bucket and severity a finding has after its assessment.
func Adjusted(f pass.StoredFinding, a Assessment) (bucket, severity string) {
	bucket, severity = f.Bucket, f.Severity
	switch a.Decision {
	case "downgrade":
		severity = *a.NewSeverity
	case "rebucket":
		bucket = *a.NewBucket
		if a.NewSeverity != nil {
			severity = *a.NewSeverity
		}
	}
	if aboveImpact(f, severity) {
		severity = pass.SecurityPriority(f.SecurityEvidence.Impact)
	}
	return bucket, severity
}

// Check applies the rules of spec 8.3 and 8.4 to the assessments of one critique file. prior holds
// the assessments already stored. It returns the errors, each with a stable code, in file order.
// Nothing is applied when there is an error: the file is rejected as a whole.
//
// Every non-merge decision is applied first, and then each merge is checked against the resulting
// statuses, so the result does not depend on the order of the file.
func Check(items []Assessment, run, snapshot string, findings []pass.StoredFinding, receipts []pass.Receipt, prior []Assessment) []schema.Error {
	by := map[string]pass.StoredFinding{}
	for _, f := range findings {
		by[f.ID] = f
	}
	var out []schema.Error
	add := func(code, path, rule string) { out = append(out, schema.Error{Code: code, Path: path, Rule: rule}) }
	seen := map[string]bool{}
	status := map[string]string{}
	for _, a := range prior {
		seen[a.Finding] = true
		if a.Decision != "merge" {
			status[a.Finding] = Status(by[a.Finding], a)
		}
	}
	for i, a := range items {
		at := fmt.Sprintf("/assessments/%d", i)
		f, ok := by[a.Finding]
		switch {
		case !ok:
			add("assessment-transition", at+"/finding", "unknown-finding")
			continue
		case seen[a.Finding]:
			add("assessment-transition", at+"/finding", "once")
			continue
		}
		seen[a.Finding] = true
		if e := f.SecurityEvidence; e != nil && e.Verdict != "confirmed" &&
			!(e.Verdict == "rejected" && a.Decision == "drop" || e.Verdict == "needs_validation" && a.Decision == "unresolved") {
			add("assessment-transition", at+"/decision", "security-verdict")
			continue
		}
		if a.NewSeverity != nil && aboveImpact(f, *a.NewSeverity) {
			add("assessment-transition", at+"/new_severity", "security-impact")
			continue
		}
		bound, unbound := evidence.Bind(receipts, run, snapshot, a.Finding, a.Receipts)
		if len(unbound) > 0 {
			add("receipt-unbound", at+"/receipts", "bound")
			continue
		}
		if a.Decision != "unresolved" && !slices.ContainsFunc(bound, evidence.Observed) {
			add("assessment-missing-receipt", at+"/receipts", "observed")
			continue
		}
		switch a.Decision {
		case "downgrade":
			if a.NewSeverity == nil || !MoreSevere(f.Severity, *a.NewSeverity) {
				add("assessment-transition", at+"/new_severity", "lower")
				continue
			}
		case "rebucket":
			if a.NewBucket == nil || *a.NewBucket == f.Bucket {
				add("assessment-transition", at+"/new_bucket", "changes")
				continue
			}
			sev := f.Severity
			if a.NewSeverity != nil {
				sev = *a.NewSeverity
			}
			if capped(*a.NewBucket) && MoreSevere(sev, "P2") {
				add("assessment-transition", at+"/new_bucket", "severity-rule")
				continue
			}
		}
		if f.AbsenceQuery != nil && slices.Contains([]string{"keep", "downgrade", "rebucket"}, a.Decision) && a.SearchAdequacy == nil {
			add("assessment-adequacy", at+"/search_adequacy", "required")
			continue
		}
		if a.Decision != "merge" {
			status[a.Finding] = Status(f, a)
		}
	}
	for i, a := range items {
		if a.Decision != "merge" || a.MergeInto == nil {
			continue
		}
		at := fmt.Sprintf("/assessments/%d/merge_into", i)
		if _, ok := by[a.Finding]; !ok {
			continue
		}
		t := *a.MergeInto
		switch _, known := by[t]; {
		case !known:
			add("assessment-merge-target", at, fmt.Sprintf("finding %s cannot merge into %s: target must exist", a.Finding, t))
		case t == a.Finding:
			add("assessment-merge-target", at, fmt.Sprintf("finding %s cannot merge into %s: target must be a different finding", a.Finding, t))
		case status[t] != "confirmed":
			targetStatus := status[t]
			if targetStatus == "" {
				targetStatus = "candidate"
			}
			add("assessment-merge-target", at, fmt.Sprintf("finding %s cannot merge into %s: target must be confirmed, got %s", a.Finding, t, targetStatus))
		case aboveImpact(by[t], by[a.Finding].Severity):
			add("assessment-merge-target", at, "security-impact")
		}
	}
	return out
}
