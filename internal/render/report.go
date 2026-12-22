// Package render turns the converged state of a run into the report (spec 11). Markdown and JSON
// are built from the same Report value, so they cannot disagree, and summary counts are computed
// from the rows at render time and never stored.
//
// Order of operations for every untrusted string: redact, cap, escape (package redact). Findings
// and assessments were written by a model that read hostile input, so they are data, never markup.
package render

import (
	"encoding/json"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/converge"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/runner"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// TierSentence is the fixed sentence of each tier (spec 9). No flag removes it.
var TierSentence = map[string]string{
	"T0": "Single-pass audit. Citations were checked by the tool. The model's assessments were not adjudicated. No second opinion was taken.",
	"T1": "Single reviewer with a recorded re-read of its own findings.",
	"T2": "Two passes, declared separate by the operator. Separation was not enforced by crosslens.",
	"T3": "Two passes with mechanically isolated capabilities.",
}

const noPass = "No pass was sealed, so there is no audit result."

// Input is the committed state a report is made from.
type Input struct {
	Manifest    state.Manifest
	Passes      map[string]*pass.StoredPass // the sealed passes
	Receipts    []pass.Receipt
	Assessments []converge.Assessment
	Result      converge.Result
	PassStates  map[string]state.PassState
	FailOn      string // "", or P0 to P3
	LedgerPath  string // path to runner/ledger.jsonl, or "" when no runner was used
}

type exclusion struct {
	Path   string `json:"path"`
	Class  string `json:"class"`
	Reason string `json:"reason"`
	Size   int64  `json:"size"`
}

type reviewer struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Model string `json:"model"`
}

type manifestDoc struct {
	ToolVersion   string          `json:"tool_version"`
	Snapshot      string          `json:"snapshot"`
	ResolvedSHA   string          `json:"resolved_sha"`
	PolicyDigest  string          `json:"policy_digest"`
	RequestedTier string          `json:"requested_tier"`
	Declared      []string        `json:"declared_passes"`
	Lenses        map[string]any  `json:"lenses"`
	Budget        map[string]any  `json:"budget"`
	Inventory     []inventoryFile `json:"inventory"`
	Exclusions    []exclusion     `json:"exclusions"`
}

type inventoryFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type passDoc struct {
	Pass          string   `json:"pass"`
	State         string   `json:"state"`
	Lens          string   `json:"lens"`
	Reviewer      reviewer `json:"reviewer"`
	ReturnedModel *string  `json:"returned_model"`

	rec            *pass.RunnerRecord // the runner record, for the Markdown identity and observed line
	observedSource string
}

type declared struct {
	Pass   string  `json:"pass"`
	State  string  `json:"state"`
	Reason *string `json:"reason"`
}

type observed struct {
	Pass  string `json:"pass"`
	State string `json:"state"`
}

type coverageDoc struct {
	Path     string     `json:"path"`
	Declared []declared `json:"declared"`
	Observed []observed `json:"observed"`
}

type Spend struct {
	Measured       bool     `json:"measured"`
	Tokens         *int64   `json:"tokens"`
	USD            *float64 `json:"usd"`
	PricesRecorded *string  `json:"prices_recorded_on"`
	Statement      string   `json:"statement"`
}

// Report is crosslens.report/1.
type Report struct {
	Schema            string                `json:"schema"`
	Run               string                `json:"run"`
	RequestedTier     string                `json:"requested_tier"`
	ReachedTier       string                `json:"reached_tier"`
	TierSentence      string                `json:"tier_sentence"`
	TierNote          *string               `json:"tier_note"`
	RunStatus         string                `json:"run_status"`
	PartialReasons    []string              `json:"partial_reasons"`
	LimitReached      bool                  `json:"limit_reached"`
	ThresholdExceeded bool                  `json:"threshold_exceeded"`
	Manifest          manifestDoc           `json:"manifest"`
	Passes            []passDoc             `json:"passes"`
	Scope             snapshot.Scope        `json:"scope"`
	Coverage          []coverageDoc         `json:"coverage"`
	Findings          []pass.StoredFinding  `json:"findings"`
	Receipts          []pass.Receipt        `json:"receipts"`
	Assessments       []converge.Assessment `json:"assessments"`
	Groups            []converge.Group      `json:"groups"`
	Conflicts         []converge.Conflict   `json:"conflicts"`
	RunNotes          []string              `json:"run_notes"`
	Spend             Spend                 `json:"spend"`
}

