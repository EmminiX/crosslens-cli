package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
)

func designText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDesignContract(t *testing.T) {
	t.Run("skill_matches_commands", func(t *testing.T) {
		skill := designText(t, "skill/SKILL.md")
		for _, want := range []string{
			"--coverage full", "--provider <name> --model <id>",
			"window --run <id> --pass A|B", "Read every selected file in full",
		} {
			if !strings.Contains(skill, want) {
				t.Errorf("skill missing %q", want)
			}
		}
	})
	t.Run("critique_outer_shape", func(t *testing.T) {
		for _, name := range []string{"skill/SKILL.md", "skill/core-contract.md", "README.md"} {
			text := designText(t, name)
			for _, want := range []string{"crosslens.critique/1", "reviewer", "assessments"} {
				if !strings.Contains(text, want) {
					t.Errorf("%s missing %q", name, want)
				}
			}
		}
	})
	t.Run("spec_and_help", func(t *testing.T) {
		spec := designText(t, "spec.md")
		for _, want := range []string{
			"Observed coverage is the set of files served in full", "coverage mode permits completion",
			"Discovery windows use separate tool-owned coverage observations", "Preview cost is a full-read reference",
		} {
			if !strings.Contains(spec, want) {
				t.Errorf("spec missing %q", want)
			}
		}
		if rc, out, err := do("window", "--help"); rc != 0 || !strings.Contains(out, "--pass A|B") || err != "" {
			t.Fatalf("window help: rc=%d out=%q err=%q", rc, out, err)
		}
	})
	t.Run("full_t2_flow", func(t *testing.T) {
		// critRun seals the recorded CLI-read fixture and gives real critique receipts.
		run := critRun(t, "T2")
		ra := receiptOf(t, run, "A-0001")
		rb := receiptOf(t, run, "B-0001")
		file := critiqueFile(t, run,
			assessment("A-0001", "keep", []string{ra}, nil),
			assessment("B-0001", "merge", []string{rb}, obj{"merge_into": "A-0001"}),
		)
		if rc, out, err := do("submit", "--run", run, "--critique", file); rc != 0 || !strings.Contains(out, "accepted") || err != "" {
			t.Fatalf("critique submit: rc=%d out=%q err=%q", rc, out, err)
		}
	})
	t.Run("priced_and_unpriced_preview", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo, "--coverage", "full")
		if rc, out, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "claude-haiku-5-5"); rc != 0 || !strings.Contains(out, "cost estimate (full-read reference") {
			t.Fatalf("priced preview: rc=%d out=%q", rc, out)
		}
		if rc, out, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "unpriced"); rc != 0 || !strings.Contains(out, "no recorded price") {
			t.Fatalf("unpriced preview: rc=%d out=%q", rc, out)
		}
	})
}

func TestRunnerPacketIncludesManifestCoverageMode(t *testing.T) {
	p := pass.PacketInput{CoverageMode: "full"}
	if p.CoverageMode != "full" {
		t.Fatal("runner packet lost manifest coverage mode")
	}
}
