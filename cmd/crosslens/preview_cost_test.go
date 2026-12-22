package main

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

func TestPreviewCost(t *testing.T) {
	t.Run("exact_line", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"data.txt": strings.Repeat("x", 128000)})
		id := prep(t, repo)
		rc, out, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "claude-haiku-5-5")
		want := "cost estimate (full-read reference, anthropic/claude-haiku-5-5): USD 0.112000; input 64000 tokens; output allowance 32000 tokens; 2 passes; prices 2026-10-10; excludes packet, repeated context, searches, critique and retries; not a spending cap"
		if rc != 0 || !strings.Contains(out, want) {
			t.Fatalf("rc %d, out %q", rc, out)
		}
	})

	t.Run("json_parity", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"data.txt": strings.Repeat("x", 128000)})
		id := prep(t, repo, "--coverage", "full")
		_, out, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "claude-haiku-5-5", "--output-tokens", "8000", "--json")
		var doc previewDoc
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(err)
		}
		ce := doc.CostEstimate
		if ce.Status != "available" || *ce.Provider != "anthropic" || *ce.Model != "claude-haiku-5-5" || ce.InputTokens != 64000 || ce.OutputTokens != 16000 || ce.Passes != 2 || *ce.MicroUSD != 72000 || *ce.PricesRecordedOn != "2026-10-10" || doc.CoverageMode != "full" || doc.SourceTokensPerPass != 32000 || doc.DeclaredPasses != 2 {
			t.Fatalf("doc mismatch: %+v %+v", doc, ce)
		}
	})

	t.Run("no_model", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo)
		_, out, _ := do("preview", "--run", id)
		want := "cost estimate: unavailable; select --provider and --model; harness spend is not measured or bounded by crosslens"
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
		_, jout, _ := do("preview", "--run", id, "--json")
		var doc previewDoc
		if json.Unmarshal([]byte(jout), &doc) != nil || doc.CostEstimate.Status != "model-required" || doc.CostEstimate.MicroUSD != nil || doc.CostEstimate.PricesRecordedOn != nil {
			t.Fatalf("json: %+v", doc.CostEstimate)
		}
	})

	t.Run("unpriced", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo)
		_, out, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "unpriced-model-xyz")
		want := "cost estimate (full-read reference, anthropic/unpriced-model-xyz): unavailable; no recorded price; run with --max-usd is refused (exit 3); --max-tokens does not bound USD"
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
		_, jout, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "unpriced-model-xyz", "--json")
		var doc previewDoc
		if json.Unmarshal([]byte(jout), &doc) != nil || doc.CostEstimate.Status != "unpriced" || *doc.CostEstimate.Provider != "anthropic" || *doc.CostEstimate.Model != "unpriced-model-xyz" || doc.CostEstimate.MicroUSD != nil {
			t.Fatalf("json: %+v", doc.CostEstimate)
		}
	})

	t.Run("bad_flags", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo)
		for _, b := range [][]string{{"--provider", "a"}, {"--model", "b"}, {"--output-tokens", "1"}, {"--provider", "a", "--provider", "b", "--model", "c"}, {"--provider", "a", "--model", "b", "--model", "c"}, {"--provider", "a", "--model", "b", "--output-tokens", "0"}, {"--provider", "a", "--model", "b", "--output-tokens", "-1"}, {"--provider", "a", "--model", "b", "--output-tokens", "x"}, {"--provider", "a", "--model", "b", "--output-tokens", "1", "--output-tokens", "2"}} {
			if rc, _, _ := do(append([]string{"preview", "--run", id}, b...)...); rc != exitUsage {
				t.Fatalf("bad flag allowed: %v", b)
			}
		}
	})

	t.Run("overflow", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo)
		rc, out, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "claude-haiku-5-5", "--output-tokens", "9223372036854775807")
		if rc != exitInput || !strings.Contains(out, "estimate-overflow") {
			t.Fatalf("rc %d, out %s", rc, out)
		}
	})

	t.Run("no_network_or_write", func(t *testing.T) {
		repo, stateDir := mkrepo(t, ordinary)
		id := prep(t, repo)
		runDir := filepath.Join(stateDir, "runs", id)
		ent, _ := os.ReadDir(runDir)
		h := map[string][32]byte{}
		for _, e := range ent {
			b, _ := os.ReadFile(filepath.Join(runDir, e.Name()))
			h[e.Name()] = sha256.Sum256(b)
		}
		for _, args := range [][]string{{"--run", id}, {"--run", id, "--provider", "anthropic", "--model", "claude-haiku-5-5"}, {"--run", id, "--provider", "anthropic", "--model", "unpriced"}} {
			do(append([]string{"preview"}, args...)...)
		}
		for _, e := range ent {
			b, _ := os.ReadFile(filepath.Join(runDir, e.Name()))
			if sha256.Sum256(b) != h[e.Name()] {
				t.Fatalf("modified: %s", e.Name())
			}
		}
	})

	t.Run("classes_sum", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"tests/a_test.go": "1234", "docs/a.md": "12345", "src/a.go": "12345678"})
		id := prep(t, repo)
		_, out, _ := do("preview", "--run", id, "--json")
		var doc previewDoc
		json.Unmarshal([]byte(out), &doc)
		var f int
		var b, tok int64
		for _, c := range doc.SourceByClass {
			f += c.Files
			b += c.Bytes
			tok += c.SourceTokens
		}
		if f != doc.Scope.Selected.Files || b != doc.Scope.Selected.Bytes || tok != doc.TokenEstimate {
			t.Fatalf("mismatch: files=%d bytes=%d tokens=%d", f, b, tok)
		}
	})

	t.Run("token_only_not_usd", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo, "--max-tokens", "10000")
		rc, out, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "unpriced-xyz")
		if rc != 0 || !strings.Contains(out, "--max-tokens does not bound USD") || strings.Contains(out, "USD 0") {
			t.Fatalf("out: %s", out)
		}
		_, jout, _ := do("preview", "--run", id, "--provider", "anthropic", "--model", "unpriced-xyz", "--json")
		var doc previewDoc
		if json.Unmarshal([]byte(jout), &doc) != nil || doc.CostEstimate.MicroUSD != nil {
			t.Fatalf("json: %+v", doc.CostEstimate)
		}
	})
}

func TestClassifySource(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"nested/tests/x.go", "tests"},
		{"latest/x.go", "other"},
		{"tests/unit.go", "tests"},
		{"pkg/test/helper.go", "tests"},
		{"web/__tests__/app.js", "tests"},
		{"src/service_test.go", "tests"},
		{"src/app.test.ts", "tests"},
		{"src/app.spec.ts", "tests"},
		{"docs/guide.md", "docs"},
		{"nested/docs/api.txt", "docs"},
		{"README.md", "docs"},
		{"index.rst", "docs"},
		{"README.txt", "docs"},
		{"LICENSE.TXT", "docs"},
		{"data.txt", "other"},
		{"src/main.go", "other"},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			got := classifySource([]snapshot.File{{Path: c.path, Size: 100}})
			for _, sc := range got {
				if sc.Class == c.want && sc.Files != 1 {
					t.Fatalf("expected 1 file in class %q for path %q, got %+v", c.want, c.path, got)
				}
				if sc.Class != c.want && sc.Files != 0 {
					t.Fatalf("expected 0 files in class %q for path %q, got %+v", sc.Class, c.path, got)
				}
			}
		})
	}
}
