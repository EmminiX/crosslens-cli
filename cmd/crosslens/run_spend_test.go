package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRunSpend checks that the spend object is computed from the runner's ledger and that status
// reports both spend and runner identity (M8 slice 6).

func TestRunSpend(t *testing.T) {
	t.Run("runner_spend_is_measured", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-tokens", "1000000")
		d := &runDouble{responses: []recResp{aRead(), aFinal(runEnvelope(t, run, "A"))}}
		if rc, out, errs := doRun(t, d, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("run A: %d %s %s", rc, out, errs)
		}
		sp := statusSpend(t, run)
		if sp["measured"] != true {
			t.Errorf("measured = %v, want true", sp["measured"])
		}
		tok, ok := sp["tokens"].(float64)
		if !ok || tok <= 0 {
			t.Errorf("tokens = %v, want > 0", sp["tokens"])
		}
		usd, ok := sp["usd"].(float64)
		if !ok || usd <= 0 {
			t.Errorf("usd = %v, want > 0", sp["usd"])
		}
		if sp["prices_recorded_on"] != "2026-10-10" {
			t.Errorf("prices_recorded_on = %v, want 2026-10-10", sp["prices_recorded_on"])
		}
		if s, _ := sp["statement"].(string); s == "" || s == "spend not measured and not bounded by crosslens" {
			t.Errorf("statement = %q, want a measured statement", s)
		}
	})

	t.Run("harness_spend_not_measured", func(t *testing.T) {
		repo, _ := mkrepo(t, subFiles)
		rc, out, e := do("prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-tokens", "1000000")
		if rc != 0 {
			t.Fatalf("prepare: %d %s %s", rc, out, e)
		}
		run := trimNL(out)
		env := subEnvelope(t, run, "A", "a.json", nil)
		if rc, out, errs := do("submit", "--run", run, "--pass", "A", env); rc != 0 {
			t.Fatalf("submit: %d %s %s", rc, out, errs)
		}
		sp := statusSpend(t, run)
		if sp["measured"] != false {
			t.Errorf("measured = %v, want false", sp["measured"])
		}
		if s, _ := sp["statement"].(string); s != "spend not measured and not bounded by crosslens" {
			t.Errorf("statement = %q", s)
		}
	})

	t.Run("report_creates_nothing_in_the_run", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-tokens", "1000000")
		d := &runDouble{responses: []recResp{aRead(), aFinal(runEnvelope(t, run, "A"))}}
		if rc, out, errs := doRun(t, d, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("run A: %d %s %s", rc, out, errs)
		}
		// Converge (may exit non-zero for without-critique T1, that's fine).
		do("converge", "--run", run, "--without-critique")
		runDir := filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run)
		before := listFiles(t, runDir)
		outFile := filepath.Join(t.TempDir(), "report.json")
		do("report", "--run", run, "--format", "json", "--out", outFile)
		after := listFiles(t, runDir)
		for k := range after {
			if !before[k] {
				t.Errorf("report created file %s in the run directory", k)
			}
		}
	})

	t.Run("status_shows_spend_and_identity", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-tokens", "1000000")
		d := &runDouble{responses: []recResp{aRead(), aFinal(runEnvelope(t, run, "A"))}}
		if rc, out, errs := doRun(t, d, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("run A: %d %s %s", rc, out, errs)
		}
		s := statusJSON(t, run)
		// Spend
		sp, ok := s["spend"]
		if !ok {
			t.Fatal("status has no spend field")
		}
		spm := sp.(obj)
		if spm["measured"] != true {
			t.Errorf("spend.measured = %v", spm["measured"])
		}
		if _, ok := spm["tokens"]; !ok {
			t.Error("spend has no tokens field")
		}
		if _, ok := spm["usd"]; !ok {
			t.Error("spend has no usd field")
		}
		// Runner identity
		ru, ok := s["runner"]
		if !ok {
			t.Fatal("status has no runner field")
		}
		rm := ru.(obj)
		rec, ok := rm["A"].(obj)
		if !ok {
			t.Fatalf("runner.A = %v", rm["A"])
		}
		if rec["provider"] != "anthropic" {
			t.Errorf("runner.A.provider = %v", rec["provider"])
		}
		if rec["configured_model"] != "claude-haiku-5-5" {
			t.Errorf("runner.A.configured_model = %v", rec["configured_model"])
		}
		if rec["returned_model"] != "model-a-1" {
			t.Errorf("runner.A.returned_model = %v", rec["returned_model"])
		}
	})

	t.Run("two_slots_with_spend", func(t *testing.T) {
		run := runRepo(t, "T3", "--max-tokens", "1000000")
		all := []string{"svc/objects.py", "svc/keys.py", "README.md"}
		var reads []recResp
		for _, p := range all {
			reads = append(reads, passRead(p))
		}
		a := &runDouble{responses: append(reads, aFinalOf(runEnvelope(t, run, "A"), 200, 50))}
		if rc, out, errs := doRun(t, a, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("run A: %d %s %s", rc, out, errs)
		}
		t.Setenv("OPENAI_API_KEY", fakeKey)
		var ors []recResp
		for _, p := range all {
			ors = append(ors, oRead(p))
		}
		o := &runDouble{responses: append(ors, oFinal(runEnvelope(t, run, "B")))}
		withDouble(t, o)
		if rc, out, errs := do(runArgs(run, "--pass", "B", "--provider", "openai", "--model", "gpt-5.4-nano")...); rc != 0 {
			t.Fatalf("run B: %d %s %s", rc, out, errs)
		}
		c := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001"), critRead("svc/objects.py", "B-0001")},
			final: func(ids []string) string {
				return critReply(t, run, assessment("A-0001", "keep", ids[:1], nil), assessment("B-0001", "keep", ids[1:2], nil))
			}}
		rc, out, errs := doCrit(t, c, run)
		if rc != 0 {
			t.Fatalf("run --critique: %d %s", rc, out)
		}
		if rc, _, _ := do("converge", "--run", run); rc != 0 {
			t.Fatalf("converge: %d", rc)
		}
		rc, out, errs = do("report", "--run", run, "--format", "json")
		if rc != 0 {
			t.Fatalf("report: %d %s %s", rc, out, errs)
		}
		rep := jsonOf(t, out)
		if rep["reached_tier"] != "T3" {
			t.Fatalf("reached_tier = %v", rep["reached_tier"])
		}
		sp := rep["spend"].(obj)
		if sp["measured"] != true {
			t.Errorf("spend.measured = %v, want true", sp["measured"])
		}
		tok := sp["tokens"].(float64)
		if tok <= 0 {
			t.Errorf("spend.tokens = %v, want > 0", tok)
		}
		usd, ok := sp["usd"].(float64)
		if !ok || usd <= 0 {
			t.Errorf("spend.usd = %v, want > 0", usd)
		}
		if sp["prices_recorded_on"] != "2026-10-10" {
			t.Errorf("prices_recorded_on = %v", sp["prices_recorded_on"])
		}
		// status --json runner field
		s := statusJSON(t, run)
		ru, ok := s["runner"]
		if !ok {
			t.Fatal("status has no runner field for T3")
		}
		rm := ru.(obj)
		if recA, ok := rm["A"].(obj); !ok || recA["provider"] != "anthropic" {
			t.Errorf("runner.A.provider = %v", rm["A"])
		}
		if recB, ok := rm["B"].(obj); !ok {
			t.Fatal("runner.B is missing")
		} else {
			if recB["provider"] != "openai" {
				t.Errorf("runner.B.provider = %v", recB["provider"])
			}
			if recB["returned_model"] != "model-o-1" {
				t.Errorf("runner.B.returned_model = %v", recB["returned_model"])
			}
		}
	})
}

// statusSpend returns the spend object from status --json.
func statusSpend(t *testing.T, run string) obj {
	t.Helper()
	return statusJSON(t, run)["spend"].(obj)
}

func trimNL(s string) string {
	if n := len(s); n > 0 && s[n-1] == '\n' {
		return s[:n-1]
	}
	return s
}

func listFiles(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			out[rel] = true
		}
		return nil
	})
	return out
}
