package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// prepare, preview and status are wired here rather than in the command table, so the table in
// main.go stays as it is for the stages other lanes build.
func init() {
	for name, h := range map[string]func(parsed, io.Writer, io.Writer) int{"prepare": prepare, "preview": preview, "status": status} {
		find(name).handler = h
	}
}

// coded is what snapshot.Error and run.Error both are: a refusal with its exit code and a stable
// error code.
type coded interface {
	error
	ExitCode() int
	ErrCode() string
}

// refuse prints a failure and returns its exit code. stdout carries one JSON object with the
// stable error code, stderr one line for a person. An error that is not a refusal is a bug, code 1.
func refuse(cmd string, err error, stdout, stderr io.Writer) int {
	var c coded
	if !errors.As(err, &c) {
		fmt.Fprintf(stderr, "crosslens %s: internal error: %v\n", cmd, err)
		return exitInternal
	}
	b, _ := json.Marshal(struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}{c.ErrCode(), c.Error()})
	fmt.Fprintf(stdout, "%s\n", b)
	fmt.Fprintf(stderr, "crosslens %s: %s\n", cmd, c.Error())
	return c.ExitCode()
}

func usage(cmd string, stderr io.Writer, format string, a ...any) int {
	fmt.Fprintf(stderr, "crosslens %s: %s\n", cmd, fmt.Sprintf(format, a...))
	return exitUsage
}

// loadRun opens the run named by --run and refuses when its state directory has moved inside the
// audited repository since prepare (plan section 2.4).
func loadRun(p parsed) (state.Loaded, string, error) {
	_, l, dir, err := openRun(p)
	return l, dir, err
}

// openRun is loadRun that also returns the run, for a command that changes its state.
func openRun(p parsed) (*state.Run, state.Loaded, string, error) {
	dir, err := state.StateDir()
	if err != nil {
		return nil, state.Loaded{}, "", err
	}
	r, err := state.Open(dir, p.flags["run"][len(p.flags["run"])-1])
	if err != nil {
		return nil, state.Loaded{}, "", err
	}
	// The run directory itself, resolved through any link, is checked before the lock or recovery
	// can write there, using the repository roots the manifest names.
	roots, err := r.Roots()
	if err != nil {
		return nil, state.Loaded{}, "", err
	}
	if err := state.CheckOutside(roots, r.Dir); err != nil {
		return nil, state.Loaded{}, "", err
	}
	l, err := r.Load()
	return r, l, r.Dir, err
}

// maxTimeoutSeconds is the longest time limit the operator can set: one day.
const maxTimeoutSeconds = 86400

// limitsFromEnv reads the operator's limits. They are environment variables, never flags and never
// anything the audited repository can reach.
func limitsFromEnv() (snapshot.Limits, error) {
	l := snapshot.DefaultLimits()
	for _, v := range []struct {
		name string
		set  func(int64)
	}{
		{"CROSSLENS_MAX_FILE_BYTES", func(n int64) { l.MaxFileBytes = n }},
		{"CROSSLENS_MAX_FILES", func(n int64) { l.MaxFiles = int(n) }},
		{"CROSSLENS_MAX_BYTES", func(n int64) { l.MaxBytes = n }},
		{"CROSSLENS_MAX_DEPTH", func(n int64) { l.MaxDepth = int(n) }},
		{"CROSSLENS_TIMEOUT_SECONDS", func(n int64) { l.Timeout = time.Duration(n) * time.Second }},
	} {
		if s := os.Getenv(v.name); s != "" {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil || n < 1 {
				return l, &snapshot.Error{Exit: exitInput, Code: "invalid-environment", Msg: fmt.Sprintf("%s must be a positive whole number, got %q", v.name, s)}
			}
			// A time limit that overflows would wrap and turn the limit off, so it is bounded.
			if v.name == "CROSSLENS_TIMEOUT_SECONDS" && n > maxTimeoutSeconds {
				return l, &snapshot.Error{Exit: exitInput, Code: "invalid-environment", Msg: fmt.Sprintf("%s must be at most %d (one day), got %q", v.name, maxTimeoutSeconds, s)}
			}
			v.set(n)
		}
	}
	return l, nil
}

func secretGlobsFromEnv() []string {
	var out []string
	for _, g := range strings.Split(os.Getenv("CROSSLENS_SECRET_GLOBS"), ",") {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

func background() context.Context { return context.Background() }
