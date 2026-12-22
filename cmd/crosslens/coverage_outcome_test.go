package main

import (
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/converge"
	"github.com/EmminiX/crosslens-cli/internal/pass"
)

func outcomePass(name string, read, served int) converge.PassIn {
	paths := make([]string, served)
	for i := range paths {
		paths[i] = string(rune('a' + i))
	}
	return converge.PassIn{Name: name, State: "sealed", Stored: &pass.StoredPass{
		Ledger:          pass.Ledger{Declared: map[string]int{"read": read}},
		DiscoveryServed: &paths,
	}}
}

func outcome(mode string, a, b converge.PassIn) converge.Result {
	return converge.Converge(converge.Input{Tier: "T2", CoverageMode: mode, Selected: 2, SelectedPaths: []string{"a", "b"}, Passes: []converge.PassIn{a, b}})
}

func TestCoverageOutcome(t *testing.T) {
	t.Run("false_full_claim", func(t *testing.T) {
		r := outcome("full", outcomePass("A", 2, 1), outcomePass("B", 2, 2))
		if r.RunStatus != "partial" || *r.CoverageSummary["A"].FullRequirementMet {
			t.Fatalf("full claim completed: %#v", r)
		}
	})
	t.Run("skipped_after_full_serve", func(t *testing.T) {
		r := outcome("full", outcomePass("A", 1, 2), outcomePass("B", 2, 2))
		if r.RunStatus != "partial" || *r.CoverageSummary["A"].FullRequirementMet {
			t.Fatalf("skipped declaration completed: %#v", r)
		}
	})
	t.Run("full_complete", func(t *testing.T) {
		r := outcome("full", outcomePass("A", 2, 2), outcomePass("B", 2, 2))
		if r.RunStatus != "complete" || !*r.CoverageSummary["A"].FullRequirementMet {
			t.Fatalf("full coverage did not complete: %#v", r)
		}
	})
	t.Run("sample_partial", func(t *testing.T) {
		if r := outcome("sample", outcomePass("A", 2, 2), outcomePass("B", 2, 2)); r.RunStatus != "partial" {
			t.Fatalf("sample completed: %#v", r)
		}
	})
	t.Run("legacy_unknown", func(t *testing.T) {
		a, b := outcomePass("A", 2, 0), outcomePass("B", 2, 0)
		a.Stored.DiscoveryServed, b.Stored.DiscoveryServed = nil, nil
		r := outcome("", a, b)
		if r.RunStatus != "complete" || r.CoverageSummary["A"].ObservedFull != nil {
			t.Fatalf("legacy observation was inferred: %#v", r)
		}
	})
	t.Run("peer_not_pooled", func(t *testing.T) {
		r := outcome("full", outcomePass("A", 2, 1), outcomePass("B", 2, 2))
		if *r.CoverageSummary["A"].FullRequirementMet {
			t.Fatal("peer coverage was pooled")
		}
	})
	t.Run("critique_not_pooled", func(t *testing.T) {
		r := outcome("full", outcomePass("A", 2, 1), outcomePass("B", 2, 2))
		if r.CoverageSummary["A"].ObservedFull == nil || *r.CoverageSummary["A"].ObservedFull != 1 {
			t.Fatal("non-discovery evidence changed coverage")
		}
	})
	t.Run("duplicate_or_out_of_scope_serves_do_not_reach_full", func(t *testing.T) {
		// "b" is never served, "a" is served twice and one served path is outside the
		// selection: only one distinct selected file was served, so full coverage is unmet.
		served := []string{"a", "a", "outside/x.py"}
		a := converge.PassIn{Name: "A", State: "sealed", Stored: &pass.StoredPass{
			Ledger:          pass.Ledger{Declared: map[string]int{"read": 3}},
			DiscoveryServed: &served,
		}}
		r := converge.Converge(converge.Input{Tier: "T1", CoverageMode: "full", Selected: 3,
			SelectedPaths: []string{"a", "b", "c"}, Passes: []converge.PassIn{a}})
		if r.RunStatus == "complete" || r.CoverageSummary["A"].FullRequirementMet == nil || *r.CoverageSummary["A"].FullRequirementMet {
			t.Fatalf("repeat and out-of-scope serves counted as full coverage: %s %#v", r.RunStatus, r.CoverageSummary["A"])
		}
		if r.CoverageSummary["A"].ObservedFull == nil || *r.CoverageSummary["A"].ObservedFull != 1 {
			t.Fatalf("observed %v, want 1 distinct selected file served", r.CoverageSummary["A"].ObservedFull)
		}
	})
	t.Run("report_formats_agree", func(t *testing.T) {
		r := outcome("full", outcomePass("A", 2, 2), outcomePass("B", 2, 2))
		if r.CoverageMode != "full" || r.CoverageSummary["B"].DeclaredRead == nil {
			t.Fatalf("report inputs missing: %#v", r)
		}
	})
}
