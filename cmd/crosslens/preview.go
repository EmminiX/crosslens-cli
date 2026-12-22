package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// tokenEstimate is a rough upper estimate, four bytes to a token, labelled as an estimate wherever
// it is shown.
func tokenEstimate(size int64) int64 { return (size + 3) / 4 }

type previewFile struct {
	snapshot.File
	Tokens int64 `json:"token_estimate"`
}

// previewDoc is what preview prints. It calls no model and sends nothing anywhere.
type previewDoc struct {
	Run                 string                 `json:"run"`
	Commit              string                 `json:"commit"`
	Ref                 string                 `json:"ref"`
	Snapshot            string                 `json:"snapshot"`
	RequestedTier       string                 `json:"requested_tier"`
	CoverageMode        string                 `json:"coverage_mode"`
	SourceTokensPerPass int64                  `json:"source_tokens_per_pass"`
	DeclaredPasses      int                    `json:"declared_passes"`
	SourceByClass       []sourceClass          `json:"source_by_class"`
	SourceClasses       []sourceClass          `json:"source_classes,omitempty"`
	CostEstimate        costEstimateDoc        `json:"cost_estimate"`
	Selected            []previewFile          `json:"selected"`
	Excluded            []snapshot.Excluded    `json:"excluded"`
	NotCaptured         []snapshot.NotCaptured `json:"not_captured"`
	Scope               snapshot.Scope         `json:"scope"`
	TokenEstimate       int64                  `json:"token_estimate_total"`
	WorkingTree         snapshot.Difference    `json:"working_tree_difference"`
	Exposure            exposure               `json:"exposure"`
}

type exposure struct {
	SelectedBytes int64  `json:"selected_bytes"`
	Packet        string `json:"packet"`
	HarnessReads  string `json:"harness_reads"`
	Redaction     string `json:"redaction"`
}

func preview(p parsed, stdout, stderr io.Writer) int {
	const cmd = "preview"
	l, _, err := loadRun(p)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	m := &l.Manifest
	passes := len(m.Passes)
	if passes == 0 {
		passes = 1
	}
	var totalTokens int64
	for _, f := range m.Selected {
		t := tokenEstimate(f.Size)
		var ok bool
		totalTokens, ok = add64(totalTokens, t)
		if !ok {
			return refuse(cmd, estimateOverflowError{}, stdout, stderr)
		}
	}
	ce, costLine, err := parsePreviewCost(p, totalTokens, passes)
	if err != nil {
		if errors.Is(err, estimateOverflowError{}) {
			return refuse(cmd, estimateOverflowError{}, stdout, stderr)
		}
		return usage(cmd, stderr, "%v", err)
	}
	classes := classifySource(m.Selected)
	covMode := m.Coverage()
	d := previewDoc{Run: m.Run, Commit: m.Commit, Ref: m.Ref, Snapshot: m.Digest, RequestedTier: m.Tier,
		CoverageMode: covMode, SourceTokensPerPass: totalTokens, DeclaredPasses: passes,
		SourceByClass: classes, SourceClasses: classes, CostEstimate: ce,
		Selected: []previewFile{}, Excluded: m.Excluded, NotCaptured: m.NotCaptured, Scope: m.Scope(),
		TokenEstimate: totalTokens,
		WorkingTree:   snapshot.NewReader(background(), &m.Snapshot).Difference()}
	for _, f := range m.Selected {
		t := tokenEstimate(f.Size)
		d.Selected = append(d.Selected, previewFile{f, t})
	}
	d.Exposure = exposure{
		SelectedBytes: d.Scope.Selected.Bytes,
		Packet:        "A packet for a harness holds policy, the inventory with paths, sizes and digests, the schema and the lens. No file content. Harness transmission is controlled by the host. Provider not known to crosslens.",
		HarnessReads:  "A harness that reads the repository itself sends whatever files it opens, raw and unredacted, to its own provider. crosslens does not see or limit these reads. The selected byte count is the expected upper bound.",
		Redaction:     "crosslens redacts high-confidence token shapes in what it serves. Redaction is imperfect and cannot cover a harness reading source files directly.",
	}
	if len(p.flags["json"]) > 0 {
		b, _ := json.Marshal(d)
		fmt.Fprintf(stdout, "%s\n", b)
		return exitOK
	}
	fmt.Fprintf(stdout, "run %s  commit %s  requested tier %s\n", d.Run, d.Commit, d.RequestedTier)
	fmt.Fprintf(stdout, "%s\n", previewCoverageText(d.CoverageMode))
	fmt.Fprintf(stdout, "%s\n", costLine)
	fmt.Fprintf(stdout, "\nselected: %d files, %d bytes, about %d tokens (an estimate)\n", d.Scope.Selected.Files, d.Scope.Selected.Bytes, d.TokenEstimate)
	for _, c := range d.SourceByClass {
		fmt.Fprintf(stdout, "  class %s: %d files, %d bytes, ~%d tokens\n", c.Class, c.Files, c.Bytes, c.SourceTokens)
	}
	for _, f := range d.Selected {
		fmt.Fprintf(stdout, "  %q  %d bytes  ~%d tokens\n", f.Path, f.Size, f.Tokens)
	}
	fmt.Fprintf(stdout, "\nexcluded: %d by the operator, %d by policy\n", d.Scope.ExcludedByOperator.Files, d.Scope.ExcludedByPolicy.Files)
	for _, x := range d.Excluded {
		fmt.Fprintf(stdout, "  %q  %s\n", x.Path, x.Reason)
	}
	fmt.Fprintf(stdout, "\nnot captured: %d files, %d bytes", d.Scope.NotCaptured.Files, d.Scope.NotCaptured.Bytes)
	if d.Scope.NotCaptured.Files > 0 {
		fmt.Fprint(stdout, " (the run can only end partial)")
	}
	fmt.Fprintln(stdout)
	for _, n := range d.NotCaptured {
		fmt.Fprintf(stdout, "  %q  %s\n", n.Path, n.Reason)
	}
	w := d.WorkingTree
	fmt.Fprintf(stdout, "\nworking tree against the snapshot (information only, never audited): ref moved %v (ref no longer resolves: %v), %d modified, %d missing\n", w.RefMoved, w.RefGone, len(w.Modified), len(w.Missing))
	for _, p := range w.Modified {
		fmt.Fprintf(stdout, "  modified %q\n", p)
	}
	for _, p := range w.Missing {
		fmt.Fprintf(stdout, "  missing %q\n", p)
	}
	fmt.Fprintf(stdout, "\nexposure: up to %d bytes\n  %s\n  %s\n  %s\n", d.Exposure.SelectedBytes, d.Exposure.Packet, d.Exposure.HarnessReads, d.Exposure.Redaction)
	return exitOK
}
