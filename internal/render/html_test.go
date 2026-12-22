package render

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/redact"
)

// The HTML report is one self-contained offline file. These checks hold it to the design contract:
// hostile model text never becomes markup, nothing on the page reaches the network, and the
// pre-rendered first screen tells the truth about partial runs and runs with nothing kept.

// htmlOf renders the report as HTML with a plain scrubber and no compare marks.
func htmlOf(t *testing.T, rep Report) string {
	t.Helper()
	b, err := rep.HTML(&redact.Scrubber{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// screen returns the pre-rendered first screen: the region the script replaces on startup.
func screen(page string) string {
	start := strings.Index(page, `<div id="content">`) + len(`<div id="content">`)
	return page[start : start+strings.Index(page[start:], "</main>")]
}

// H-07: a finding whose title and claim hold Markdown links, HTML and terminal escapes is inert in
// the static first screen, and the embedded JSON keeps its escapes.
func TestHTMLEscape(t *testing.T) {
	page := htmlOf(t, Build(input(t, h07(t), "T1")))
	for _, bad := range []string{"\x1b", "\x07"} {
		if strings.Contains(page, bad) {
			t.Errorf("the page holds a raw %q", bad)
		}
	}
	content := screen(page)
	for _, bad := range []string{"<b>", "<script", "<img", "onerror=alert(1)>"} {
		if strings.Contains(content, bad) {
			t.Errorf("the first screen holds a raw %q", bad)
		}
	}
	for _, want := range []string{"&lt;b&gt;bold&lt;/b&gt;", "&lt;img src=x onerror=alert(1)&gt;", `\u{001b}[31m`} {
		if !strings.Contains(content, want) {
			t.Errorf("the first screen lacks the escaped form %q", want)
		}
	}
	// The report data is inert JSON: <, > and & are escaped, so model text cannot close the
	// script element it travels in.
	i := strings.Index(page, `id="report-data"`)
	if i < 0 || !strings.Contains(page[i:], `\u003cscript`) {
		t.Error("the embedded report does not escape < in JSON")
	}
}

// No network: the page loads no outside asset, and the fonts and the script are inlined.
func TestHTMLSelfContained(t *testing.T) {
	page := htmlOf(t, Build(input(t, h07(t), "T1")))
	for _, bad := range []string{"src=\"http", "href=\"http", "@import", "url(http", "url(\"http", "fetch(", "XMLHttpRequest"} {
		if strings.Contains(page, bad) {
			t.Errorf("the page reaches out or misses an inline asset: %q", bad)
		}
	}
	for _, want := range []string{"data:font/woff2;base64,", `id="report-data"`, "data-view=\"overview\"", "data-view=\"fix\"",
		"data-view=\"coverage\"", "data-view=\"run\"", "data-view=\"handoff\"", "prefers-reduced-motion", `id="report-file"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

// The pre-rendered first screen mirrors the script's verdict: urgent count first, the top finding
// named, a partial run warned about, and a run with nothing kept never called clean or complete.
func TestHTMLStaticVerdict(t *testing.T) {
	rep := Build(input(t, h07(t), "T1"))
	page := htmlOf(t, rep)
	if !strings.Contains(page, "1 urgent fix. Start here.") {
		t.Error("the static headline does not lead with the urgent count")
	}
	if !strings.Contains(page, `class="focus static-fallback"`) || !strings.Contains(page, "&lt;img") {
		t.Error("the static first finding is missing or not escaped")
	}

	// Zero findings, complete: the honest wording, never a safety claim.
	empty := input(t, h07(t), "T1")
	empty.Result.Findings = nil
	content := screen(htmlOf(t, Build(empty)))
	if !strings.Contains(content, "No findings kept. Check the scope.") {
		t.Error("the empty report does not say to check the scope")
	}
	if !strings.Contains(content, "does not prove the project is safe") {
		t.Error("the empty report drops the honesty sentence")
	}
	for _, w := range strings.Fields(strings.ToLower(content)) {
		if w == "clean" || w == "100%" || w == "secure" {
			t.Errorf("the empty first screen claims %q", w)
		}
	}

	// Partial with nothing kept: the warning stays, the headline says the audit is partial.
	empty.Result.RunStatus = "partial"
	empty.Result.PartialReasons = []string{"Pass B did not finish."}
	content = screen(htmlOf(t, Build(empty)))
	for _, want := range []string{"No findings yet. The audit is partial.", "Partial audit. Some work is missing.", "Pass B did not finish."} {
		if !strings.Contains(content, want) {
			t.Errorf("the partial report lacks %q", want)
		}
	}
}

// The embedded report is the redacted JSON report itself: it parses and holds the finding the
// static screen names, so the two can never describe different runs.
func TestHTMLDataIsTheReport(t *testing.T) {
	rep := Build(input(t, h07(t), "T1"))
	page := htmlOf(t, rep)
	start := strings.Index(page, `id="report-data" type="application/json">`) + len(`id="report-data" type="application/json">`)
	end := start + strings.Index(page[start:], "</script>")
	var doc struct {
		Schema   string `json:"schema"`
		Findings []struct{ ID, Title string }
	}
	if err := json.Unmarshal([]byte(page[start:end]), &doc); err != nil {
		t.Fatalf("the embedded report is not JSON: %v", err)
	}
	if doc.Schema != "crosslens.report/1" || len(doc.Findings) != 1 || doc.Findings[0].ID != rep.Findings[0].ID {
		t.Errorf("the embedded report does not match the report: %v", doc.Schema)
	}
}

// --compare: counted findings are marked new, fixed or still open against a previous report, the
// marks travel as inert JSON beside the report data, and no compare leaves the slot empty.
func TestHTMLCompare(t *testing.T) {
	cur := Build(input(t, h07(t), "T1"))
	if page := htmlOf(t, cur); strings.Contains(page, `id="compare-data"`) {
		t.Error("a report without --compare embeds compare marks")
	}

	// The previous report kept nothing: the current finding is new.
	nothing := input(t, h07(t), "T1")
	nothing.Result.Findings = nil
	d := cur.Compare(Build(nothing))
	if len(d.New) != 1 || d.New[0] != cur.Findings[0].ID || len(d.Open) != 0 || len(d.Fixed) != 0 {
		t.Errorf("wrong marks against an empty old report: %+v", d)
	}

	// The previous report held the same finding plus one that is gone now: still open and fixed.
	withGone := input(t, h07(t), "T1")
	gone := h07(t)
	gone.ID, gone.Title = "X-9", "fixed since"
	withGone.Result.Findings = append(withGone.Result.Findings, gone)
	d = cur.Compare(Build(withGone))
	if len(d.Open) != 1 || d.Open[0] != cur.Findings[0].ID || len(d.Fixed) != 1 || d.Fixed[0] != "X-9" || len(d.New) != 0 {
		t.Errorf("wrong marks against the older report: %+v", d)
	}

	b, err := cur.HTML(&redact.Scrubber{}, d)
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	start := strings.Index(page, `id="compare-data" type="application/json">`)
	if start < 0 {
		t.Fatal("the compare marks are not embedded")
	}
	if !strings.Contains(page, "Copy fix brief") {
		t.Error("the page lacks the copy control the script draws per finding")
	}
	start += len(`id="compare-data" type="application/json">`)
	var doc struct {
		OldRun string   `json:"old_run"`
		New    []string `json:"new"`
		Fixed  []string `json:"fixed"`
		Open   []string `json:"open"`
	}
	if err := json.Unmarshal([]byte(page[start:start+strings.Index(page[start:], "</script>")]), &doc); err != nil {
		t.Fatalf("the compare marks are not JSON: %v", err)
	}
	if doc.OldRun != "run-1" || len(doc.Open) != 1 || len(doc.Fixed) != 1 || doc.Fixed[0] != "X-9" {
		t.Errorf("the embedded marks are wrong: %+v", doc)
	}
}

func TestHTMLCompareUsesEmptyArrays(t *testing.T) {
	empty := input(t, h07(t), "T1")
	empty.Result.Findings = nil
	report := Build(empty)
	page, err := report.HTML(&redact.Scrubber{}, report.Compare(report))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"new", "fixed", "open"} {
		if !strings.Contains(string(page), `"`+field+`":[]`) {
			t.Errorf("compare field %q is not an empty array", field)
		}
	}
}
