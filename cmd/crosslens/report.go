package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/converge"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	"github.com/EmminiX/crosslens-cli/internal/render"
	state "github.com/EmminiX/crosslens-cli/internal/run"
)

func init() { find("report").handler = report }

// report renders the converged state (spec 7.1, 7.2). The report is always written, whatever the
// exit code. Exit code by precedence: 7 when the run did not end complete, then 8 when a counted
// finding is at or above --fail-on. Never 6: a limit reached earlier shows as 7 and in the
// limit_reached field.
func report(p parsed, stdout, stderr io.Writer) int {
	const cmd = "report"
	format, ok := lastFlag(p, "format")
	if !ok || !slices.Contains([]string{"md", "json", "sarif", "html"}, format) {
		return usage(cmd, stderr, "give --format md, json, sarif or html")
	}
	failOn, _ := lastFlag(p, "fail-on")
	if failOn != "" && !slices.Contains([]string{"P0", "P1", "P2", "P3"}, failOn) {
		return usage(cmd, stderr, "--fail-on is one of P0 P1 P2 P3")
	}
	out, hasOut := lastFlag(p, "out")
	comparePath, hasCompare := lastFlag(p, "compare")
	r, l, _, err := openRun(p)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	// The report is never written inside the audited repository, as given or through a link, nor
	// inside the run's own state directory.
	if hasOut {
		roots, rerr := r.Roots()
		if rerr == nil {
			rerr = state.CheckOutside(roots, out)
		}
		if rerr == nil && state.CheckOutside([]string{r.Dir}, out) != nil {
			rerr = stateErr(exitInput, "inside-run-dir", "--out is inside the run's state directory")
		}
		if fi, lerr := os.Lstat(out); rerr == nil && lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			rerr = stateErr(exitInput, "out-is-link", "--out is a link, give the path of a file")
		}
		if rerr != nil {
			return refuse(cmd, rerr, stdout, stderr)
		}
	}
	var rep render.Report
	var scrub *redact.Scrubber
	err = r.View(func(tx *state.Tx) error {
		d, err := loadData(tx, &l.Manifest)
		if err != nil {
			return err
		}
		var conv converge.Result
		if err := readJSON(tx, convergedFile, &conv); err != nil {
			return err
		}
		if conv.Schema == "" {
			return stateErr(exitState, "not-converged", "the run is not converged, run converge first")
		}
		srv, err := evidenceServer(&l.Manifest, time.Now())
		if err != nil {
			return err
		}
		scrub = srv.Scrubber()
		in := render.Input{Manifest: l.Manifest, Passes: map[string]*pass.StoredPass{}, Receipts: d.receipts,
			Assessments: d.assess, Result: conv, PassStates: d.st.Passes, FailOn: failOn,
			LedgerPath: filepath.Join(r.Dir, "runner", "ledger.jsonl")}
		for _, ps := range d.passes {
			if ps.Stored != nil {
				in.Passes[ps.Name] = ps.Stored
			}
		}
		rep = render.Build(in)
		return nil
	})
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	var diff *render.Diff
	if hasCompare {
		old, cerr := readOldReport(comparePath)
		if cerr != nil {
			return refuse(cmd, cerr, stdout, stderr)
		}
		diff = rep.Compare(old)
	}
	var body []byte
	switch format {
	case "json":
		body, err = rep.JSON(scrub)
	case "sarif":
		body, err = rep.SARIF(scrub)
	case "html":
		body, err = rep.HTML(scrub, diff)
	default:
		body = []byte(rep.Markdown(scrub))
	}
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	if hasOut {
		if err := writeAside(out, body); err != nil {
			return refuse(cmd, err, stdout, stderr)
		}
		printJSON(stdout, map[string]any{"out": out, "bytes": len(body), "run_status": rep.RunStatus,
			"limit_reached": rep.LimitReached, "threshold_exceeded": rep.ThresholdExceeded})
	} else if _, werr := stdout.Write(body); werr != nil {
		return refuse(cmd, stateErr(exitInput, "out-not-writable", "cannot write the report: %v", werr), stdout, stderr)
	}
	switch {
	case rep.RunStatus != "complete":
		fmt.Fprintf(stderr, "crosslens %s: the run is %s\n", cmd, rep.RunStatus)
		return exitIncomplete
	case rep.ThresholdExceeded:
		fmt.Fprintf(stderr, "crosslens %s: a finding is at or above %s\n", cmd, failOn)
		return exitPolicy
	}
	return exitOK
}

// readOldReport loads the previous report named by --compare. It only reads the file; the
// dashboard marks findings by id and trusts nothing else from it.
func readOldReport(path string) (render.Report, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return render.Report{}, stateErr(exitInput, "compare-unreadable", "cannot read --compare: %v", err)
	}
	var old render.Report
	if err := json.Unmarshal(b, &old); err != nil || old.Schema != "crosslens.report/1" {
		return render.Report{}, stateErr(exitInput, "compare-not-report", "--compare needs a crosslens.report/1 JSON file")
	}
	return old, nil
}

// writeAside writes the file beside its destination and renames it into place, mode 0600.
func writeAside(out string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(out), ".crosslens-report-*")
	if err != nil {
		return stateErr(exitInput, "out-not-writable", "cannot write the report file: %v", err)
	}
	_, werr := f.Write(b)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(f.Name(), out)
	}
	if werr != nil {
		os.Remove(f.Name())
		return stateErr(exitInput, "out-not-writable", "cannot write the report file: %v", werr)
	}
	return nil
}
