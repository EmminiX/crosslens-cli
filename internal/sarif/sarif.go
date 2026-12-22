// Package sarif renders a converged report as SARIF 2.1.0 (spec section 11). It is a pure
// function: Write takes the report and returns bytes, and reads nothing else.
//
// Report and its parts mirror the fields of crosslens.report/1 that SARIF needs, with the same
// JSON names, so the report JSON unmarshals straight into Report. Anything else in it is ignored.
//
// Order of operations in Write, each step on the output of the one before:
//
//  1. Redact every string of the report (package redact), keys and values, after decoding. The
//     redaction step refuses a string that still holds a secret outside the markers it wrote there.
//  2. Check the structure. Errors name the finding's position and the field, never a value.
//  3. Cap the length of each free-text field.
//  4. Escape: markup and control characters become inert text, paths become percent-encoded.
//  5. Marshal, then check that neither the redacted report nor the output holds a value the
//     redaction step learned. No marker holds one, so no text is trusted. Any hit means a bug,
//     and Write fails closed.
package sarif

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/EmminiX/crosslens-cli/internal/redact"
)

type Count struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

type Span struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Role      string `json:"role"`
}

type Absence struct {
	Patterns    []string `json:"patterns"`
	Scope       string   `json:"scope"`
	ScopeReason *string  `json:"scope_reason"`
}

type Finding struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Claim          string   `json:"claim"`
	Bucket         string   `json:"bucket"`
	Severity       string   `json:"severity"`
	ControlFamily  string   `json:"control_family"`
	SourceSpans    []Span   `json:"source_spans"`
	Preconditions  []string `json:"preconditions"`
	AbsenceQuery   *Absence `json:"absence_query"`
	Standard       string   `json:"standard,omitempty"`
	Fingerprint    string   `json:"fingerprint"`
	Group          *string  `json:"group"`
	PolicySeverity string   `json:"policy_severity"`
	ProofReceipts  []string `json:"proof_receipts"`
	Status         string   `json:"status"`
}

type Receipt struct {
	ID          string `json:"id"`
	IssuedTo    string `json:"issued_to"`
	Finding     string `json:"finding"`
	Kind        string `json:"kind"`
	ResultCount *int   `json:"result_count"`
}

type Report struct {
	Run               string   `json:"run"`
	RequestedTier     string   `json:"requested_tier"`
	ReachedTier       string   `json:"reached_tier"`
	TierSentence      string   `json:"tier_sentence"`
	TierNote          *string  `json:"tier_note"`
	RunStatus         string   `json:"run_status"`
	PartialReasons    []string `json:"partial_reasons"`
	LimitReached      bool     `json:"limit_reached"`
	ThresholdExceeded bool     `json:"threshold_exceeded"`
	Manifest          struct {
		ToolVersion string `json:"tool_version"`
	} `json:"manifest"`
	Scope struct {
		Selected           Count `json:"selected"`
		ExcludedByOperator Count `json:"excluded_by_operator"`
		ExcludedByPolicy   Count `json:"excluded_by_policy"`
		NotCaptured        Count `json:"not_captured"`
	} `json:"scope"`
	Findings []Finding `json:"findings"`
	Receipts []Receipt `json:"receipts"`
}

// AbsenceLabel is printed with every absence finding in every format (spec 8.4, rule 7).
const AbsenceLabel = "search-backed absence claim, not proof that the control is missing"

// Field limits of the finding schema. Longer text is cut after redaction.
const (
	maxTitle, maxClaim, maxLine = 200, 1000, 1024
	maxList                     = 10
)

