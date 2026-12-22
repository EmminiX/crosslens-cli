package main

import (
	"math"
	"strings"
	"testing"
	"time"

	state "github.com/EmminiX/crosslens-cli/internal/run"
)

const fakeKey = "sk-ant-FAKE-key-for-tests-0000000000"

// runRepo prepares a run of the given tier in a fresh repository, with the provider keys unset.
func runRepo(t *testing.T, tier string, extra ...string) string {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	repo, _ := mkrepo(t, subFiles)
	rc, out, e := do(append([]string{"prepare", repo, "--ref", "HEAD", "--tier", tier}, extra...)...)
	if rc != 0 {
		t.Fatalf("prepare: %d %s %s", rc, out, e)
	}
	return strings.TrimSpace(out)
}

func runArgs(run string, extra ...string) []string {
	return append([]string{"run", "--run", run}, extra...)
}

var (
	passA   = []string{"--pass", "A", "--provider", "anthropic", "--model", "claude-haiku-5-5"}
	critRef = []string{"--critique", "--provider", "anthropic", "--model", "claude-haiku-5-5"}
)

func TestRunRefusals(t *testing.T) {
	t.Run("no_budget_is_usage", func(t *testing.T) {
		run := runRepo(t, "T1")
		rc, out, _ := do(runArgs(run, passA...)...)
		wantRefusal(t, rc, out, 2, "no-token-or-cost-budget")
	})

	t.Run("minutes_only_is_usage", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-minutes", "5")
		rc, out, _ := do(runArgs(run, passA...)...)
		wantRefusal(t, rc, out, 2, "no-token-or-cost-budget")
	})

	t.Run("unpriced_under_max_usd", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-usd", "1")
		rc, out, _ := do(runArgs(run, "--pass", "A", "--provider", "anthropic", "--model", "no-such-model")...)
		wantRefusal(t, rc, out, 3, "unpriced-model")
	})

	t.Run("missing_key_names_the_variable", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-usd", "1")
		rc, out, errs := do(runArgs(run, passA...)...)
		wantRefusal(t, rc, out, 3, "missing-key")
		if !strings.Contains(out, "ANTHROPIC_API_KEY") || !strings.Contains(errs, "ANTHROPIC_API_KEY") {
			t.Errorf("the refusal does not name the variable: %q %q", out, errs)
		}
	})

	t.Run("key_value_never_printed", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-tokens", "1000")
		t.Setenv("ANTHROPIC_API_KEY", fakeKey)
		if rc, _, _ := do("abandon", "--run", run, "--pass", "A"); rc != 0 {
			t.Fatalf("abandon: %d", rc)
		}
		rc, out, errs := do(runArgs(run, passA...)...)
		wantRefusal(t, rc, out, 4, "pass-not-open")
		if strings.Contains(out+errs, fakeKey) || strings.Contains(out+errs, fakeKey[:12]) {
			t.Errorf("the key reached output: %q %q", out, errs)
		}
	})

	t.Run("unknown_provider_is_usage", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-tokens", "1000")
		for _, args := range [][]string{
			{"--pass", "A", "--provider", "nope", "--model", "m"},
			{"--pass", "A", "--model", "m"},
			{"--pass", "A", "--provider", "anthropic"},
			{"--pass", "A", "--provider", "anthropic", "--model", ""},
			{"--pass", "A", "--provider", "anthropic", "--model", "m", "--model", "n"},
		} {
			if rc, _, _ := do(runArgs(run, args...)...); rc != 2 {
				t.Errorf("%v: exit %d, want 2", args, rc)
			}
		}
	})

	t.Run("pass_xor_critique", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-tokens", "1000")
		p := []string{"--provider", "anthropic", "--model", "m"}
		for _, args := range [][]string{
			append([]string{"--pass", "A", "--critique"}, p...),
			p,
			append([]string{"--pass", "C"}, p...),
			append([]string{"--pass", "A", "--pass", "B"}, p...),
		} {
			if rc, _, _ := do(runArgs(run, args...)...); rc != 2 {
				t.Errorf("%v: exit %d, want 2", args, rc)
			}
		}
	})

	t.Run("budget_before_key", func(t *testing.T) {
		// The gate runs with no key: a run with no budget must be 2, not 3, and a price check
		// comes before the key check.
		run := runRepo(t, "T1")
		rc, out, _ := do(runArgs(run, "--pass", "A", "--provider", "anthropic", "--model", "no-such-model")...)
		wantRefusal(t, rc, out, 2, "no-token-or-cost-budget")
		run = runRepo(t, "T1", "--max-usd", "1")
		rc, out, _ = do(runArgs(run, "--pass", "A", "--provider", "anthropic", "--model", "no-such-model")...)
		wantRefusal(t, rc, out, 3, "unpriced-model")
	})

	t.Run("critique_refused_at_T0", func(t *testing.T) {
		run := runRepo(t, "T0", "--max-tokens", "1000")
		t.Setenv("ANTHROPIC_API_KEY", fakeKey)
		rc, out, _ := do(runArgs(run, critRef...)...)
		wantRefusal(t, rc, out, 4, "no-critique-at-t0")
	})

	t.Run("critique_needs_sealed_passes", func(t *testing.T) {
		run := runRepo(t, "T2", "--max-tokens", "1000")
		t.Setenv("ANTHROPIC_API_KEY", fakeKey)
		rc, out, _ := do(runArgs(run, critRef...)...)
		wantRefusal(t, rc, out, 4, "pass-open")
		do("abandon", "--run", run, "--pass", "A")
		do("abandon", "--run", run, "--pass", "B")
		rc, out, _ = do(runArgs(run, critRef...)...)
		wantRefusal(t, rc, out, 4, "no-sealed-pass")
	})
}

// A conversion slip would turn a limit off, because zero means unset in the ledger.
func TestRunBudget(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	t.Run("usd_floor_never_unset", func(t *testing.T) {
		if got := runnerBudget(state.Budget{MaxUSD: f(1e-7)}).MaxMicroUSD; got != 1 {
			t.Errorf("1e-7 USD is %d micro-USD, want 1", got)
		}
		if got := runnerBudget(state.Budget{MaxUSD: f(1.5)}).MaxMicroUSD; got != 1_500_000 {
			t.Errorf("1.5 USD is %d micro-USD", got)
		}
	})
	t.Run("usd_overflow_clamped", func(t *testing.T) {
		if got := runnerBudget(state.Budget{MaxUSD: f(1e300)}).MaxMicroUSD; got != math.MaxInt64 {
			t.Errorf("1e300 USD is %d, want MaxInt64", got)
		}
	})
	t.Run("minutes_keep_fractions", func(t *testing.T) {
		if got := runnerBudget(state.Budget{MaxMinutes: f(0.5)}).MaxTime; got != 30*time.Second {
			t.Errorf("0.5 minutes is %v, want 30s", got)
		}
	})
	t.Run("minutes_overflow_clamped", func(t *testing.T) {
		if got := runnerBudget(state.Budget{MaxMinutes: f(1e300)}).MaxTime; got != math.MaxInt64 {
			t.Errorf("1e300 minutes is %d, want a positive clamp", got)
		}
	})
	t.Run("unset_stays_unset", func(t *testing.T) {
		if got := runnerBudget(state.Budget{}); got.MaxTokens != 0 || got.MaxMicroUSD != 0 || got.MaxTime != 0 {
			t.Errorf("an unset budget became %+v", got)
		}
	})
}
