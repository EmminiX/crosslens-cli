package main

import (
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/evidence"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

func coverageFile(pn string) string { return "coverage-" + pn + ".json" }

// filesOnce is the selected snapshot bytes of one revision. ponytail: one slot; the next revision reloads.
var filesOnce struct {
	rev    int
	digest string
	files  map[string][]byte
}

func selectedFiles(tx *state.Tx, m *state.Manifest) (map[string][]byte, error) {
	if filesOnce.files != nil && filesOnce.rev == tx.Revision() && filesOnce.digest == m.Digest {
		return filesOnce.files, nil
	}
	src := snapshot.NewReader(background(), &m.Snapshot)
	files := make(map[string][]byte, len(m.Selected))
	for _, f := range m.Selected {
		b, err := src.Read(f.Path)
		if err != nil {
			return nil, err
		}
		files[f.Path] = b
	}
	filesOnce.rev, filesOnce.digest, filesOnce.files = tx.Revision(), m.Digest, files
	return files, nil
}

// manifestPaths lists the inventory paths of the manifest selection, so coverage counts only files
// the run actually selected.
func manifestPaths(m *state.Manifest) []string {
	paths := make([]string, len(m.Selected))
	for i, f := range m.Selected {
		paths[i] = f.Path
	}
	return paths
}

func coverageLog(tx *state.Tx, m *state.Manifest, pn string) (*pass.CoverageLog, error) {
	var log pass.CoverageLog
	b, err := tx.Read(coverageFile(pn))
	if missing(err) {
		return &pass.CoverageLog{Schema: "crosslens.coverage-log/1", Run: m.Run, Snapshot: m.Digest, Pass: pn}, nil
	}
	if err != nil {
		return nil, err
	}
	if logp, err := pass.ParseCoverageLog(b); err != nil {
		return nil, stateErr(exitState, "state-corrupt", "%s is invalid", coverageFile(pn))
	} else {
		log = *logp
	}
	files, err := selectedFiles(tx, m)
	if err != nil {
		return nil, err
	}
	if errs := pass.ValidateCoverageLog(&log, m.Run, m.Digest, pn, manifestPaths(m), files); len(errs) > 0 {
		return nil, stateErr(exitState, "state-corrupt", "%s is invalid", coverageFile(pn))
	}
	return &log, nil
}

func coverageServed(tx *state.Tx, m *state.Manifest, pn string) ([]string, error) {
	log, err := coverageLog(tx, m, pn)
	if err != nil {
		return nil, err
	}
	files, err := selectedFiles(tx, m)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, f := range m.Selected {
		if pass.CoverageFull(log, f.Path, len(pass.Lines(files[f.Path]))) {
			out = append(out, f.Path)
		}
	}
	sort.Strings(out)
	return out, nil
}

func coverageWindow(p parsed, stdout, stderr io.Writer) int {
	const cmd = "window"
	if len(p.flags["pass"]) != 1 || len(p.flags["finding"]) != 0 {
		return usage(cmd, stderr, "give exactly one --pass or --finding")
	}
	for _, f := range []string{"path", "lines"} {
		if len(p.flags[f]) != 1 {
			return usage(cmd, stderr, "missing --%s", f)
		}
	}
	m := linesRange.FindStringSubmatch(p.flags["lines"][0])
	if m == nil {
		return usage(cmd, stderr, "--lines wants <a>-<b>")
	}
	var start, end int
	fmt.Sscanf(m[1], "%d", &start)
	fmt.Sscanf(m[2], "%d", &end)
	r, l, _, err := openRun(p)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	var out evidence.DiscoveryOutput
	var scrub *redact.Scrubber
	err = r.Update(cmd, func(tx *state.Tx) error {
		_, _, err := openPass(tx, p.flags["pass"][0], true)
		if err != nil {
			return err
		}
		if _, err := tx.Read(convergedFile); err == nil {
			return stateErr(exitState, "run-converged", "the run is converged")
		} else if !missing(err) {
			return err
		}
		srv, err := evidenceServer(&l.Manifest, time.Now())
		if err != nil {
			return err
		}
		var rec pass.CoverageRecord
		out, rec, err = srv.Discover(p.flags["pass"][0], p.flags["path"][0], start, end)
		if err != nil {
			return err
		}
		out.Observation = "discovery window"
		scrub = srv.Scrubber()
		log, err := coverageLog(tx, &l.Manifest, p.flags["pass"][0])
		if err != nil {
			return err
		}
		pn := p.flags["pass"][0]
		rec.ID = fmt.Sprintf("C-%s-%04d", pn, len(log.Records)+1)
		log.Records = append(log.Records, rec)
		return writeJSON(tx, coverageFile(pn), log)
	})
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	return emit(cmd, stdout, stderr, out, scrub)
}
