package render

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
)

// The dashboard tests on the committed fixture: the full-t2 case of fixtures/critique-plan.json,
// the same case the acceptance gates replay through the public commands. Its report holds 15
// claims: 7 kept, 2 merged, 6 set aside, at P1 to P3. testdata/fixture-report.json is that
// report, produced by the fixture pipeline; nothing here touches a real audit.

// fixtureReport loads the committed fixture report.
func fixtureReport(t *testing.T) Report {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "fixture-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rep Report
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatalf("the committed fixture report does not parse: %v", err)
	}
	return rep
}

// The summary tells the truth about the fixture: the urgent count leads, and every count it shows
// is the fixture's own number, re-counted here from the embedded data so the page and the input
// are checked together.
func TestDashboardFixtureSummary(t *testing.T) {
	rep := fixtureReport(t)

	// The input first: a fixture that drifted would make every output check worthless.
	byStatus := map[string]int{}
	keptBySev := map[string]int{}
	for _, f := range rep.Findings {
		byStatus[f.Status]++
		if Counted(f, rep.ReachedTier) {
			keptBySev[f.PolicySeverity]++
		}
	}
	if byStatus["confirmed"] != 7 || byStatus["merged"] != 2 || byStatus["dropped"] != 6 {
		t.Fatalf("the fixture report is not the full-t2 case: %v", byStatus)
	}
	if keptBySev["P1"] != 3 || keptBySev["P2"] != 3 || keptBySev["P3"] != 1 {
		t.Fatalf("the kept severities drifted: %v", keptBySev)
	}

	page := htmlOf(t, rep)

	// The pre-rendered first screen: no JavaScript needed to read the verdict.
	for _, want := range []string{
		"3 urgent fixes. Start here.",           // 3 kept findings at P0 or P1
		"Export route returns any record by id", // the top kept finding, by severity then id
		"service/objects.py · lines 17 to 22",   // its evidence span
		"Kept after re-read",                    // its decision
		"P1 · Urgent",                           // its severity badge
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the static first screen lacks %q", want)
		}
	}

	// The embedded data is the report itself, so the script cannot describe another run.
	start := strings.Index(page, `id="report-data" type="application/json">`) + len(`id="report-data" type="application/json">`)
	var doc struct {
		Findings []struct {
			Status         string `json:"status"`
			PolicySeverity string `json:"policy_severity"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(page[start:start+strings.Index(page[start:], "</script>")]), &doc); err != nil {
		t.Fatalf("the embedded report does not parse: %v", err)
	}
	embStatus, embKept := map[string]int{}, map[string]int{}
	for _, f := range doc.Findings {
		embStatus[f.Status]++
		if f.Status == "confirmed" {
			embKept[f.PolicySeverity]++
		}
	}
	if embStatus["confirmed"] != 7 || embStatus["dropped"] != 6 || embStatus["merged"] != 2 || len(embKept) != 3 {
		t.Errorf("the embedded report does not hold the fixture counts: %v %v", embStatus, embKept)
	}
}

// --compare on the fixture: one kept finding is new against the older report, one older finding
// is fixed, the rest stay open, and the marks travel as inert JSON beside the report.
func TestDashboardFixtureCompare(t *testing.T) {
	cur := fixtureReport(t)

	// The older report: the same fixture with A-0007 no longer counted and one finding that is
	// gone now, so every mark appears.
	old := fixtureOlder(t)

	d := cur.Compare(old)
	if len(d.New) != 1 || d.New[0] != "A-0007" || len(d.Fixed) != 1 || d.Fixed[0] != "X-0001" || len(d.Open) != 6 {
		t.Fatalf("wrong marks on the fixture: new %v fixed %v open %v", d.New, d.Fixed, d.Open)
	}

	b, err := cur.HTML(&redact.Scrubber{}, d)
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	if !strings.Contains(page, "Copy fix brief") {
		t.Error("the page lacks the copy control the script draws per finding")
	}
	start := strings.Index(page, `id="compare-data" type="application/json">`) + len(`id="compare-data" type="application/json">`)
	var doc struct {
		OldRun string   `json:"old_run"`
		New    []string `json:"new"`
		Fixed  []string `json:"fixed"`
		Open   []string `json:"open"`
	}
	if err := json.Unmarshal([]byte(page[start:start+strings.Index(page[start:], "</script>")]), &doc); err != nil {
		t.Fatalf("the embedded compare marks do not parse: %v", err)
	}
	if doc.OldRun != "run-older" || len(doc.New) != 1 || doc.New[0] != "A-0007" || len(doc.Fixed) != 1 || len(doc.Open) != 6 {
		t.Errorf("the embedded compare marks are wrong: %+v", doc)
	}
}

// fixtureOlder is the committed fixture as an older report: A-0007 no longer counted, and one
// counted finding that is gone now, so a compare shows a new, a fixed and six still-open marks.
func fixtureOlder(t *testing.T) Report {
	t.Helper()
	old := fixtureReport(t)
	for i := range old.Findings {
		if old.Findings[i].ID == "A-0007" {
			old.Findings[i].Status = "dropped"
		}
	}
	old.Findings = append(old.Findings, pass.StoredFinding{Finding: pass.Finding{ID: "X-0001", Title: "fixed since",
		Claim: "fixed since", Severity: "P2"}, Status: "confirmed", PolicySeverity: "P2"})
	old.Run = "run-older"
	return old
}

// The filter, the copy control and the compare marks are script behaviour, not markup: when node
// is installed (the CI image and the development Macs have it), the driver in dashboard/ runs the
// real app.js against a DOM stand-in and clicks the real controls on the fixture pages. Without
// node the check skips; the Go-level checks above still run.
func TestDashboardScriptBehaviour(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: the dashboard script behaviour is not checked")
	}
	rep := fixtureReport(t)
	cmp, err := rep.HTML(&redact.Scrubber{}, rep.Compare(fixtureOlder(t)))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.html")
	other := filepath.Join(dir, "compare.html")
	if err := os.WriteFile(plain, []byte(htmlOf(t, rep)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, cmp, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, filepath.Join("dashboard", "app_driver.js"), plain, other).CombinedOutput()
	if err != nil {
		t.Fatalf("the dashboard driver failed: %v\n%s", err, out)
	}
	t.Logf("\n%s", strings.TrimSpace(string(out)))
}
