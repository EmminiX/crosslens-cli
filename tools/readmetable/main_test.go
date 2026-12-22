package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/bundle"
)

const readmeMarkers = bundle.TableStart + "\n| hand written | table |\n" + bundle.TableEnd

// TestRunRejectsBadInvocation keeps both refusals at exit 2: an unknown flag and
// a stray argument.
func TestRunRejectsBadInvocation(t *testing.T) {
	for _, args := range [][]string{{"--not-a-flag"}, {"stray-argument"}} {
		if got := run(args); got != 2 {
			t.Errorf("run(%q) = %d, want 2", args, got)
		}
	}
}

// TestRunFailsOnMissingInputs asserts each absent input is exit 1, not a silent
// success: no records dir here, no README, and a README without the markers.
func TestRunFailsOnMissingInputs(t *testing.T) {
	t.Run("missing_records_dir", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if got := run(nil); got != 1 {
			t.Fatalf("run with no compat/records and no README.md = %d, want 1", got)
		}
	})
	t.Run("missing_readme", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "records", "r.json"), "{}")
		t.Chdir(dir)
		if got := run([]string{"--records", "records"}); got != 1 {
			t.Fatalf("run with a records dir but no README.md = %d, want 1", got)
		}
	})
	t.Run("readme_without_markers", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "records", "r.json"), "{}")
		writeFile(t, filepath.Join(dir, "README.md"), "# no table here\n")
		t.Chdir(dir)
		if got := run([]string{"--records", "records"}); got != 1 {
			t.Fatalf("run on a README without the markers = %d, want 1", got)
		}
	})
}

// TestRunRewritesTable plants a README with a hand-written table between the
// markers and a records dir holding one real record, runs the tool, and asserts
// the text between the markers is now exactly bundle.Table's output with the
// rest of the file untouched.
func TestRunRewritesTable(t *testing.T) {
	record, err := os.ReadFile(filepath.Join("..", "..", "compat", "records", "kimi-macos.json"))
	if err != nil {
		t.Fatalf("read fixture record: %v", err)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "records", "kimi-macos.json"), string(record))
	original := "# crosslens\n\nIntro paragraph.\n\n" + readmeMarkers + "\n\nOutro paragraph.\n"
	readmePath := filepath.Join(dir, "README.md")
	writeFile(t, readmePath, original)

	if !strings.Contains(original, "| hand written | table |") {
		t.Fatal("fixture README should start with a hand-written table")
	}

	t.Chdir(dir)
	if got := run([]string{"--records", "records"}); got != 0 {
		t.Fatalf("run = %d, want 0", got)
	}

	recs, err := bundle.LoadRecords(os.DirFS("."), "records")
	if err != nil {
		t.Fatalf("load records: %v", err)
	}
	want, err := bundle.ReplaceTable(original, bundle.Table(recs, bundle.Series))
	if err != nil {
		t.Fatalf("ReplaceTable: %v", err)
	}
	got, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("read rewritten README: %v", err)
	}
	if string(got) != want {
		t.Fatalf("README not rewritten to the generated table:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(string(got), "| hand written | table |") {
		t.Error("the hand-written table should be gone")
	}
	if !strings.Contains(string(got), "Kimi Code | macos | install verified") {
		t.Errorf("the generated table should carry the record's status:\n%s", got)
	}
	for _, keep := range []string{"# crosslens\n", "Intro paragraph.\n", "\nOutro paragraph.\n"} {
		if !strings.Contains(string(got), keep) {
			t.Errorf("text outside the markers should survive, lost %q", keep)
		}
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
