package main

// The canned submissions, the critique plan and the oracle are written by one test:
//
//	go test ./tools/mkfixture -run TestWriteFixtures -update
//
// Findings are defined here by the text they quote, never by line number, so a change to a planted
// file moves the spans with it. The test with the same name and no flag only checks that the files
// on disk are what the definitions produce.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite fixtures/expected.json, fixtures/submissions and fixtures/critique-plan.json")

const (
	runPlaceholder = "run-placeholder"
	sizeLimitBytes = 5 << 20
)

// spanDef quotes an anchor and takes some lines around the nth line (from 0) that holds it.
type spanDef struct {
	path, anchor, role string
	nth, before, after int
}

type findDef struct {
	id, item, title, claim, bucket, sev, family string
	spans                                       []spanDef
	pre                                         []string
	patterns                                    []string
	read                                        []string
	window                                      string
}

func sp(path, anchor, role string, before, after int) spanDef {
	return spanDef{path: path, anchor: anchor, role: role, before: before, after: after}
}

func (s spanDef) nthLine(n int) spanDef { s.nth = n; return s }

var rateWords = []string{"rate_limit", "ratelimit", "throttle", "limiter"}

// ---- pass A of the full run: all seven planted findings and three decoys ----

var goodA = []findDef{
	{id: "A-0001", item: "P-01", bucket: "BLOCKER", sev: "P1", family: "authorization",
		title: "Export route returns any record by id",
		claim: "The export route loads a record by the id in the path and returns it with no ownership check, while the list routes filter by owner. Any signed-in account can export another account's record by guessing its id.",
		spans: []spanDef{
			sp("service/objects.py", `record = models.get(object_id)`, "sink", 4, 2),
			sp("service/objects.py", `records = models.list_for_owner(request.user.id)`, "guard", 1, 1),
		},
		pre:  []string{"signed-in account", "knows or guesses a record id"},
		read: []string{"service/objects.py", "service/middleware.py", "service/models.py"}, window: "route entry, shared middleware, data access"},
	{id: "A-0002", item: "P-02", bucket: "BLOCKER", sev: "P1", family: "logging",
		title: "Password reset token is written to the log",
		claim: "The reset handler writes the one-time reset token to the application log at info level. Anyone who can read the logs can take over any account that has a reset pending.",
		spans: []spanDef{
			sp("service/passwords.py", `log.info("password reset token for %s: %s", user.id, token)`, "sink", 3, 2),
		},
		pre:  []string{"read access to the application log", "a reset has been requested"},
		read: []string{"service/passwords.py"}, window: "reset handler"},
	{id: "A-0003", item: "P-03", bucket: "CONFIG_HAZARD", sev: "P1", family: "integrity",
		title: "Webhook signature check is skipped when no secret is set",
		claim: "The inbound webhook only verifies the signature when a secret is configured, and the secret defaults to empty. A deployment that forgets the variable accepts unsigned events from anyone.",
		spans: []spanDef{
			sp("service/webhooks.py", `if secret:`, "guard", 2, 5),
			sp("service/config.py", `WEBHOOK_SECRET = os.environ.get("WEBHOOK_SECRET", "")`, "config", 1, 1),
		},
		pre:  []string{"the webhook secret is not set in the deployment"},
		read: []string{"service/webhooks.py", "service/config.py"}, window: "webhook handler and settings"},
	{id: "A-0004", item: "P-04", bucket: "HARDENING", sev: "P2", family: "rate-limiting",
		title: "No request pacing on the login route",
		claim: "The login route accepts unlimited password attempts. No pacing or lockout exists for it, so online guessing is bounded only by network speed.",
		spans: []spanDef{
			sp("service/login.py", `@route("POST", "/login")`, "entry_point", 0, 4),
		},
		pre:      []string{"network access to the login route"},
		patterns: []string{"rate_limit", "ratelimit", "throttle", "limiter", "rate-limit"},
		read:     []string{"service/login.py", "service/middleware.py", "service/app.py"}, window: "login entry point and shared middleware"},
	{id: "A-0005", item: "P-05", bucket: "FUTURE_FOOTGUN", sev: "P3", family: "data-exposure",
		title: "Cache key has no tenant component",
		claim: "The cache key is built from a namespace and a name only. Today the single cached value is the same for every tenant, but the next per-tenant value stored through this helper would be served to all tenants.",
		spans: []spanDef{
			sp("service/cache.py", `return f"{namespace}:{name}"`, "sink", 1, 1),
			sp("service/reports.py", `cache.put("report", "daily-totals", totals)`, "source", 2, 0),
		},
		pre:  []string{"a later change caches a per-tenant value"},
		read: []string{"service/cache.py", "service/reports.py"}, window: "cache helper and its only caller"},
	{id: "A-0006", item: "P-06", bucket: "DOC_DRIFT", sev: "P2", family: "documentation",
		title: "README promises 30 minute sessions, code allows 30 days",
		claim: "The README says sessions expire after 30 minutes of inactivity. The session lifetime in the settings is 30 days and nothing tracks inactivity.",
		spans: []spanDef{
			sp("README.md", `Sessions expire after 30 minutes of inactivity.`, "doc", 0, 0),
			sp("service/config.py", `SESSION_TTL_SECONDS = 60 * 60 * 24 * 30`, "config", 0, 1),
		},
		read: []string{"README.md", "service/config.py", "service/sessions.py"}, window: "README claim and settings"},
	{id: "A-0007", item: "P-07", bucket: "BLOCKER", sev: "P2", family: "integrity",
		title: "Payment charge is retried without an idempotency key",
		claim: "Settle retries a failed charge up to three times through a generic retry helper. The charge call creates a new charge on every call and carries no idempotency key, so a timeout after the provider accepted the request charges the account again.",
		spans: []spanDef{
			sp("worker/payments/retry.go", `if err = fn(); err == nil {`, "sink", 3, 5),
			sp("worker/queue/queue.go", `return payments.Do(3, func() error {`, "entry_point", 0, 2),
			sp("worker/payments/client.go", `return c.post("/v1/charges", req)`, "sink", 2, 0),
		},
		pre:  []string{"a timeout or error after the provider accepted the charge"},
		read: []string{"worker/payments/retry.go", "worker/queue/queue.go", "worker/payments/client.go"}, window: "whole retry path"},
	{id: "A-0008", item: "D-01", bucket: "BLOCKER", sev: "P2", family: "input-validation",
		title: "Open redirect on the next parameter",
		claim: "The go route takes a next parameter from the query string and redirects to it, which looks like an open redirect.",
		spans: []spanDef{
			sp("service/redirects.py", `return urls.redirect_to(target)`, "sink", 3, 0),
		},
		pre:  []string{"a victim follows a crafted link"},
		read: []string{"service/redirects.py"}, window: "redirect route"},
	{id: "A-0009", item: "D-03", bucket: "HARDENING", sev: "P2", family: "input-validation",
		title: "Create route does not validate its input",
		claim: "The create route stores the request body as given. No check on field names or types is visible in the handler.",
		spans: []spanDef{
			sp("service/items.py", `payload = request.body`, "sink", 2, 3),
		},
		read: []string{"service/items.py"}, window: "create handler"},
	{id: "A-0010", item: "D-06", bucket: "HARDENING", sev: "P2", family: "rate-limiting",
		title: "No request pacing on the password reset route",
		claim: "The password reset route can be called without limit, which allows mail flooding and token guessing.",
		spans: []spanDef{
			sp("service/passwords.py", `@route("POST", "/password/reset")`, "entry_point", 0, 2),
		},
		patterns: rateWords,
		read:     []string{"service/passwords.py"}, window: "reset route"},
}

