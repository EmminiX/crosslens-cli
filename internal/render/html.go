package render

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
)

// The dashboard is the approved audit desk design, kept as ordinary files beside this one and
// embedded at build time, so the shipped page is one self-contained offline file with its fonts
// inlined and no network request.
//
//go:embed dashboard/app.css
var appCSS string

//go:embed dashboard/app.js
var appJS string

//go:embed dashboard/page.html
var pageShell string

// HTML renders the report as one self-contained page. The report itself travels as inert JSON in
// a script element: JSON() escapes <, > and &, so model text can never close the element or become
// markup, and the script builds every view from it at run time. With a previous report given,
// the compare marks travel the same way, beside it. The first screen is also rendered here, into
// the same element the script replaces, so the verdict, the partial warning and the first finding
// stay readable without JavaScript. Every untrusted string is redacted first, then HTML-escaped,
// the same order as the other formats.
func (r Report) HTML(s *redact.Scrubber, d *Diff) ([]byte, error) {
	data, err := r.JSON(s)
	if err != nil {
		return nil, err
	}
	cmp := ""
	if d != nil {
		m, merr := json.Marshal(d)
		if merr != nil {
			return nil, merr
		}
		// json.Marshal escapes <, > and & inside strings, so ids and the old run name stay inert.
		cmp = `<script id="compare-data" type="application/json">` + string(m) + `</script>`
	}
	// One replacer pass: the replacement text is never rescanned, so a model claim that happens
	// to hold a token word cannot inject another substitution.
	scriptHash := sha256.Sum256([]byte(appJS))
	return []byte(strings.NewReplacer("{{CSS}}", appCSS, "{{JS}}", appJS, "{{SCRIPT_HASH}}", base64.StdEncoding.EncodeToString(scriptHash[:]),
		"{{CONTENT}}", staticFallback(r, s), "{{DATA}}", string(data), "{{COMPARE}}", cmp).Replace(pageShell)), nil
}

// Diff marks each counted finding of a report against a previous report, so the dashboard can
// show what is new, what was fixed and what is still open. Findings are matched by id: a claim the
// re-read merged into another id reads as fixed, which the page says in plain words.
type Diff struct {
	OldRun string   `json:"old_run"`
	New    []string `json:"new"`
	Fixed  []string `json:"fixed"`
	Open   []string `json:"open"`
}

// Compare counts findings in both reports and marks each id. The old report must already be a
// crosslens.report/1 document; the caller checks that.
func (r Report) Compare(old Report) *Diff {
	counted := func(x Report) map[string]bool {
		m := make(map[string]bool)
		for _, f := range x.Findings {
			if Counted(f, x.ReachedTier) {
				m[f.ID] = true
			}
		}
		return m
	}
	now, before := counted(r), counted(old)
	d := &Diff{OldRun: old.Run, New: []string{}, Fixed: []string{}, Open: []string{}}
	for id := range now {
		if before[id] {
			d.Open = append(d.Open, id)
		} else {
			d.New = append(d.New, id)
		}
	}
	for id := range before {
		if !now[id] {
			d.Fixed = append(d.Fixed, id)
		}
	}
	for _, l := range [][]string{d.New, d.Fixed, d.Open} {
		sort.Strings(l)
	}
	return d
}

// hp builds the pre-rendered first screen. It mirrors the script's own overview: the same counted
// findings, the same severity order, the same words for a partial run and a run with nothing kept.
type hp struct {
	b strings.Builder
	s *redact.Scrubber
}

func (p *hp) f(format string, a ...any) { fmt.Fprintf(&p.b, format+"\n", a...) }

// t is untrusted text made safe: redacted first, then control and format characters made visible
// and markup characters escaped, so model text stays text. It mirrors Escape, the Markdown path's
// helper, with HTML entities in place of backslash escapes.
func (p *hp) t(x string) string {
	c, _ := p.s.String(x)
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(c, "\uFFFD") {
		if !inert(&b, r) {
			b.WriteString(html.EscapeString(string(r)))
		}
	}
	return b.String()
}

