package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

var lensNames = []string{"contract", "control-flow", "chain", "security"}

// prepare pins a repository state and declares the run (spec 7.1, plan M2). Everything that can
// refuse does so before anything is written: the state directory is checked against the
// repository, the capture runs on Git objects, an empty selection is refused, and only then is the
// run created.
func prepare(p parsed, stdout, stderr io.Writer) int {
	const cmd = "prepare"
	one := func(name string) (string, bool) {
		v := p.flags[name]
		if len(v) != 1 {
			return "", false
		}
		return v[0], true
	}
	ref, ok := one("ref")
	if !ok {
		return usage(cmd, stderr, "give --ref exactly once")
	}
	tier, ok := one("tier")
	if !ok || (tier != "T0" && tier != "T1" && tier != "T2" && tier != "T3") {
		return usage(cmd, stderr, "give --tier exactly once, one of T0 T1 T2 T3")
	}
	coverage := "declared"
	if v, found := p.flags["coverage"]; found {
		if len(v) != 1 || (v[0] != "full" && v[0] != "sample" && v[0] != "declared") {
			return usage(cmd, stderr, "give --coverage at most once, one of full sample declared")
		}
		coverage = v[0]
	}
	passes := []string{"A"}
	if tier == "T2" || tier == "T3" {
		passes = append(passes, "B")
	}
	lenses := map[string]string{"A": "contract", "B": "control-flow"}
	given := map[string]bool{}
	for _, l := range p.flags["lens"] {
		pass, name, ok := strings.Cut(l, "=")
		if !ok || !slices.Contains(passes, pass) || !slices.Contains(lensNames, name) || given[pass] {
			return usage(cmd, stderr, "--lens %q: want A=<lens> or B=<lens> once for a declared pass, lens one of %s", l, strings.Join(lensNames, " "))
		}
		given[pass], lenses[pass] = true, name
	}
	if !slices.Contains(passes, "B") {
		delete(lenses, "B")
	}
	var b state.Budget
	if v := p.flags["max-tokens"]; len(v) > 1 {
		return usage(cmd, stderr, "give --max-tokens at most once")
	} else if len(v) == 1 {
		n, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil || n < 1 {
			return usage(cmd, stderr, "--max-tokens must be a positive whole number")
		}
		b.MaxTokens = &n
	}
	for name, into := range map[string]**float64{"max-usd": &b.MaxUSD, "max-minutes": &b.MaxMinutes} {
		v := p.flags[name]
		if len(v) > 1 {
			return usage(cmd, stderr, "give --%s at most once", name)
		}
		if len(v) == 1 {
			f, err := strconv.ParseFloat(v[0], 64)
			if err != nil || f <= 0 || math.IsInf(f, 0) || math.IsNaN(f) {
				return usage(cmd, stderr, "--%s must be a positive number", name)
			}
			*into = &f
		}
	}
	lim, err := limitsFromEnv()
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	opts := snapshot.Options{Excludes: p.flags["exclude"], SecretGlobs: secretGlobsFromEnv(), Limits: lim}

	lctx, cancel := context.WithTimeout(background(), lim.Timeout)
	defer cancel()
	loc, err := snapshot.Locate(lctx, p.pos[0])
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	// Issue 56: the walk-up to the enclosing repository is silent scope. When the root Git chose
	// differs from the path the operator gave, preparing that path would audit the whole enclosing
	// repository, so the operator must accept that scope explicitly. The resolution mirrors
	// snapshot.Locate, so the comparison is exact for the same argument.
	named, err := filepath.Abs(p.pos[0])
	if err == nil {
		if r, err := filepath.EvalSymlinks(named); err == nil {
			named = r
		}
		if fi, err := os.Stat(named); err == nil && !fi.IsDir() {
			named = filepath.Dir(named)
		}
	}
	if named != loc.Root {
		if _, whole := p.flags["whole-repo"]; !whole {
			return refuse(cmd, &snapshot.Error{Exit: exitInput, Code: "not-repository-root",
				Msg: fmt.Sprintf("%s is not a repository root; preparing it selects the whole enclosing repository %s; pass --whole-repo to accept that scope, or name the repository root", p.pos[0], loc.Root)}, stdout, stderr)
		}
		fmt.Fprintf(stderr, "crosslens %s: %s is not a repository root; using the enclosing repository %s\n", cmd, p.pos[0], loc.Root)
	}
	stateDir, err := state.StateDir()
	if err == nil {
		err = state.CheckOutside([]string{loc.Root, loc.GitDir}, stateDir)
	}
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	snap, err := snapshot.Capture(background(), loc, ref, opts)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	if len(snap.Selected) == 0 {
		return refuse(cmd, &snapshot.Error{Exit: exitInput, Code: "empty-selection", Msg: "nothing is selected, so there is nothing to audit"}, stdout, stderr)
	}
	m := &state.Manifest{Tool: version, Run: state.NewID(), CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Tier: tier, CoverageMode: coverage, Passes: passes, Lenses: lenses, Budget: b, Policy: opts.PolicyDigest(), Snapshot: *snap}
	if _, err := state.Prepare(stateDir, m); err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	fmt.Fprintln(stdout, m.Run)
	return exitOK
}
