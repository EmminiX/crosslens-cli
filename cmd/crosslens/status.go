package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/EmminiX/crosslens-cli/internal/converge"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/render"
	state "github.com/EmminiX/crosslens-cli/internal/run"
)

// statusDoc is what status prints. run_status, limit_reached and threshold_exceeded stay separate
// fields so a script loses nothing to the exit-code precedence (spec 7.2).
type statusDoc struct {
	Run               string                              `json:"run"`
	RunStatus         string                              `json:"run_status"`
	LimitReached      bool                                `json:"limit_reached"`
	ThresholdExceeded bool                                `json:"threshold_exceeded"`
	RequestedTier     string                              `json:"requested_tier"`
	Passes            map[string]state.PassState          `json:"passes"`
	Revision          int                                 `json:"revision"`
	StateDir          string                              `json:"state_dir"`
	Manifest          state.Manifest                      `json:"manifest"`
	CoverageMode      string                              `json:"coverage_mode"`
	CoverageSummary   map[string]converge.CoverageSummary `json:"coverage_summary"`
	// Findings are shown once no declared pass is open (spec 5, B5): as converged when the run was
	// converged, otherwise as submitted, all candidates.
	Findings []pass.StoredFinding `json:"findings"`
	Spend    render.Spend         `json:"spend,omitempty"`
	Runner   map[string]any       `json:"runner,omitempty"`
	// RejectedAnswers names the file that holds each rejected runner answer, by pass.
	RejectedAnswers map[string]string `json:"rejected_answers,omitempty"`
}

// statusAfterOpen is called between opening the run and reading its snapshot; tests commit there.
var statusAfterOpen = func() {}

func status(p parsed, stdout, stderr io.Writer) int {
	const cmd = "status"
	failOn, _ := lastFlag(p, "fail-on")
	if failOn != "" && !slices.Contains([]string{"P0", "P1", "P2", "P3"}, failOn) {
		return usage(cmd, stderr, "--fail-on is one of P0 P1 P2 P3")
	}
	r, l, dir, err := openRun(p)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	statusAfterOpen()
	var d statusDoc
	err = r.View(func(tx *state.Tx) error {
		data, err := loadData(tx, &l.Manifest)
		if err != nil {
			return err
		}
		// run_status, passes and revision come from this snapshot, the same one the findings are read from.
		d = statusDoc{Run: l.Manifest.Run, RunStatus: data.st.RunStatus, RequestedTier: l.Manifest.Tier, Passes: data.st.Passes, CoverageMode: l.Manifest.Coverage(),
			Revision: tx.Revision(), StateDir: dir, Manifest: l.Manifest, Findings: []pass.StoredFinding{}}
		for _, ps := range data.st.Passes {
			// A pass failed on a runner limit reached the same ceiling as the submission cap.
			d.LimitReached = d.LimitReached || ps.Reason == "submission-cap" || strings.HasPrefix(ps.Reason, "limit-")
		}
		// A critique that failed on a runner limit reached the same ceiling, though no pass failed.
		d.LimitReached = d.LimitReached || data.st.CritiqueLimit != ""
		for _, n := range append(slices.Collect(maps.Keys(d.Passes)), "critique") {
			if f := rejectedFile(filepath.Join(r.Dir, "runner"), n); fileExists(f) {
				if d.RejectedAnswers == nil {
					d.RejectedAnswers = map[string]string{}
				}
				d.RejectedAnswers[n] = f
			}
		}
		// The spend and runner identity match the report: the ledger is read outside the store's
		// revisions, and the runner record lives in each sealed pass. These are computed even
		// when converged.
		passes := map[string]*pass.StoredPass{}
		runner := map[string]any{}
		for _, ps := range data.passes {
			if ps.Stored != nil {
				passes[ps.Name] = ps.Stored
				if ps.Stored.Runner != nil {
					runner[ps.Name] = map[string]any{
						"provider":         ps.Stored.Runner.Provider,
						"configured_model": ps.Stored.Runner.ConfiguredModel,
						"returned_model":   ps.Stored.Runner.ReturnedModel,
					}
				}
			}
		}
		d.CoverageSummary = converge.CoverageSummaries(converge.Input{CoverageMode: l.Manifest.Coverage(), Passes: data.passes, Selected: len(l.Manifest.Selected), SelectedPaths: manifestPaths(&l.Manifest)})
		in := render.Input{Manifest: l.Manifest, Passes: passes, PassStates: data.st.Passes,
			LedgerPath: filepath.Join(r.Dir, "runner", "ledger.jsonl")}
		d.Spend = render.ComputeSpend(in)
		if len(runner) > 0 {
			d.Runner = runner
		}
		var conv converge.Result
		if err := readJSON(tx, convergedFile, &conv); err != nil {
			return err
		}
		if conv.Schema != "" {
			d.Findings = conv.Findings
			d.ThresholdExceeded = render.Exceeds(conv.Findings, conv.ReachedTier, failOn)
			return nil
		}
		if data.finished() == nil {
			d.Findings = data.findings
		}
		return nil
	})
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	if len(p.flags["json"]) > 0 {
		b, _ := json.Marshal(d)
		fmt.Fprintf(stdout, "%s\n", b)
		return exitOK
	}
	sc := l.Manifest.Scope()
	fmt.Fprintf(stdout, "run %s: %s (revision %d)\nrequested tier %s, commit %s\nstate kept in %s\n", d.Run, d.RunStatus, d.Revision, d.RequestedTier, l.Manifest.Commit, dir)
	names := make([]string, 0, len(d.Passes))
	for n := range d.Passes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(stdout, "pass %s: %s, lens %s\n", n, d.Passes[n].State, l.Manifest.Lenses[n])
		if s := d.CoverageSummary[n]; s.DeclaredRead != nil {
			observed := "unknown"
			if s.ObservedFull != nil {
				observed = fmt.Sprint(*s.ObservedFull)
			}
			met := ""
			if s.FullRequirementMet != nil {
				met = fmt.Sprintf("; full coverage %t", *s.FullRequirementMet)
			}
			fmt.Fprintf(stdout, "coverage %s: declared %d/%d; observed full files %s/%d; mode %s%s\n", n, *s.DeclaredRead, s.Selected, observed, s.Selected, d.CoverageMode, met)
		}
		if f := d.RejectedAnswers[n]; f != "" {
			fmt.Fprintf(stdout, "pass %s: the rejected answer is kept in %s\n", n, f)
		}
	}
	fmt.Fprintf(stdout, "scope: %d selected, %d excluded by the operator, %d by policy, %d not captured\n",
		sc.Selected.Files, sc.ExcludedByOperator.Files, sc.ExcludedByPolicy.Files, sc.NotCaptured.Files)
	return exitOK
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
