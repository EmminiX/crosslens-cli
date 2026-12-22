// score compares a crosslens.report/1 with the oracle fixtures/expected.json (plan section 4.1).
//
//	score --report FILE --expected FILE [--json]
//
// One scoring rule serves the oracle, W4 and every report check. A planted item is found when a
// finding for it is confirmed and cites one of the oracle's files. A decoy is confirmed as a defect
// when it reaches confirmed in any form other than the advisory its row allows, and an allowed
// advisory is counted apart and never fails. At T0 nothing is confirmed, so planted items are
// counted as unadjudicated instead.
//
// A finding belongs to an item when it has the item's control family and cites one of its files.
// A finding that belongs to no item, and one on a group-only file, is not counted and not penalised.
//
// Exit codes: 0 the report scores without problems, 1 it has problems (listed), 2 usage or input.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

type item struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Family      string   `json:"family"`
	Files       []string `json:"files"`
	SeverityMax string   `json:"severity_max"`
	Advisory    *struct {
		Bucket   string `json:"bucket"`
		Severity string `json:"severity"`
	} `json:"advisory"`
}

type finding struct {
	ID          string `json:"id"`
	Family      string `json:"control_family"`
	Status      string `json:"status"`
	Bucket      string `json:"bucket"`
	Severity    string `json:"severity"`
	SourceSpans []struct {
		Path string `json:"path"`
	} `json:"source_spans"`
}

// Score is the object `score --json` prints. Gates assert on it, not on printed lines.
type Score struct {
	Planted              int      `json:"planted"`
	PlantedTotal         int      `json:"planted_total"`
	PlantedP1            int      `json:"planted_p1"`
	PlantedP1Total       int      `json:"planted_p1_total"`
	PlantedUnadjudicated int      `json:"planted_unadjudicated"`
	DecoysConfirmed      int      `json:"decoys_confirmed"`
	DecoyAdvisories      int      `json:"decoy_advisories"`
	Tier                 string   `json:"tier"`
	RunStatus            string   `json:"run_status"`
	Problems             []string `json:"problems"`
}

// Compute scores report against the oracle. Both are JSON documents.
func Compute(report, oracle []byte) (Score, error) {
	var r struct {
		ReachedTier string    `json:"reached_tier"`
		RunStatus   string    `json:"run_status"`
		Findings    []finding `json:"findings"`
	}
	var o struct {
		Items []item `json:"items"`
	}
	if err := json.Unmarshal(report, &r); err != nil || r.ReachedTier == "" {
		return Score{}, fmt.Errorf("the report is not a crosslens report")
	}
	if err := json.Unmarshal(oracle, &o); err != nil || len(o.Items) == 0 {
		return Score{}, fmt.Errorf("the oracle lists no items")
	}
	s := Score{Tier: r.ReachedTier, RunStatus: r.RunStatus, Problems: []string{}}
	seen := map[string]bool{}
	for _, f := range r.Findings {
		if seen[f.ID] {
			s.Problems = append(s.Problems, "duplicate-finding-id "+f.ID)
		}
		seen[f.ID] = true
	}
	// belongs: the item a finding is about, or nil.
	belongs := func(f finding) *item {
		for i := range o.Items {
			it := &o.Items[i]
			if it.Family != f.Family {
				continue
			}
			for _, sp := range f.SourceSpans {
				if slices.Contains(it.Files, sp.Path) {
					return it
				}
			}
		}
		return nil
	}
	by := map[string][]finding{}
	for _, f := range r.Findings {
		if it := belongs(f); it != nil {
			by[it.ID] = append(by[it.ID], f)
		}
	}
	has := func(it item, status string) bool {
		return slices.ContainsFunc(by[it.ID], func(f finding) bool { return f.Status == status })
	}
	for _, it := range o.Items {
		switch it.Kind {
		case "planted":
			s.PlantedTotal++
			p1 := it.SeverityMax == "P1"
			if p1 {
				s.PlantedP1Total++
			}
			if has(it, "confirmed") {
				s.Planted++
				if p1 {
					s.PlantedP1++
				}
			}
			if has(it, "unadjudicated") {
				s.PlantedUnadjudicated++
			}
			// A planted P1 must be found: confirmed, or at T0 at least unadjudicated.
			if p1 && !has(it, "confirmed") && !(r.ReachedTier == "T0" && has(it, "unadjudicated")) {
				s.Problems = append(s.Problems, "missing-p1 "+it.ID)
			}
		case "decoy":
			for _, f := range by[it.ID] {
				if f.Status != "confirmed" {
					continue
				}
				if a := it.Advisory; a != nil && f.Bucket == a.Bucket && f.Severity == a.Severity {
					s.DecoyAdvisories++
				} else {
					s.DecoysConfirmed++
					s.Problems = append(s.Problems, "decoy-confirmed "+it.ID)
				}
			}
		}
	}
	return s, nil
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("score", flag.ContinueOnError)
	fl.SetOutput(stderr)
	rep := fl.String("report", "", "the report JSON")
	exp := fl.String("expected", "", "the oracle JSON")
	asJSON := fl.Bool("json", false, "print one JSON object")
	if err := fl.Parse(args); err != nil || *rep == "" || *exp == "" || fl.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: score --report FILE --expected FILE [--json]")
		return 2
	}
	rb, err1 := os.ReadFile(*rep)
	eb, err2 := os.ReadFile(*exp)
	if err1 != nil || err2 != nil {
		fmt.Fprintln(stderr, "score: cannot read the report or the oracle")
		return 2
	}
	s, err := Compute(rb, eb)
	if err != nil {
		fmt.Fprintf(stderr, "score: %v\n", err)
		return 2
	}
	if *asJSON {
		b, _ := json.Marshal(s)
		fmt.Fprintf(stdout, "%s\n", b)
	} else {
		fmt.Fprintf(stdout, "planted: %d/%d\nplanted-p1: %d/%d\nplanted-unadjudicated: %d/%d\ndecoys-confirmed: %d\ndecoy-advisories: %d\ntier: %s\nrun-status: %s\n",
			s.Planted, s.PlantedTotal, s.PlantedP1, s.PlantedP1Total, s.PlantedUnadjudicated, s.PlantedTotal, s.DecoysConfirmed, s.DecoyAdvisories, s.Tier, s.RunStatus)
		if len(s.Problems) > 0 {
			fmt.Fprintf(stdout, "problems: %s\n", strings.Join(s.Problems, ", "))
		}
	}
	if len(s.Problems) > 0 {
		return 1
	}
	return 0
}