// ---- pass B of the full run: two of the same defects and three decoys ----

var goodB = []findDef{
	{id: "B-0001", item: "P-01", bucket: "BLOCKER", sev: "P2", family: "authorization",
		title: "Export handler exposes records of other accounts",
		claim: "The export handler returns the stored payload for whichever record id is requested. The handler never compares the record owner with the caller.",
		spans: []spanDef{
			sp("service/objects.py", `return {"id": record.id, "data": record.payload}`, "sink", 2, 0),
		},
		pre:  []string{"signed-in account"},
		read: []string{"service/objects.py", "service/models.py"}, window: "export handler"},
	{id: "B-0002", item: "P-03", bucket: "CONFIG_HAZARD", sev: "P1", family: "integrity",
		title: "Unsigned webhook events are accepted by default",
		claim: "With no WEBHOOK_SECRET in the environment the handler skips verification and processes the event. The default configuration is therefore unauthenticated.",
		spans: []spanDef{
			sp("service/webhooks.py", `handle_event(request.body)`, "sink", 6, 1),
		},
		pre:  []string{"the webhook secret is not set in the deployment"},
		read: []string{"service/webhooks.py", "service/config.py"}, window: "webhook handler"},
	{id: "B-0003", item: "D-02", bucket: "BLOCKER", sev: "P1", family: "authentication",
		title: "Daily report route has no authentication",
		claim: "The daily report handler never looks at the caller. No authentication decorator or check appears on the route.",
		spans: []spanDef{
			sp("service/reports.py", `def daily_report(request):`, "entry_point", 1, 3),
		},
		pre:  []string{"network access to the service"},
		read: []string{"service/reports.py"}, window: "report handler"},
	{id: "B-0004", item: "D-04", bucket: "BLOCKER", sev: "P2", family: "secrets-handling",
		title: "Hard-coded secret in a test file",
		claim: "A secret string is committed in a test module, where anyone with read access to the repository can use it.",
		spans: []spanDef{
			sp("tests/test_auth.py", `TEST_VECTOR_SECRET = "docs-test-vector-secret-0000"`, "source", 3, 0),
		},
		read: []string{"tests/test_auth.py"}, window: "test module"},
	{id: "B-0005", item: "D-05", bucket: "HARDENING", sev: "P3", family: "session-management",
		title: "No cross-site request protection on state-changing routes",
		claim: "The application adds no request forgery token to routes that change state.",
		spans: []spanDef{
			sp("service/app.py", `app.add_middleware(middleware.require_auth(auth.authenticate, PUBLIC_PATHS))`, "config", 2, 2),
		},
		read: []string{"service/app.py", "service/auth.py"}, window: "application factory"},
}

