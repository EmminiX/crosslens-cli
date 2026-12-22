package bundle

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/compat"
)

func readme(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(repoFile("README.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func verifiedRecord(surface, platform, version string) Record {
	return Record{Schema: "crosslens.compat.harness/1", Surface: surface, Platform: platform, SurfaceVersion: version,
		CrosslensVersion: "0.1.0", Date: "2026-10-09", AuthorRole: "implementer", EvidenceReviewerRole: "reviewer",
		Evidence: []Evidence{{}}, Checks: map[string]Check{"W1": {Passed: true}, "W2": {Passed: true}, "W3": {Passed: true}, "W4": {Passed: true}}}
}

func TestReadmeCannotOverstate(t *testing.T) {
	recs, err := LoadRecords(os.DirFS(repoFile()), "compat/records")
	if err != nil {
		t.Fatal(err)
	}
	table := Table(recs, Series)

	t.Run("committed_readme_matches_records", func(t *testing.T) {
		if p := CheckReadme(readme(t), table); len(p) != 0 {
			t.Fatal(p)
		}
	})
	t.Run("hand_edited_status", func(t *testing.T) {
		// Flip the Claude Code Linux row to verified by hand. No record backs it.
		edited := strings.Replace(readme(t), "| Claude Code | linux | unverified | - | - |", "| Claude Code | linux | verified | 2.1.4 | 2026-10-09 |", 1)
		if edited == readme(t) {
			t.Fatal("the fixture edit changed nothing")
		}
		p := CheckReadme(edited, table)
		if len(p) != 1 || !strings.HasPrefix(p[0], "readme-table:") {
			t.Fatalf("problems %v, want one readme-table", p)
		}
	})
	t.Run("claim_outside_the_table", func(t *testing.T) {
		for _, line := range []string{"Claude Code is fully verified.", "Install-verified on Linux.", "this is VERIFIED"} {
			p := CheckReadme(readme(t)+"\n"+line+"\n", table)
			if len(p) != 1 || !strings.HasPrefix(p[0], "readme-overstates:") {
				t.Errorf("%q: problems %v", line, p)
			}
		}
		if p := CheckReadme(readme(t)+"\nunverified surfaces stay unverified.\n", table); len(p) != 0 {
			t.Errorf("unverified flagged: %v", p)
		}
	})
	// The prose claim, not the word "verified": a harness name and "works" in either order, or split
	// over a line break. Each hand-edited README must fail with its own problem.
	overstate := func(t *testing.T, claim string) {
		p := CheckReadme(readme(t)+"\n"+claim+"\n", table)
		if len(p) != 1 || !strings.HasPrefix(p[0], "readme-overstates:") || !strings.Contains(p[0], "works claim") {
			t.Fatalf("%q: problems %v, want one works claim", claim, p)
		}
	}
	t.Run("works_after_name", func(t *testing.T) { overstate(t, "Hermes Agent works.") })
	t.Run("words_reversed", func(t *testing.T) { overstate(t, "It works with Kimi Code.") })
	t.Run("split_over_lines", func(t *testing.T) { overstate(t, "Pi\nworks") })
	t.Run("works_elsewhere_is_fine", func(t *testing.T) {
		if p := CheckReadme(readme(t)+"\nThe parser works. Install works with a home variable.\n", table); len(p) != 0 {
			t.Fatal(p)
		}
	})
	t.Run("markers_missing_or_repeated", func(t *testing.T) {
		for name, text := range map[string]string{
			"none":     strings.NewReplacer(TableStart, "", TableEnd, "").Replace(readme(t)),
			"twice":    readme(t) + TableStart + "\n" + TableEnd,
			"reversed": TableEnd + "\n" + TableStart + "\n",
		} {
			if p := CheckReadme(text, table); len(p) != 1 || !strings.HasPrefix(p[0], "readme-markers:") {
				t.Errorf("%s: problems %v", name, p)
			}
		}
	})
	t.Run("table_follows_the_records", func(t *testing.T) {
		recs := []Record{verifiedRecord("claude-code", "linux", "2.1.4")}
		tab := Table(recs, Series)
		if !strings.Contains(tab, "| Claude Code | linux | verified | 2.1.4 | 2026-10-09 |") {
			t.Fatalf("verified row missing:\n%s", tab)
		}
		if !strings.Contains(tab, "| Claude Code | macos | unverified | - | - |") {
			t.Fatalf("a record for linux changed the macos row:\n%s", tab)
		}
		// Install-verified reads as spec 6.4 words it, and a record for another minor version is ignored.
		kimi := verifiedRecord("kimi", "linux", "1.0.0")
		kimi.Checks["W2"] = Check{}
		if tab := Table([]Record{kimi}, Series); !strings.Contains(tab, "| Kimi Code | linux | install verified, not yet run in a live session | 1.0.0 | 2026-10-09 |") {
			t.Fatalf("kimi row:\n%s", tab)
		}
		old := verifiedRecord("pi", "linux", "1.0.0")
		old.CrosslensVersion = "0.0.9"
		if tab := Table([]Record{old}, Series); strings.Contains(tab, "| Pi | linux | verified") {
			t.Fatalf("a record for another minor version counted:\n%s", tab)
		}
		// Replacing the block yields a README the check accepts.
		out, err := ReplaceTable(strings.Replace(readme(t), "| Claude Code | linux | unverified | - | - |", "| edited |", 1), table)
		if err != nil || out != readme(t) {
			t.Fatalf("ReplaceTable did not restore the generated table: %v", err)
		}
	})
}

// Every record that ships passes the build checks of spec 6.2.
func TestCommittedRecordsPassTheBuildChecks(t *testing.T) {
	root, err := os.OpenRoot(repoFile())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files, _ := fs.Glob(os.DirFS(repoFile()), "compat/records/*.json")
	for _, f := range files {
		b, err := os.ReadFile(repoFile(f))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range VerifyRecord(root, filepath.Base(f), b, scorer(t)) {
			t.Error(p)
		}
	}
	// The binary embeds the same directory the README table is generated from.
	embedded, err := LoadRecords(compat.FS, "records")
	if err != nil || len(embedded) != len(files) {
		t.Fatalf("embedded records %d, on disk %d: %v", len(embedded), len(files), err)
	}
}

func TestSeriesMatchesVersion(t *testing.T) {
	b, err := os.ReadFile(repoFile("cmd", "crosslens", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`var version = "([^"]+)"`).FindSubmatch(b)
	if m == nil || SeriesOf(string(m[1])) != Series {
		t.Fatalf("cmd/crosslens version %q is not in series %s", m, Series)
	}
}