var (
	idRe     = regexp.MustCompile(`^[AB]-[0-9]{4}$`)
	receipt  = regexp.MustCompile(`^R-[0-9]{4,}$`)
	hexRe    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	familyRe = regexp.MustCompile(`^[a-z][a-z-]*$`)
	runRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	versRe   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$`)
)

var (
	buckets  = set("BLOCKER", "CONFIG_HAZARD", "HARDENING", "FUTURE_FOOTGUN", "DOC_DRIFT")
	sevs     = set("P0", "P1", "P2", "P3")
	roles    = set("sink", "source", "guard", "entry_point", "config", "doc")
	tiers    = set("T0", "T1", "T2", "T3")
	statuses = set("candidate", "unadjudicated", "confirmed", "merged", "dropped", "unresolved")
	runStats = set("complete", "partial", "failed", "abandoned")
	level    = map[string]string{"P0": "error", "P1": "error", "P2": "warning", "P3": "note"}
	emitted  = set("confirmed", "unadjudicated", "unresolved")
)

func set(v ...string) map[string]bool {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	return m
}

// SARIF output. Only what is written is declared.
type (
	log struct {
		Version string `json:"version"`
		Runs    []run  `json:"runs"`
	}
	run struct {
		Tool       tool           `json:"tool"`
		Results    []result       `json:"results"`
		Properties map[string]any `json:"properties"`
	}
	tool struct {
		Driver driver `json:"driver"`
	}
	driver struct {
		Name            string `json:"name"`
		SemanticVersion string `json:"semanticVersion"`
		Rules           []rule `json:"rules"`
	}
	rule struct {
		ID               string  `json:"id"`
		ShortDescription message `json:"shortDescription"`
	}
	message struct {
		Text string `json:"text"`
	}
	result struct {
		RuleID              string            `json:"ruleId"`
		RuleIndex           int               `json:"ruleIndex"`
		Level               string            `json:"level"`
		Message             message           `json:"message"`
		Locations           []location        `json:"locations"`
		RelatedLocations    []location        `json:"relatedLocations,omitempty"`
		PartialFingerprints map[string]string `json:"partialFingerprints"`
		Properties          map[string]any    `json:"properties"`
	}
	location struct {
		ID               *int     `json:"id,omitempty"`
		PhysicalLocation physical `json:"physicalLocation"`
		Message          *message `json:"message,omitempty"`
	}
	physical struct {
		ArtifactLocation struct {
			URI string `json:"uri"`
		} `json:"artifactLocation"`
		Region struct {
			StartLine int `json:"startLine"`
			EndLine   int `json:"endLine"`
		} `json:"region"`
	}
)

// FingerprintKey is the partialFingerprints key that carries the finding fingerprint.
const FingerprintKey = "crosslensFingerprint/v1"

// Write renders r. Findings come out ordered by id, one result per confirmed, unadjudicated or
// unresolved finding, so two findings with one fingerprint are two results.
func Write(r Report) ([]byte, error) { return WriteWith(new(redact.Scrubber), r) }

// WriteWith is Write with the redaction step sc, which has learned the snapshot and the windows
// served, so a value whose shape is lost in one field is still removed there.
func WriteWith(sc *redact.Scrubber, r Report) ([]byte, error) {
	in, err := json.Marshal(r)
	if err != nil {
		return nil, errors.New("sarif: report is not encodable")
	}
	clean, _, err := sc.JSON(in)
	if err != nil {
		return nil, err
	}
	r = Report{}
	if err := json.Unmarshal(clean, &r); err != nil {
		return nil, errors.New("sarif: report is not decodable")
	}
	l, err := build(r)
	if err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return nil, errors.New("sarif: output is not encodable")
	}
	if err := verify(sc, clean, out); err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// verify is the last step. Neither the redacted original (clean, before escaping) nor the escaped
// output may hold a learned value. Shapes are not checked here: sc.JSON checked each string it
// redacted against the markers it wrote in it, and escaping rewrites control characters into
// visible text, which can build a secret shape that the original did not have, so shapes are never
// derived from escaped text.
func verify(sc *redact.Scrubber, clean, out []byte) error {
	if sc.KnownLeaks(string(clean)) || sc.KnownLeaks(string(out)) {
		return errors.New("sarif: redaction check failed on the output")
	}
	return nil
}

func build(r Report) (log, error) {
	if !runRe.MatchString(r.Run) || !versRe.MatchString(r.Manifest.ToolVersion) ||
		!tiers[r.RequestedTier] || !tiers[r.ReachedTier] || !runStats[r.RunStatus] {
		return log{}, errors.New("sarif: invalid run header")
	}
	fs := append([]Finding(nil), r.Findings...)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].ID < fs[j].ID })

	ruleIDs := map[string]bool{}
	for i, f := range fs {
		if err := check(i, f); err != nil {
			return log{}, err
		}
		if i > 0 && fs[i-1].ID == f.ID {
			return log{}, fmt.Errorf("sarif: finding %d: duplicate id", i)
		}
		if emitted[f.Status] {
			ruleIDs[f.Bucket+"/"+f.ControlFamily] = true
		}
	}
	rules := []rule{}
	index := map[string]int{}
	for id := range ruleIDs {
		rules = append(rules, rule{ID: id})
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
	for i := range rules {
		index[rules[i].ID] = i
		rules[i].ShortDescription = message{strings.Replace(rules[i].ID, "/", " ", 1)}
	}
	results := []result{}
	for i, f := range fs {
		if !emitted[f.Status] {
			continue
		}
		count := 0
		if f.AbsenceQuery != nil {
			c, ok := submitSearch(f, r.Receipts)
			if !ok {
				return log{}, fmt.Errorf("sarif: finding %d: absence_query has no single submit search receipt", i)
			}
			count = c
		}
		res := makeResult(f, count)
		res.RuleID = f.Bucket + "/" + f.ControlFamily
		res.RuleIndex = index[res.RuleID]
		results = append(results, res)
	}
	props := map[string]any{
		"run":                r.Run,
		"requested_tier":     r.RequestedTier,
		"reached_tier":       r.ReachedTier,
		"tier_sentence":      text(r.TierSentence, 500),
		"run_status":         r.RunStatus,
		"limit_reached":      r.LimitReached,
		"threshold_exceeded": r.ThresholdExceeded,
		"partial_reasons":    texts(r.PartialReasons, 200, 1<<20),
		"scope": map[string]Count{
			"selected": r.Scope.Selected, "excluded_by_operator": r.Scope.ExcludedByOperator,
			"excluded_by_policy": r.Scope.ExcludedByPolicy, "not_captured": r.Scope.NotCaptured,
		},
	}
	if r.TierNote != nil {
		props["tier_note"] = text(*r.TierNote, 200)
	}
	return log{
		Version: "2.1.0",
		Runs: []run{{
			Tool:       tool{driver{"crosslens", r.Manifest.ToolVersion, rules}},
			Results:    results,
			Properties: props,
		}},
	}, nil
}

// check fails closed on anything a result is built from. Errors carry the position and a field
// name from this file, never a value.
func check(i int, f Finding) error {
	bad := func(what string) error { return fmt.Errorf("sarif: finding %d: invalid %s", i, what) }
	switch {
	case !idRe.MatchString(f.ID):
		return bad("id")
	case !buckets[f.Bucket]:
		return bad("bucket")
	case !sevs[f.Severity]:
		return bad("severity")
	case !sevs[f.PolicySeverity]:
		return bad("policy_severity")
	case !statuses[f.Status]:
		return bad("status")
	case !familyRe.MatchString(f.ControlFamily):
		return bad("control_family")
	case !hexRe.MatchString(f.Fingerprint):
		return bad("fingerprint")
	case f.Group != nil && !idRe.MatchString(*f.Group):
		return bad("group")
	}
	for _, id := range f.ProofReceipts {
		if !receipt.MatchString(id) {
			return bad("proof_receipts")
		}
	}
	if !emitted[f.Status] {
		return nil
	}
	if len(f.SourceSpans) == 0 {
		return bad("source_spans")
	}
	for _, sp := range f.SourceSpans {
		if !roles[sp.Role] || sp.StartLine < 1 || sp.EndLine < sp.StartLine {
			return bad("source_spans")
		}
		if _, ok := uri(sp.Path); !ok {
			return bad("path")
		}
	}
	if f.AbsenceQuery != nil && entry(f.SourceSpans) < 0 {
		return bad("absence_query: no entry_point span")
	}
	return nil
}

// entry is the index of the first entry_point span, or -1.
func entry(spans []Span) int {
	for i, sp := range spans {
		if sp.Role == "entry_point" {
			return i
		}
	}
	return -1
}

func makeResult(f Finding, matchCount int) result {
	primary := 0
	if f.AbsenceQuery != nil {
		primary = entry(f.SourceSpans)
	}
	res := result{
		Level:               level[f.PolicySeverity],
		Message:             message{text(f.Title, maxTitle) + ": " + text(f.Claim, maxClaim)},
		PartialFingerprints: map[string]string{FingerprintKey: f.Fingerprint},
	}
	for k, sp := range f.SourceSpans {
		loc := place(sp)
		if k == primary {
			res.Locations = []location{loc}
			continue
		}
		n := k
		loc.ID, loc.Message = &n, &message{sp.Role}
		res.RelatedLocations = append(res.RelatedLocations, loc)
	}
	p := map[string]any{
		"finding": f.ID, "status": f.Status, "bucket": f.Bucket, "severity": f.Severity,
		"policy_severity": f.PolicySeverity, "control_family": f.ControlFamily,
		"proof_receipts": nonNil(f.ProofReceipts),
	}
	if f.Group != nil {
		p["group"] = *f.Group
	}
	if f.Standard != "" {
		p["standard"] = text(f.Standard, 200)
	}
	if len(f.Preconditions) > 0 {
		p["preconditions"] = texts(f.Preconditions, 200, maxList)
	}
	if q := f.AbsenceQuery; q != nil {
		a := map[string]any{"label": AbsenceLabel, "patterns": texts(q.Patterns, 200, 8), "scope": text(q.Scope, maxLine)}
		if q.ScopeReason != nil {
			a["scope_reason"] = text(*q.ScopeReason, 200)
		}
		a["match_count"] = matchCount
		p["absence"] = a
	}
	res.Properties = p
	return res
}

// submitSearch finds the one search the tool ran at submit for this finding: listed in its
// proof_receipts, kind search, issued to the pass that made the claim, with a count. Searches
// the critique ran for itself are other receipts. Zero or several matches give false.
func submitSearch(f Finding, receipts []Receipt) (int, bool) {
	var found []Receipt
	for _, rc := range receipts {
		if rc.Finding == f.ID && rc.Kind == "search" && rc.IssuedTo == f.ID[:1] && slices.Contains(f.ProofReceipts, rc.ID) {
			found = append(found, rc)
		}
	}
	if len(found) != 1 || found[0].ResultCount == nil {
		return 0, false
	}
	return *found[0].ResultCount, true
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func place(sp Span) location {
	var l location
	l.PhysicalLocation.ArtifactLocation.URI, _ = uri(sp.Path)
	l.PhysicalLocation.Region.StartLine, l.PhysicalLocation.Region.EndLine = sp.StartLine, sp.EndLine
	return l
}

// uri turns a repository-relative path into a relative URI reference. Every byte outside the
// unreserved set is percent-encoded, colons included, so that a first segment such as "a:b" can
// never read as a scheme. Empty, dot and dot-dot segments, a leading slash and an over-long path
// are refused.
func uri(path string) (string, bool) {
	if path == "" || len(path) > maxLine || !utf8.ValidString(path) {
		return "", false
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if s == "" || s == "." || s == ".." {
			return "", false
		}
		var b strings.Builder
		for j := 0; j < len(s); j++ {
			c := s[j]
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
				b.WriteByte(c)
			} else {
				fmt.Fprintf(&b, "%%%02X", c)
			}
		}
		segs[i] = b.String()
	}
	return strings.Join(segs, "/"), true
}

// text caps s at n runes, then makes it inert. Redaction already happened, so the cut cannot
// leave a prefix of a secret that no longer matches a shape.
func text(s string, n int) string { return plain(capRunes(s, n)) }

func texts(in []string, n, max int) []string {
	out := []string{}
	for i, s := range in {
		if i == max {
			break
		}
		out = append(out, text(s, n))
	}
	return out
}

func capRunes(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-3]) + "..."
}

// plain makes text inert for viewers that render markup and for terminals: HTML and link
// characters become entities, and control, format and line-separator characters become visible
// \u{...} text. Newline and tab stay.
func plain(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '[':
			b.WriteString("&#91;")
		case r == ']':
			b.WriteString("&#93;")
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == ' ' || r == ' ':
			fmt.Fprintf(&b, "\\u{%04x}", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