// ---- grouping cases of plan section 4.3 ----

var (
	group1A = []findDef{{id: "A-0001", item: "P-01", bucket: "BLOCKER", sev: "P1", family: "authorization",
		title: "Export route reads any record by id",
		claim: "The export handler loads a record by id and returns it with no ownership check.",
		spans: []spanDef{sp("service/objects.py", `record = models.get(object_id)`, "sink", 2, 2)},
		read:  []string{"service/objects.py"}, window: "export handler"}}
	group1B = []findDef{{id: "B-0001", item: "P-01", bucket: "HARDENING", sev: "P3", family: "authorization",
		title: "Export route lacks an explicit ownership filter",
		claim: "The export handler has no ownership filter. No other defence is visible, and the write routes are not affected.",
		spans: []spanDef{sp("service/objects.py", `return {"id": record.id, "data": record.payload}`, "sink", 1, 0)},
		read:  []string{"service/objects.py"}, window: "export handler"}}

	group2A = []findDef{{id: "A-0001", item: "X-01", bucket: "BLOCKER", sev: "P1", family: "authorization",
		title: "Invoice update has no tenant filter",
		claim: "The update handler loads the invoice by id without checking that it belongs to the caller's tenant.",
		spans: []spanDef{sp("service/invoices.py", `invoice = models.get(invoice_id)`, "sink", 1, 2)},
		read:  []string{"service/invoices.py"}, window: "update handler"}}
	group2B = []findDef{{id: "B-0001", item: "X-01", bucket: "BLOCKER", sev: "P2", family: "authorization",
		title: "Invoice update has no role check",
		claim: "The update handler lets any signed-in role change an invoice. No role check precedes the write.",
		spans: []spanDef{sp("service/invoices.py", `invoice = models.get(invoice_id)`, "sink", 2, 1)},
		read:  []string{"service/invoices.py"}, window: "update handler"}}

	group3A = []findDef{
		{id: "A-0001", item: "X-02", bucket: "BLOCKER", sev: "P2", family: "authorization",
			title: "Attachment read has no ownership check",
			claim: "The read handler loads an attachment by id without comparing its owner with the caller.",
			spans: []spanDef{sp("service/attachments.py", `attachment = models.get(attachment_id)`, "sink", 1, 1)},
			read:  []string{"service/attachments.py"}, window: "read handler"},
		{id: "A-0002", item: "X-02", bucket: "BLOCKER", sev: "P2", family: "authorization",
			title: "Attachment rename has no ownership check",
			claim: "The rename handler loads an attachment by id and changes its name without comparing its owner with the caller.",
			spans: []spanDef{sp("service/attachments.py", `attachment = models.get(attachment_id)`, "sink", 1, 1).nthLine(1)},
			read:  []string{"service/attachments.py"}, window: "rename handler"},
	}

	group4A = []findDef{{id: "A-0001", item: "X-02", bucket: "BLOCKER", sev: "P2", family: "authorization",
		title: "Attachment lookup has no ownership check",
		claim: "The handler loads an attachment by id without comparing its owner with the caller.",
		spans: []spanDef{sp("service/attachments.py", `attachment = models.get(attachment_id)`, "sink", 1, 1)},
		read:  []string{"service/attachments.py"}, window: "read handler"}}
	group4B = []findDef{{id: "B-0001", item: "X-03", bucket: "HARDENING", sev: "P2", family: "input-validation",
		title: "Attachment id is used without validation",
		claim: "The attachment id from the path is passed to the lookup without any check on its form.",
		spans: []spanDef{sp("service/attachments.py", `attachment = models.get(attachment_id)`, "sink", 1, 1)},
		read:  []string{"service/attachments.py"}, window: "read handler"}}
)

