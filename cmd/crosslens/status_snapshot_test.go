package main

import (
	"path/filepath"
	"testing"
)

// run_status, passes and revision come from the same locked snapshot as the findings: a commit that
// lands after the run is opened is seen in all of them, not in some.
func TestStatusIsOneSnapshot(t *testing.T) {
	repo, _ := mkrepo(t, subFiles)
	run := prep(t, repo)
	_, o, _ := do("status", "--run", run, "--json")
	before := jsonOf(t, o)["revision"].(float64)
	out := filepath.Join(t.TempDir(), "p.json")
	statusAfterOpen = func() { do("packet", "--run", run, "--pass", "A", "--out", out) }
	defer func() { statusAfterOpen = func() {} }()
	_, o, _ = do("status", "--run", run, "--json")
	m := jsonOf(t, o)
	if m["revision"].(float64) == before {
		t.Errorf("revision %v is the one before the commit", before)
	}
	if n := m["passes"].(map[string]any)["A"].(map[string]any)["packets_issued"]; n != float64(1) {
		t.Errorf("passes are older than revision %v: packets_issued %v", m["revision"], n)
	}
}
