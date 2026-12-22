package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	state "github.com/EmminiX/crosslens-cli/internal/run"
)

func TestCoverageMode(t *testing.T) {
	t.Run("default_and_legacy", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo)
		if got := manifestOf(t, id).CoverageMode; got != "declared" {
			t.Fatalf("prepared mode %q, want declared", got)
		}
		if got := (&state.Manifest{}).Coverage(); got != "declared" {
			t.Fatalf("legacy mode %q, want declared", got)
		}
	})
	t.Run("explicit_full", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		if got := manifestOf(t, prep(t, repo, "--coverage", "full")).Coverage(); got != "full" {
			t.Fatalf("mode %q", got)
		}
	})
	t.Run("sample", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		if got := manifestOf(t, prep(t, repo, "--coverage", "sample")).Coverage(); got != "sample" {
			t.Fatalf("mode %q", got)
		}
	})
	t.Run("declared_pass_counts", func(t *testing.T) {
		for tier, want := range map[string]int{"T1": 1, "T2": 2} {
			repo, _ := mkrepo(t, ordinary)
			rc, out, errOut := do("prepare", repo, "--ref", "HEAD", "--tier", tier, "--coverage", "full")
			if rc != 0 {
				t.Fatalf("prepare %s: %d %s %s", tier, rc, out, errOut)
			}
			packetFile := filepath.Join(t.TempDir(), tier+".json")
			if rc, out, errOut = do("packet", "--run", strings.TrimSpace(out), "--pass", "A", "--out", packetFile); rc != 0 {
				t.Fatalf("packet %s: %d %s %s", tier, rc, out, errOut)
			}
			var doc struct {
				Scope struct {
					DeclaredPasses int `json:"declared_passes"`
				}
			}
			b, err := os.ReadFile(packetFile)
			if err != nil || json.Unmarshal(b, &doc) != nil || doc.Scope.DeclaredPasses != want {
				t.Fatalf("%s declared passes %d, want %d", tier, doc.Scope.DeclaredPasses, want)
			}
		}
	})
	t.Run("bad_and_duplicate", func(t *testing.T) {
		repo, stateDir := mkrepo(t, ordinary)
		for _, args := range [][]string{{"--coverage", "unknown"}, {"--coverage", "full", "--coverage", "declared"}} {
			rc, _, _ := do(append([]string{"prepare", repo, "--ref", "HEAD", "--tier", "T0"}, args...)...)
			if rc != exitUsage {
				t.Errorf("%v: exit %d, want %d", args, rc, exitUsage)
			}
		}
		if _, err := os.Stat(filepath.Join(stateDir, "runs")); !os.IsNotExist(err) {
			t.Error("invalid coverage flags created a run")
		}
	})
}