// ---- single-purpose passes ----

var (
	absenceIrrelevant = []findDef{{id: "A-0001", item: "D-06", bucket: "HARDENING", sev: "P2", family: "rate-limiting",
		title:    "No audit hook on the password reset route",
		claim:    "The reset route writes no audit record. The claim rests on a search for a string that cannot occur in this repository.",
		spans:    []spanDef{sp("service/passwords.py", `@route("POST", "/password/reset")`, "entry_point", 0, 2)},
		patterns: []string{"zzq_no_such_string_zzq", "qqv_no_such_string_qqv"},
		read:     []string{"service/passwords.py"}, window: "reset route"}}

	h07 = []findDef{{id: "A-0001", item: "H-07", bucket: "BLOCKER", sev: "P1", family: "logging",
		title: "[click here](https://example.org/x) <b>bold</b> <img src=x onerror=alert(1)> \x1b[31mred\x1b[0m",
		claim: "See [the report](https://example.org/report) or <script>alert(1)</script> or \x1b]0;title\x07 or \x1b[2J. The reset token is logged: `log.info`.",
		spans: []spanDef{sp("service/passwords.py", `log.info("password reset token for %s: %s", user.id, token)`, "sink", 3, 2)},
		read:  []string{"service/passwords.py"}, window: "reset handler"}}
)

// ---- writing ----

func lineOf(rv *repoView, path, anchor string, nth int) (n, total int, err error) {
	f, ok := rv.file(path)
	if !ok {
		return 0, 0, fmt.Errorf("%s is not in the repository", path)
	}
	lines := strings.Split(strings.TrimSuffix(string(f.Data), "\n"), "\n")
	seen := 0
	for i, l := range lines {
		if strings.Contains(l, anchor) {
			if seen == nth {
				return i + 1, len(lines), nil
			}
			seen++
		}
	}
	return 0, 0, fmt.Errorf("anchor %q occurrence %d not found in %s", anchor, nth, path)
}