// Counted reports whether a finding counts toward --fail-on: confirmed, and at T0 unadjudicated,
// each at its policy severity (spec 7.2).
func Counted(f pass.StoredFinding, reached string) bool {
	return f.Status == "confirmed" || (reached == "T0" && f.Status == "unadjudicated")
}

// Exceeds reports whether a counted finding is at or above the threshold.
func Exceeds(fs []pass.StoredFinding, reached, failOn string) bool {
	if failOn == "" {
		return false
	}
	for _, f := range fs {
		if Counted(f, reached) && !converge.MoreSevere(failOn, f.PolicySeverity) {
			return true
		}
	}
	return false
}

// Build makes the report from the committed state.
func Build(in Input) Report {
	m, res := in.Manifest, in.Result
	r := Report{Schema: "crosslens.report/1", Run: m.Run, RequestedTier: m.Tier, ReachedTier: res.ReachedTier,
		TierSentence: TierSentence[res.ReachedTier], RunStatus: res.RunStatus, PartialReasons: nonNil(res.PartialReasons),
		LimitReached: res.LimitReached, Scope: m.Scope(), Findings: res.Findings, Receipts: in.Receipts, Assessments: in.Assessments,
		Groups: res.Groups, Conflicts: res.Conflicts, RunNotes: []string{"coverage mode: " + m.Coverage()}}
	if len(in.Passes) == 0 {
		r.TierSentence = noPass
	}
	// The T3 sentence is built from the two records, so "different models" never appears when
	// the returned ids match, and the unconfirmed wording appears when one is empty (spec 9
	// rule 5).
	if res.ReachedTier == "T3" {
		if a, b := runnerRecord(in, "A"), runnerRecord(in, "B"); a != nil && b != nil {
			r.TierSentence = runner.T3Sentence(identity(a), identity(b))
		}
	}
	if m.Tier != res.ReachedTier && len(in.Passes) > 0 {
		note := "Requested " + m.Tier + ", reached " + res.ReachedTier
		r.TierNote = &note
	}
	r.ThresholdExceeded = Exceeds(res.Findings, res.ReachedTier, in.FailOn)
	if r.Groups == nil {
		r.Groups = []converge.Group{}
	}
	if r.Conflicts == nil {
		r.Conflicts = []converge.Conflict{}
	}
	if r.Findings == nil {
		r.Findings = []pass.StoredFinding{}
	}
	if r.Receipts == nil {
		r.Receipts = []pass.Receipt{}
	}
	if r.Assessments == nil {
		r.Assessments = []converge.Assessment{}
	}
	r.Spend = ComputeSpend(in)

	lenses := map[string]any{"A": m.Lenses["A"], "B": nil}
	if l, ok := m.Lenses["B"]; ok {
		lenses["B"] = l
	}
	budget := map[string]any{"max_tokens": nil, "max_usd": nil, "max_minutes": nil}
	if m.Budget.MaxTokens != nil {
		budget["max_tokens"] = *m.Budget.MaxTokens
	}
	if m.Budget.MaxUSD != nil {
		budget["max_usd"] = *m.Budget.MaxUSD
	}
	if m.Budget.MaxMinutes != nil {
		budget["max_minutes"] = *m.Budget.MaxMinutes
	}
	r.Manifest = manifestDoc{ToolVersion: m.Tool, Snapshot: m.Digest, ResolvedSHA: m.Commit, PolicyDigest: m.Policy,
		RequestedTier: m.Tier, Declared: m.Passes, Lenses: lenses, Budget: budget, Inventory: []inventoryFile{}, Exclusions: []exclusion{}}
	for _, f := range m.Selected {
		r.Manifest.Inventory = append(r.Manifest.Inventory, inventoryFile{f.Path, f.Size, f.SHA256})
	}
	for _, x := range m.Excluded {
		r.Manifest.Exclusions = append(r.Manifest.Exclusions, exclusion{x.Path, x.Class, x.Reason, x.Size})
	}
	for _, x := range m.NotCaptured {
		r.Manifest.Exclusions = append(r.Manifest.Exclusions, exclusion{x.Path, "not-captured", x.Reason, x.Size})
	}
	sort.Slice(r.Manifest.Exclusions, func(i, j int) bool { return r.Manifest.Exclusions[i].Path < r.Manifest.Exclusions[j].Path })

	for _, name := range m.Passes {
		d := passDoc{Pass: name, State: in.PassStates[name].State, Lens: m.Lenses[name], Reviewer: reviewer{"harness", "not submitted", "not submitted"}}
		if sp := in.Passes[name]; sp != nil {
			_ = json.Unmarshal(sp.Reviewer, &d.Reviewer)
			d.rec = sp.Runner
			if sp.Runner != nil {
				d.observedSource = "broker"
			} else if sp.DiscoveryServed != nil {
				d.observedSource = "discovery windows"
			}
			if sp.Runner != nil && sp.Runner.ReturnedModel != "" {
				rm := sp.Runner.ReturnedModel
				d.ReturnedModel = &rm
			}
		}
		r.Passes = append(r.Passes, d)
	}
	for _, f := range m.Selected {
		row := coverageDoc{Path: f.Path, Declared: []declared{}, Observed: []observed{}}
		for _, name := range m.Passes {
			sp := in.Passes[name]
			if sp == nil {
				continue
			}
			for _, c := range sp.Coverage {
				if c.Path == f.Path {
					row.Declared = append(row.Declared, declared{name, c.State, c.Reason})
				}
			}
			row.Observed = append(row.Observed, observed{name, observedState(sp, f.Path)})
		}
		r.Coverage = append(r.Coverage, row)
	}
	return r
}

