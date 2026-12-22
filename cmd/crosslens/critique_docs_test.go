package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/schema"
)

func documentedCritique(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "skill", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(b), "The critique file is one wrapper object.")
	if !ok {
		t.Fatal("skill has no critique example")
	}
	_, after, ok = strings.Cut(after, "```json\n")
	if !ok {
		t.Fatal("critique example has no JSON block")
	}
	example, _, ok := strings.Cut(after, "\n```")
	if !ok {
		t.Fatal("critique example JSON block is not closed")
	}
	return []byte(example)
}

func TestDocumentedCritiqueExample(t *testing.T) {
	example := documentedCritique(t)
	if errs, err := schema.ValidateCritique(example, "run-0001"); err != nil || len(errs) != 0 {
		t.Fatalf("documented critique example: %v %v", errs, err)
	}
	run := critRun(t, "T1")
	receipt := receiptOf(t, run, "A-0001")
	path := filepath.Join(t.TempDir(), "assessments.json")
	doc := strings.ReplaceAll(string(example), "run-0001", run)
	doc = strings.ReplaceAll(doc, "R-0001", receipt)
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc, out, errOut := do("submit", "--run", run, "--critique", path); rc != 0 {
		t.Fatalf("documented critique example rejected: %d %s %s", rc, out, errOut)
	}
}