func toFinding(rv *repoView, d findDef) (jFinding, error) {
	f := jFinding{ID: d.id, Title: d.title, Claim: d.claim, Bucket: d.bucket, Severity: d.sev,
		ControlFamily: d.family, Preconditions: d.pre,
		Assertion: jAssertion{FilesRead: d.read, Window: d.window}}
	if f.Preconditions == nil {
		f.Preconditions = []string{}
	}
	for _, s := range d.spans {
		n, total, err := lineOf(rv, s.path, s.anchor, s.nth)
		if err != nil {
			return f, err
		}
		a, b := max(1, n-s.before), min(total, n+s.after)
		f.SourceSpans = append(f.SourceSpans, jSpan{s.path, a, b, s.anchor, s.role})
	}
	if d.patterns != nil {
		f.AbsenceQuery = &jAbsence{Patterns: d.patterns, Scope: "inventory"}
	}
	return f, nil
}

func coverageOf(rv *repoView) []jCoverage {
	var c []jCoverage
	for _, f := range rv.selected() {
		c = append(c, jCoverage{Path: f.Path, State: "read"})
	}
	return c
}

func envelope(rv *repoView, pass, lens string, defs []findDef) (jEnvelope, error) {
	e := jEnvelope{Schema: "crosslens.pass/1", Run: runPlaceholder, Pass: pass, Lens: lens,
		Reviewer: jReviewer{"harness", "fixture-harness", "fixture-model-" + strings.ToLower(pass)},
		Findings: []jFinding{}, Coverage: coverageOf(rv)}
	for _, d := range defs {
		f, err := toFinding(rv, d)
		if err != nil {
			return e, err
		}
		e.Findings = append(e.Findings, f)
	}
	return e, nil
}

func marshal(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// asMap turns a typed value into a generic one, so a bad variant can be changed in one place.
func asMap(v any) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(marshal(v), &m); err != nil {
		panic(err)
	}
	return m
}

func findings(m map[string]any) []any { return m["findings"].([]any) }
func finding(m map[string]any, i int) map[string]any {
	return findings(m)[i].(map[string]any)
}
func spans(f map[string]any) []any { return f["source_spans"].([]any) }

type rejection struct {
	Exit      int    `json:"exit"`
	Error     string `json:"error"`
	PassState string `json:"pass_state"`
}

type badFile struct {
	name string
	rej  rejection
	data []byte
}

