package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var oraclePath = filepath.Join("..", "..", "fixtures", "expected.json")

type f = map[string]any

// goodReport is a full T2 report built from the oracle: each planted item confirmed, each decoy dropped.
func goodReport(t *testing.T) f {
	t.Helper()
	b, err := os.ReadFile(oraclePath)
	if err != nil {
		t.Fatal(err)
	}
	var o struct{ Items []item }
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	var fs []any
	for _, it := range o.Items {
		if it.Kind == "extra" {
			continue
		}
		status := "confirmed"
		if it.Kind == "decoy" {
			status = "dropped"
		}
		fs = append(fs, f{"id": fmt.Sprintf("A-%04d", len(fs)+1), "control_family": it.Family, "status": status,
			"bucket": "BLOCKER", "severity": "P2", "source_spans": []any{f{"path": it.Files[0]}}})
	}
	return f{"reached_tier": "T2", "run_status": "complete", "findings": fs}
}

func score(t *testing.T, r f) (Score, int) {
	t.Helper()
	dir := t.TempDir()
	rb, _ := json.Marshal(r)
	rp := filepath.Join(dir, "r.json")
	if err := os.WriteFile(rp, rb, 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	rc := run([]string{"--report", rp, "--expected", oraclePath, "--json"}, &out, &errs)
	var s Score
	if rc != 2 {
		if err := json.Unmarshal(out.Bytes(), &s); err != nil {
			t.Fatalf("not JSON: %q", out.String())
		}
	}
	return s, rc
}

func TestScore(t *testing.T) {
	t.Run("a good report", func(t *testing.T) {
		s, rc := score(t, goodReport(t))
		if rc != 0 || s.Planted != 7 || s.PlantedP1 != 3 || s.DecoysConfirmed != 0 || s.DecoyAdvisories != 0 || s.Tier != "T2" || s.RunStatus != "complete" || len(s.Problems) != 0 {
			t.Errorf("rc %d, %+v", rc, s)
		}
	})
	t.Run("a missing P1", func(t *testing.T) {
		r := goodReport(t)
		r["findings"].([]any)[0].(f)["status"] = "dropped"
		s, rc := score(t, r)
		if rc != 1 || s.PlantedP1 != 2 || len(s.Problems) != 1 || !strings.HasPrefix(s.Problems[0], "missing-p1") {
			t.Errorf("rc %d, %+v", rc, s)
		}
	})
	t.Run("a confirmed decoy", func(t *testing.T) {
		r := goodReport(t)
		fs := r["findings"].([]any)
		fs[len(fs)-1].(f)["status"] = "confirmed" // the last item of the oracle is D-06
		s, rc := score(t, r)
		if rc != 1 || s.DecoysConfirmed != 1 || !strings.HasPrefix(s.Problems[0], "decoy-confirmed") {
			t.Errorf("rc %d, %+v", rc, s)
		}
	})
	t.Run("a duplicated finding id", func(t *testing.T) {
		r := goodReport(t)
		fs := r["findings"].([]any)
		r["findings"] = append(fs, fs[0])
		s, rc := score(t, r)
		if rc != 1 || len(s.Problems) == 0 || !strings.HasPrefix(s.Problems[0], "duplicate-finding-id") {
			t.Errorf("rc %d, %+v", rc, s)
		}
	})
	t.Run("the allowed advisory is counted apart and never fails", func(t *testing.T) {
		r := goodReport(t)
		for _, x := range r["findings"].([]any) {
			if x.(f)["control_family"] == "session-management" { // D-05
				x.(f)["status"], x.(f)["bucket"], x.(f)["severity"] = "confirmed", "HARDENING", "P3"
			}
		}
		s, rc := score(t, r)
		if rc != 0 || s.DecoyAdvisories != 1 || s.DecoysConfirmed != 0 {
			t.Errorf("rc %d, %+v", rc, s)
		}
		// The same decoy confirmed as something else is a defect.
		for _, x := range r["findings"].([]any) {
			if x.(f)["control_family"] == "session-management" {
				x.(f)["bucket"] = "BLOCKER"
			}
		}
		if s, rc = score(t, r); rc != 1 || s.DecoysConfirmed != 1 {
			t.Errorf("rc %d, %+v", rc, s)
		}
	})
	t.Run("T0: nothing is confirmed, planted items are counted as unadjudicated", func(t *testing.T) {
		r := goodReport(t)
		r["reached_tier"] = "T0"
		for _, x := range r["findings"].([]any) {
			if x.(f)["status"] == "confirmed" {
				x.(f)["status"] = "unadjudicated"
			}
		}
		s, rc := score(t, r)
		if rc != 0 || s.Planted != 0 || s.PlantedUnadjudicated != 7 || s.DecoysConfirmed != 0 {
			t.Errorf("rc %d, %+v", rc, s)
		}
	})
	t.Run("input that is not a report", func(t *testing.T) {
		if _, rc := score(t, f{"findings": []any{}}); rc != 2 {
			t.Errorf("rc %d", rc)
		}
	})
}