var severityWord = map[string]string{"P0": "Critical", "P1": "Urgent", "P2": "Next", "P3": "Later"}

var stateWord = map[string]string{"confirmed": "Kept after re-read", "unadjudicated": "Not checked by a re-read",
	"merged": "Merged into another claim", "dropped": "Set aside by re-read", "unresolved": "Needs a decision"}

func staticFallback(r Report, s *redact.Scrubber) string {
	p := &hp{s: s}
	var live []pass.StoredFinding
	for _, f := range r.Findings {
		if Counted(f, r.ReachedTier) {
			live = append(live, f)
		}
	}
	sort.SliceStable(live, func(i, j int) bool {
		return live[i].PolicySeverity < live[j].PolicySeverity ||
			(live[i].PolicySeverity == live[j].PolicySeverity && live[i].ID < live[j].ID)
	})
	urgent := 0
	for _, f := range live {
		if f.PolicySeverity == "P0" || f.PolicySeverity == "P1" {
			urgent++
		}
	}
	pl := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	var h string
	switch {
	case urgent > 0:
		h = fmt.Sprintf("%d urgent %s. Start here.", urgent, pl(urgent, "fix", "fixes"))
	case len(live) > 0:
		h = fmt.Sprintf("%d %s your attention.", len(live), pl(len(live), "finding needs", "findings need"))
	case r.RunStatus == "complete":
		h = "No findings kept. Check the scope."
	default:
		h = "No findings yet. The audit is partial."
	}
	partial := r.RunStatus != "complete"
	status, statusClass := "Audit finished", ""
	if partial {
		status, statusClass = "Partial audit", " partial"
	}
	p.f(`<div class="page-title"><span class="overline">FINISHED AUDIT · %s</span><div class="title-row"><h1>%s</h1><span class="status%s">%s</span></div><p>%s This does not prove the project is safe.</p></div>`,
		p.t(r.Run), h, statusClass, status, p.t(r.TierSentence))
	if partial {
		p.f(`<div class="alert-box"><strong>Partial audit. Some work is missing.</strong><p>Use the finding below. Check the gaps before you rely on the result.</p><details><summary>Why it is partial</summary>`)
		for _, why := range r.PartialReasons {
			p.f("<p>%s</p>", p.t(why))
		}
		if r.LimitReached {
			p.f("<p>A run limit was reached.</p>")
		}
		p.f(`</details></div>`)
	}
	if len(live) > 0 {
		f := live[0]
		where, state := "No source span recorded", stateWord[f.Status]
		if len(f.SourceSpans) > 0 {
			where = fmt.Sprintf("%s · lines %d to %d", p.t(f.SourceSpans[0].Path), f.SourceSpans[0].StartLine, f.SourceSpans[0].EndLine)
		}
		if state == "" {
			state = f.Status
		}
		p.f(`<section class="focus static-fallback"><span class="overline">YOUR FIRST STEP</span><h2>%s</h2><p>%s · %s</p><div class="meta"><span class="tag severity">%s · %s</span><span>%s</span></div><p class="note">Open this page with JavaScript enabled for the full evidence, or run: crosslens report --run %s --format json</p></section>`,
			p.t(f.Title), where, p.t(f.ID), p.t(f.PolicySeverity), severityWord[f.PolicySeverity], state, p.t(r.Run))
	} else {
		next := "Finish the missing work"
		if r.RunStatus == "complete" {
			next = "Check what was covered"
		}
		p.f(`<section class="focus static-fallback"><span class="overline">YOUR NEXT STEP</span><h2>%s</h2><p>No kept finding is a reason to check the scope, not a safety guarantee.</p><p class="note">Open this page with JavaScript enabled for the coverage ledger, or run: crosslens report --run %s --format json</p></section>`,
			next, p.t(r.Run))
	}
	p.f(`<noscript><p class="note">Interactive details need JavaScript. The verdict and the first finding above stay readable without it.</p></noscript>`)
	return p.b.String()
}