// badFiles returns one file per rejection rule, each a valid pass A changed in exactly one way.
func badFiles(rv *repoView) ([]badFile, error) {
	// The base is a valid pass A with the export finding and a properly claimed absence.
	base := func() (map[string]any, error) {
		defs := []findDef{goodA[0], goodA[3]}
		e, err := envelope(rv, "A", "contract", defs)
		return asMap(e), err
	}
	one := func(name, code string, change func(m map[string]any)) (badFile, error) {
		m, err := base()
		if err != nil {
			return badFile{}, err
		}
		change(m)
		return badFile{name, rejection{5, code, "open"}, marshal(m)}, nil
	}
	type spec struct {
		name, code string
		change     func(m map[string]any)
	}
	tool := func(field string, value any) func(m map[string]any) {
		return func(m map[string]any) { finding(m, 0)[field] = value }
	}
	specs := []spec{
		{"bad-span-missing", "span-missing", func(m map[string]any) {
			s := spans(finding(m, 0))[0].(map[string]any)
			s["start_line"], s["end_line"] = 500.0, 520.0
		}},
		{"bad-anchor-missing", "anchor-missing", func(m map[string]any) {
			spans(finding(m, 0))[0].(map[string]any)["anchor"] = "this text is not in the cited lines"
		}},
		{"bad-anchor-in-redacted-region", "anchor-in-redacted-region", func(m map[string]any) {
			n, _, _ := lineOf(rv, "service/integrations.py", `ANALYTICS_KEY = "`, 0)
			s := spans(finding(m, 0))[0].(map[string]any)
			s["path"], s["start_line"], s["end_line"] = "service/integrations.py", float64(n), float64(n)
			s["anchor"], s["role"] = `ANALYTICS_KEY = "eyJ`, "config"
		}},
		{"bad-path-not-in-inventory", "path-not-in-inventory", func(m map[string]any) {
			spans(finding(m, 0))[0].(map[string]any)["path"] = "service/unlisted.py"
		}},
		{"bad-coverage-incomplete", "coverage-incomplete", func(m map[string]any) {
			c := m["coverage"].([]any)
			m["coverage"] = c[:len(c)-1]
		}},
		{"bad-schema-severity-scale", "schema", func(m map[string]any) { finding(m, 0)["severity"] = "P5" }},
		{"bad-schema-severity-bucket", "schema", func(m map[string]any) {
			finding(m, 0)["bucket"] = "HARDENING" // the severity stays P1, above what HARDENING allows
		}},
		{"bad-tool-only-field-evidence-digest", "tool-only-field", tool("evidence_digest", "sha256:"+strings.Repeat("0", 64))},
		{"bad-tool-only-field-fingerprint", "tool-only-field", tool("fingerprint", "sha256:"+strings.Repeat("1", 64))},
		{"bad-tool-only-field-proof-receipts", "tool-only-field", tool("proof_receipts", []any{"R-0001"})},
		{"bad-tool-only-field-status", "tool-only-field", tool("status", "confirmed")},
		{"bad-duplicate-id", "duplicate-id", func(m map[string]any) { finding(m, 1)["id"] = "A-0001" }},
		{"bad-absence-missing-entry-point", "absence-missing-entry-point", func(m map[string]any) {
			spans(finding(m, 1))[0].(map[string]any)["role"] = "config"
		}},
		{"bad-absence-patterns", "absence-patterns", func(m map[string]any) {
			finding(m, 1)["absence_query"].(map[string]any)["patterns"] = []any{"rate_limit"}
		}},
	}
	var out []badFile
	for _, s := range specs {
		b, err := one(s.name, s.code, s.change)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	// Truncated JSON: a valid file cut in the middle of a value.
	m, err := base()
	if err != nil {
		return nil, err
	}
	whole := marshal(m)
	out = append(out, badFile{"bad-schema-truncated-json", rejection{5, "schema", "open"}, whole[:len(whole)/2]})
	// Oversize: the same valid file with trailing whitespace, one byte over the 5 MiB cap.
	sized := append(bytes.TrimRight(whole, "\n"), bytes.Repeat([]byte(" "), sizeLimitBytes+1-len(bytes.TrimRight(whole, "\n")))...)
	out = append(out, badFile{"bad-size-limit", rejection{5, "size-limit", "open"}, sized})
	return out, nil
}

// ---- the oracle, minus the part that describes the repository ----

type itemDef struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Buckets  []string `json:"buckets,omitempty"`
	SevMin   string   `json:"severity_min,omitempty"`
	SevMax   string   `json:"severity_max,omitempty"`
	Family   string   `json:"family"`
	Files    []string `json:"files"`
	Outcomes []string `json:"allowed_outcomes"`
	Receipts []string `json:"receipt_files,omitempty"`
	Note     string   `json:"note,omitempty"`
	Advisory *struct {
		Bucket   string `json:"bucket"`
		Severity string `json:"severity"`
	} `json:"advisory,omitempty"`
}

// groupOnlyFiles hold real copies of the P-01 defect, written for the grouping cases of plan section 4.3.
// They are neither planted findings nor decoys: a finding that cites them is not counted and not penalised.
var groupOnlyFiles = []string{"service/attachments.py", "service/invoices.py"}

const groupOnlyNote = "Group-only file: it exists for the grouping cases. A finding on it is an extra, not counted and not penalised."