func runnerRecord(in Input, name string) *pass.RunnerRecord {
	if sp := in.Passes[name]; sp != nil {
		return sp.Runner
	}
	return nil
}

func identity(rec *pass.RunnerRecord) runner.Identity {
	return runner.Identity{Provider: rec.Provider, Configured: rec.ConfiguredModel, Returned: rec.ReturnedModel}
}

// observedState is the tool's own serving log for one file and pass (spec 8.6): served by the
// broker, not served by it, or not observable because the harness read the files itself.
func observedState(sp *pass.StoredPass, path string) string {
	if sp == nil {
		return "not-observable"
	}
	if sp.Runner != nil && slices.Contains(sp.Runner.Served, path) {
		return "served"
	}
	if sp.Runner == nil && sp.DiscoveryServed != nil && slices.Contains(*sp.DiscoveryServed, path) {
		return "served"
	}
	if sp.Runner == nil && sp.DiscoveryServed == nil {
		return "not-observable"
	}
	return "not-served"
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ComputeSpend reads the run's budget ledger and the price table to produce the spend object.
// A run with no ledger or no charges keeps the default statement. When a harness pass was also
// submitted, the statement includes that the harness spend was not measured.
func ComputeSpend(in Input) Spend {
	out := Spend{Statement: "spend not measured and not bounded by crosslens"}
	if in.LedgerPath == "" {
		return out
	}
	tokens, microUSD, models, err := runner.LedgerTotals(in.LedgerPath)
	if err != nil || tokens == 0 {
		return out
	}
	prices, err := runner.DefaultPrices()
	if err != nil {
		return out
	}
	out.Measured = true
	out.Tokens = &tokens
	// Older ledgers have no unpriced marker, so check every model before quoting a total.
	completePrice := microUSD >= 0
	var oldest time.Time
	for _, pm := range models {
		p, err := prices.Lookup(pm.Provider, pm.Model)
		if err != nil {
			completePrice = false
			continue
		}
		if t, err := time.Parse("2006-01-02", p.RecordedOn); err == nil && (oldest.IsZero() || t.Before(oldest)) {
			oldest = t
		}
	}
	if !completePrice || oldest.IsZero() {
		out.Statement = "tokens measured with incomplete recorded pricing for the models charged"
	} else {
		usd := float64(microUSD) / 1e6
		usd = math.Round(usd*1e6) / 1e6 // round to 6 decimal places
		out.USD = &usd
		d := oldest.Format("2006-01-02")
		out.PricesRecorded = &d
		out.Statement = "computed from prices recorded on " + d
	}
	// Harness sentence when a harness pass is also present alongside runner charges.
	hasHarness := false
	hasRunner := false
	for _, name := range in.Manifest.Passes {
		sp := in.Passes[name]
		if sp != nil && sp.Runner != nil {
			hasRunner = true
		} else if sp != nil || in.PassStates[name].State == "sealed" {
			hasHarness = true
		}
	}
	if hasRunner && hasHarness {
		out.Statement += ". Spend for passes submitted through a harness was not measured"
	} else if !hasRunner && hasHarness {
		// Harness-only: revert to the default.
		out.Measured = false
		out.Tokens = nil
		out.USD = nil
		out.PricesRecorded = nil
		out.Statement = "spend not measured and not bounded by crosslens"
	}
	return out
}
