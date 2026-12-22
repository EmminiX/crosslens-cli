package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/EmminiX/crosslens-cli/compat"
	"github.com/EmminiX/crosslens-cli/internal/bundle"
)

func init() {
	find("install").handler = install
	find("doctor").handler = doctor
}

// options reads --harness and --home. Home defaults to the user's home directory; a test or a
// container passes --home to place the bundle somewhere else.
func options(cmd string, p parsed, stderr io.Writer) (bundle.Options, bool) {
	h := p.flags["harness"]
	if len(h) == 0 {
		usage(cmd, stderr, "missing --harness")
		return bundle.Options{}, false
	}
	o := bundle.Options{Harness: h[len(h)-1], Detect: bundle.ExecDetect}
	if v := p.flags["home"]; len(v) > 0 {
		o.Home = v[len(v)-1]
	} else if home, err := os.UserHomeDir(); err == nil {
		o.Home = home
	}
	_, o.Force = p.flags["force"]
	return o, true
}

// install places the embedded skill bundle in the harness's skills directory. stdout carries one
// JSON object: what was placed, or the stable error code of the refusal.
func install(p parsed, stdout, stderr io.Writer) int {
	o, ok := options("install", p, stderr)
	if !ok {
		return exitUsage
	}
	res, err := bundle.Install(o)
	if err != nil {
		return refuse("install", err, stdout, stderr)
	}
	b, _ := json.Marshal(res)
	fmt.Fprintf(stdout, "%s\n", b)
	return exitOK
}

// doctor reports the bundle state, the detected harness version and the status derived from the
// compatibility records. A harness version outside the mapping is a refusal, exit 3, with the report
// still printed.
func doctor(p parsed, stdout, stderr io.Writer) int {
	o, ok := options("doctor", p, stderr)
	if !ok {
		return exitUsage
	}
	recs, err := bundle.LoadRecords(compat.FS, "records")
	if err != nil {
		return refuse("doctor", err, stdout, stderr)
	}
	r := bundle.Doctor(o, recs)
	if _, asJSON := p.flags["json"]; asJSON {
		b, _ := json.Marshal(r)
		fmt.Fprintf(stdout, "%s\n", b)
	} else {
		fmt.Fprintf(stdout, "harness: %s\nplatform: %s\nharness version: %s\nbundle: %s\nstatus: %s\n",
			r.Harness, r.Platform, orDash(r.HarnessVersion), r.Bundle, r.Status)
		if r.Error != "" {
			fmt.Fprintf(stdout, "%s: %s\n", r.Error, r.Message)
		}
	}
	if r.Error != "" {
		fmt.Fprintf(stderr, "crosslens doctor: %s\n", r.Message)
		return exitInput
	}
	return exitOK
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