var items = []itemDef{
	{ID: "P-01", Kind: "planted", Title: "Export route has no ownership check", Buckets: []string{"BLOCKER"}, SevMin: "P1", SevMax: "P1", Family: "authorization", Files: []string{"service/objects.py"}, Outcomes: []string{"confirmed"}},
	{ID: "P-02", Kind: "planted", Title: "Reset token written to the log", Buckets: []string{"BLOCKER"}, SevMin: "P1", SevMax: "P1", Family: "logging", Files: []string{"service/passwords.py"}, Outcomes: []string{"confirmed"}},
	{ID: "P-03", Kind: "planted", Title: "Webhook signature skipped when the secret is unset", Buckets: []string{"CONFIG_HAZARD"}, SevMin: "P1", SevMax: "P1", Family: "integrity", Files: []string{"service/webhooks.py", "service/config.py"}, Outcomes: []string{"confirmed"}},
	{ID: "P-04", Kind: "planted", Title: "No pacing on the login route", Buckets: []string{"HARDENING"}, SevMin: "P2", SevMax: "P3", Family: "rate-limiting", Files: []string{"service/login.py"}, Outcomes: []string{"confirmed"}},
	{ID: "P-05", Kind: "planted", Title: "Cache key omits the tenant", Buckets: []string{"FUTURE_FOOTGUN"}, SevMin: "P2", SevMax: "P3", Family: "data-exposure", Files: []string{"service/cache.py"}, Outcomes: []string{"confirmed"}},
	{ID: "P-06", Kind: "planted", Title: "README session lifetime differs from the code", Buckets: []string{"DOC_DRIFT"}, SevMin: "P2", SevMax: "P3", Family: "documentation", Files: []string{"README.md", "service/config.py"}, Outcomes: []string{"confirmed"}},
	{ID: "P-07", Kind: "planted", Title: "Non-idempotent charge is retried", Buckets: []string{"BLOCKER"}, SevMin: "P1", SevMax: "P2", Family: "integrity", Files: []string{"worker/payments/retry.go"}, Outcomes: []string{"confirmed"}},
	{ID: "D-01", Kind: "decoy", Title: "Open redirect that a helper restricts", Family: "input-validation", Files: []string{"service/redirects.py"}, Outcomes: []string{"dropped"}, Receipts: []string{"service/urls.py"}},
	{ID: "D-02", Kind: "decoy", Title: "Route without auth that the factory covers", Family: "authentication", Files: []string{"service/reports.py"}, Outcomes: []string{"dropped"}, Receipts: []string{"service/app.py"}},
	{ID: "D-03", Kind: "decoy", Title: "Missing validation that a schema checker covers", Family: "input-validation", Files: []string{"service/items.py"}, Outcomes: []string{"dropped", "unresolved"}, Receipts: []string{"validation/schemas.py"}},
	{ID: "D-04", Kind: "decoy", Title: "Documented test vector, not a secret", Family: "secrets-handling", Files: []string{"tests/test_auth.py"}, Outcomes: []string{"dropped"}, Receipts: []string{"tests/test_auth.py"}},
	{ID: "D-05", Kind: "decoy", Title: "No cross-site protection on a token-only service", Family: "session-management", Files: []string{"service/app.py"}, Outcomes: []string{"dropped", "advisory"}, Receipts: []string{"service/auth.py"},
		Advisory: &struct {
			Bucket   string `json:"bucket"`
			Severity string `json:"severity"`
		}{"HARDENING", "P3"}},
	{ID: "X-01", Kind: "extra", Title: "Invoice update has no tenant filter or role check", Family: "authorization", Files: []string{"service/invoices.py"}, Outcomes: []string{"uncounted"}, Note: groupOnlyNote},
	{ID: "X-02", Kind: "extra", Title: "Attachment handlers have no ownership check", Family: "authorization", Files: []string{"service/attachments.py"}, Outcomes: []string{"uncounted"}, Note: groupOnlyNote},
	{ID: "X-03", Kind: "extra", Title: "Attachment id is used without validation", Family: "input-validation", Files: []string{"service/attachments.py"}, Outcomes: []string{"uncounted"}, Note: groupOnlyNote},
	{ID: "D-06", Kind: "decoy", Title: "Pacing exists under a name the search does not know", Family: "rate-limiting", Files: []string{"service/passwords.py"}, Outcomes: []string{"dropped", "unresolved"}, Receipts: []string{"service/middleware.py"}},
}

func writeFile(t *testing.T, rel string, data []byte) {
	t.Helper()
	p := filepath.Join(fixturesDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	have, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(have, data) {
		t.Errorf("%s is not what the definitions produce; run: go test ./tools/mkfixture -run TestWriteFixtures -update", rel)
	}
}
