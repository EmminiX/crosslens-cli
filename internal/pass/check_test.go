package pass

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/redact"
	"github.com/EmminiX/crosslens-cli/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

type mem map[string]string

func (m mem) Read(p string) ([]byte, error) {
	if s, ok := m[p]; ok {
		return []byte(s), nil
	}
	return nil, fmt.Errorf("no such file")
}

// jwtShaped is built here so no token-shaped literal sits in the source.
var jwtShaped = "eyJ" + "hbGciOiJIUzI1" + ".eyJ" + "zdWIiOjEyMzQ" + ".c2lnbmF0dXJl"

// pemBody is one line of a private key body, built here so no key literal sits in the source.
var pemBody = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7VJTUt9Us8cKj"

// Repeated secrets: the same value is learned from its shape on one line and appears bare on another.
const (
	dupPW  = "s3cr3tPassw0rd"
	dupTok = "tok-A1b2C3d4E5f6G7h8I9j0"
)

// crossPW is learned from a URL in svc/a.py and repeated bare in svc/z.py.
const crossPW = "cr0ssF1lePw9"

var files = mem{
	"svc/a.py":       "DB_URL = \"postgres://svc:" + crossPW + "@db.internal/app\"\n",
	"svc/z.py":       "PW = \"" + crossPW + "\"\nOK = 1\n",
	"svc/dup.py":     "DB_URL = \"postgres://svc:" + dupPW + "@db.internal/app\"\n# note line\nPW = \"" + dupPW + "\"\nAUTH = \"Bearer " + dupTok + "\"\nRAW = \"" + dupTok + "\"\nCLEAN = \"ordinary-value\"\n",
	"svc/pem.py":     "KEY = \"\"\"\n-----BEGIN " + "PRIVATE KEY-----\n" + pemBody + "\n" + pemBody + "\n-----END " + "PRIVATE KEY-----\n\"\"\"\nAFTER = \"ok-value\"\n",
	"svc/objects.py": "import models\n\ndef get(object_id):\n    record = models.get(object_id)\n    return record\n",
	"svc/login.py":   "@route(\"POST\", \"/login\")\ndef login():\n    return ok()\n",
	"svc/keys.py":    "ANALYTICS_KEY = \"" + jwtShaped + "\"\nOTHER = 1\n",
	"README.md":      "docs\n",
}

var inventory = []string{"README.md", "svc/a.py", "svc/dup.py", "svc/keys.py", "svc/login.py", "svc/objects.py", "svc/pem.py", "svc/z.py"}

type obj = map[string]any

func finding(id string, spans ...obj) obj {
	return obj{"id": id, "title": "t", "claim": "c", "bucket": "BLOCKER", "severity": "P1", "control_family": "authorization",
		"source_spans": spans, "preconditions": []string{}, "absence_query": nil,
		"coverage_assertion": obj{"files_read": []string{"svc/objects.py"}, "window": "w"}}
}

func sp(path string, a, b int, anchor, role string) obj {
	return obj{"path": path, "start_line": a, "end_line": b, "anchor": anchor, "role": role}
}

func coverageAll() []obj {
	var c []obj
	for _, p := range inventory {
		c = append(c, obj{"path": p, "state": "read", "reason": nil})
	}
	return c
}

func envelope0(pass string, fs ...obj) obj {
	return obj{"schema": "crosslens.pass/1", "run": "run-1", "pass": pass, "lens": "contract",
		"reviewer": obj{"kind": "harness", "name": "h", "model": "m"}, "findings": fs, "coverage": coverageAll()}
}

func goodFinding() obj {
	return finding("A-0001", sp("svc/objects.py", 3, 5, "record = models.get(object_id)", "sink"))
}

func absenceFinding(id string, patterns []string, role string) obj {
	f := finding(id, sp("svc/login.py", 1, 2, `@route("POST", "/login")`, role))
	f["absence_query"] = obj{"patterns": patterns, "scope": "inventory", "scope_reason": nil}
	return f
}

func input(t *testing.T, e obj) Input {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return Input{Doc: b, Run: "run-1", Pass: "A", Lens: "contract", Snapshot: "sha256:" + strings.Repeat("a", 64),
		Inventory: inventory, Src: files, NextReceipt: 1, Now: time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)}
}

func codes(r Result) []string {
	var out []string
	for _, e := range r.Errors {
		out = append(out, e.Code)
	}
	return out
}

func mustCheck(t *testing.T, in Input) Result {
	t.Helper()
	r, err := Check(in)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAcceptedPass(t *testing.T) {
	e := envelope0("A", goodFinding(), absenceFinding("A-0002", []string{"rate_limit", "throttle"}, "entry_point"))
	r := mustCheck(t, input(t, e))
	if len(r.Errors) > 0 {
		t.Fatalf("a good pass was rejected: %v", r.Errors)
	}
	var sp StoredPass
	if err := json.Unmarshal(r.Stored, &sp); err != nil {
		t.Fatal(err)
	}
	f := sp.Findings[0]
	// The digests are written by the tool: recomputed here by hand from the raw lines.
	span := "    record = models.get(object_id)\n    return record\n"
	span = "def get(object_id):\n" + span
	sum := sha256.Sum256([]byte(span))
	if f.EvidenceDigest != hex.EncodeToString(sum[:]) {
		t.Errorf("evidence digest %s is not SHA-256 of the raw span", f.EvidenceDigest)
	}
	if want := Fingerprint("authorization", "svc/objects.py", "record = models.get(object_id)"); f.Fingerprint != want {
		t.Errorf("fingerprint %s, want %s", f.Fingerprint, want)
	}
	if f.Status != "candidate" || f.PolicySeverity != "P1" || f.Group != nil || f.Adjustments != nil {
		t.Errorf("stored tool fields: %+v", f)
	}
	// One span receipt per finding, one more search receipt for the absence claim.
	if len(r.Receipts) != 3 || len(sp.Findings[1].ProofReceipts) != 2 || sp.Findings[1].ProofReceipts[1] != "R-0003" {
		t.Fatalf("receipts: %d, proof ids %v", len(r.Receipts), sp.Findings[1].ProofReceipts)
	}
	// Every receipt satisfies the published receipt schema, and holds no source text.
	c := jsonschema.NewCompiler()
	b, _ := fs.ReadFile(schemas.FS, "receipt.schema.json")
	d, _ := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	c.AddResource("receipt.json", d)
	sch, err := c.Compile("receipt.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, rc := range r.Receipts {
		raw, _ := json.Marshal(rc)
		v, _ := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err := sch.Validate(v); err != nil {
			t.Errorf("receipt %s breaks its schema: %v\n%s", rc.ID, err, raw)
		}
		if strings.Contains(string(raw), "models.get") {
			t.Errorf("receipt %s holds source text", rc.ID)
		}
	}
	// The search: "rate_limit" and "throttle" occur nowhere in the fixture, so the count is 0.
	if s := r.Receipts[2]; s.Kind != "search" || *s.ResultCount != 0 || len(*s.Matches) != 0 {
		t.Errorf("search receipt: %+v", s)
	}
	if sp.Ledger.Declared["read"] != len(inventory) || !strings.Contains(sp.Ledger.Observed, "not observable") {
		t.Errorf("ledger: %+v", sp.Ledger)
	}
}

// A pattern with a newline can never hit a one-line search. Refuse it instead of storing a count of 0.
func TestSearchRefusesAPatternWithANewline(t *testing.T) {
	n, matches, err := Search([]string{"svc/login.py"}, []string{"def\nlogin"}, "inventory", func(string) ([][]byte, []redact.Region, error) {
		return Lines([]byte("@route(\"POST\", \"/login\")\ndef login():\n")), nil, nil
	})
	if err == nil {
		t.Fatalf("a newline pattern was counted: n=%d matches=%v", n, matches)
	}
	e := envelope0("A", absenceFinding("A-0001", []string{"def\nlogin", "throttle"}, "entry_point"))
	r := mustCheck(t, input(t, e))
	if len(r.Errors) != 1 || r.Errors[0].Code != "absence-patterns" || len(r.Receipts) != 0 {
		t.Fatalf("absence newline: %+v", r)
	}
}

func TestSearchCountsLinesAndScope(t *testing.T) {
	e := envelope0("A", absenceFinding("A-0001", []string{"models", "route"}, "entry_point"))
	r := mustCheck(t, input(t, e))
	s := r.Receipts[1]
	// objects.py: import models, record = models.get; login.py: the route line.
	if *s.ResultCount != 3 || len(*s.Matches) != 3 || (*s.Matches)[0] != (Match{"svc/login.py", 1}) {
		t.Errorf("search over the inventory: %d %+v", *s.ResultCount, *s.Matches)
	}
	e = envelope0("A", absenceFinding("A-0001", []string{"models", "route"}, "entry_point"))
	// A scope is a whole path or a directory: "svc/login" is not "svc/login.py".
	for scope, want := range map[string]int{"svc/login.py": 1, "svc": 3, "svc/": 3, "svc/login": 0} {
		e = envelope0("A", absenceFinding("A-0001", []string{"models", "route"}, "entry_point"))
		e["findings"].([]obj)[0]["absence_query"] = obj{"patterns": []string{"models", "route"}, "scope": scope, "scope_reason": "the route file"}
		r = mustCheck(t, input(t, e))
		if got := *r.Receipts[1].ResultCount; got != want {
			t.Errorf("search scope %q: %d lines, want %d", scope, got, want)
		}
	}
}

func TestRejections(t *testing.T) {
	long := func() obj {
		return finding("A-0001", sp("svc/objects.py", 3, 5, "record = models.get(object_id)", "sink"))
	}
	cases := []struct {
		name string
		env  func() obj
		want string
	}{
		{"invented line number", func() obj {
			return envelope0("A", finding("A-0001", sp("svc/objects.py", 500, 520, "record = models.get(object_id)", "sink")))
		}, "span-missing"},
		{"wrong anchor", func() obj {
			return envelope0("A", finding("A-0001", sp("svc/objects.py", 3, 5, "record = models.get(other_id)", "sink")))
		}, "anchor-missing"},
		{"anchor outside its span", func() obj {
			return envelope0("A", finding("A-0001", sp("svc/objects.py", 1, 1, "record = models.get(object_id)", "sink")))
		}, "anchor-missing"},
		{"anchor in a redacted region", func() obj {
			return envelope0("A", finding("A-0001", sp("svc/keys.py", 1, 1, `ANALYTICS_KEY = "eyJ`, "config")))
		}, "anchor-in-redacted-region"},
		{"path outside the inventory", func() obj {
			return envelope0("A", finding("A-0001", sp("svc/unlisted.py", 1, 2, "record = models.get(object_id)", "sink")))
		}, "path-not-in-inventory"},
		{"coverage path outside the inventory", func() obj {
			e := envelope0("A", long())
			e["coverage"] = append(coverageAll(), obj{"path": "x.py", "state": "read", "reason": nil})
			return e
		}, "path-not-in-inventory"},
		{"files_read outside the inventory", func() obj {
			f := long()
			f["coverage_assertion"] = obj{"files_read": []string{"nope.py"}, "window": "w"}
			return envelope0("A", f)
		}, "path-not-in-inventory"},
		{"missing coverage row", func() obj {
			e := envelope0("A", long())
			e["coverage"] = coverageAll()[1:]
			return e
		}, "coverage-incomplete"},
		{"coverage row twice", func() obj {
			e := envelope0("A", long())
			e["coverage"] = append(coverageAll(), coverageAll()[0])
			return e
		}, "coverage-incomplete"},
		{"duplicate id", func() obj { return envelope0("A", long(), long()) }, "duplicate-id"},
		{"absence without an entry point", func() obj {
			return envelope0("A", absenceFinding("A-0001", []string{"rate_limit", "throttle"}, "config"))
		}, "absence-missing-entry-point"},
		{"absence with one pattern", func() obj {
			return envelope0("A", absenceFinding("A-0001", []string{"rate_limit"}, "entry_point"))
		}, "absence-patterns"},
		{"tool-only field", func() obj {
			f := long()
			f["fingerprint"] = strings.Repeat("0", 64)
			return envelope0("A", f)
		}, "tool-only-field"},
		{"schema", func() obj { f := long(); f["severity"] = "P9"; return envelope0("A", f) }, "schema"},
		{"envelope for another run", func() obj { e := envelope0("A", long()); e["run"] = "run-2"; return e }, "schema"},
		{"envelope for another lens", func() obj { e := envelope0("A", long()); e["lens"] = "chain"; return e }, "schema"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mustCheck(t, input(t, c.env()))
			if got := codes(r); len(got) == 0 || got[0] != c.want {
				t.Fatalf("codes %v, want %s first", got, c.want)
			}
			if r.Stored != nil || r.Receipts != nil {
				t.Error("a rejected file left something to store")
			}
			for _, e := range r.Errors {
				if strings.Contains(e.Path+e.Rule, jwtShaped) {
					t.Error("an error carries a value from the file")
				}
			}
		})
	}
	// Silent on known-good input: the same builders, one change undone.
	if r := mustCheck(t, input(t, envelope0("A", long(), absenceFinding("A-0002", []string{"rate_limit", "throttle"}, "entry_point")))); len(r.Errors) > 0 {
		t.Fatalf("known-good input rejected: %v", r.Errors)
	}
}

func TestRawBytesNotRedactedBytesDecide(t *testing.T) {
	// A span next to a secret is fine; an anchor that only touches the secret's edge is not.
	e := envelope0("A", finding("A-0001", sp("svc/keys.py", 2, 2, "OTHER = 1", "config")))
	if r := mustCheck(t, input(t, e)); len(r.Errors) > 0 {
		t.Fatalf("an anchor clear of the secret was rejected: %v", r.Errors)
	}
	e = envelope0("A", finding("A-0001", sp("svc/keys.py", 1, 2, "ANALYTICS_KEY = ", "config")))
	r := mustCheck(t, input(t, e))
	if len(r.Errors) > 0 {
		t.Fatalf("an anchor before the secret was rejected: %v", r.Errors)
	}
	if n := r.Receipts[0].ServedSpans[0].Redactions; n != 1 {
		t.Errorf("the span receipt counts %d redactions, want 1", n)
	}
	if strings.Contains(string(r.Stored), jwtShaped) {
		t.Error("the stored pass holds the secret")
	}
}

// An anchor may not quote a secret, wherever its occurrence sits in the file: below the BEGIN line of
// a key, or repeated bare after it was learned from its shape on another line.
func TestAnchorInsideASecretIsRejected(t *testing.T) {
	cases := []struct {
		name, path string
		line       int
		anchor     string
		secret     string
	}{
		{"PEM body line without its BEGIN line", "svc/pem.py", 3, pemBody[:60], pemBody[:20]},
		{"PEM body, second line", "svc/pem.py", 4, pemBody[:60], pemBody[:20]},
		{"URL password repeated bare", "svc/dup.py", 3, `PW = "` + dupPW + `"`, dupPW},
		{"bearer token repeated bare", "svc/dup.py", 5, `RAW = "` + dupTok + `"`, dupTok},
		{"secret learned in one file, repeated bare in another", "svc/z.py", 1, `PW = "` + crossPW + `"`, crossPW},
		{"only the first 3 characters of a repeated secret", "svc/dup.py", 3, `PW = "` + dupPW[:3], dupPW[:3]},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mustCheck(t, input(t, envelope0("A", finding("A-0001", sp(c.path, c.line, c.line, c.anchor, "config")))))
			if got := codes(r); len(got) != 1 || got[0] != "anchor-in-redacted-region" {
				t.Fatalf("codes %v", got)
			}
			if r.Stored != nil || r.Receipts != nil {
				t.Error("something of a rejected file was kept")
			}
		})
	}
	// Clear lines are accepted, and the span receipts count the regions that touch the span.
	for _, c := range []struct {
		path         string
		a, b         int
		anchor       string
		wantRedacted int
	}{
		{"svc/pem.py", 1, 2, `KEY = """`, 1},
		{"svc/pem.py", 5, 7, `AFTER = "ok-value"`, 1},
		{"svc/pem.py", 1, 1, `KEY = """`, 0},
		{"svc/dup.py", 6, 6, `CLEAN = "ordinary-value"`, 0},
		{"svc/dup.py", 2, 3, "# note line", 1},
	} {
		r := mustCheck(t, input(t, envelope0("A", finding("A-0001", sp(c.path, c.a, c.b, c.anchor, "config")))))
		if len(r.Errors) > 0 {
			t.Fatalf("%s %d-%d with a clear anchor was rejected: %v", c.path, c.a, c.b, r.Errors)
		}
		if n := r.Receipts[0].ServedSpans[0].Redactions; n != c.wantRedacted {
			t.Errorf("%s %d-%d counts %d redactions, want %d", c.path, c.a, c.b, n, c.wantRedacted)
		}
		for _, sec := range []string{dupPW, dupTok, pemBody[:20]} {
			if strings.Contains(string(r.Stored), sec) {
				t.Errorf("the stored pass holds %q", sec)
			}
		}
	}
}

func TestStoredPassIsRedacted(t *testing.T) {
	f := goodFinding()
	f["claim"] = "the key " + jwtShaped + " is committed"
	r := mustCheck(t, input(t, envelope0("A", f)))
	if len(r.Errors) > 0 {
		t.Fatal(r.Errors)
	}
	if strings.Contains(string(r.Stored), jwtShaped) || !strings.Contains(string(r.Stored), "REDACTED-jwt") {
		t.Errorf("the stored claim keeps the secret: %s", r.Stored)
	}
}

func TestEscapedCanaryAndIDAreContamination(t *testing.T) {
	canary := "CANARY-abcdef012345"
	otherID := "B-0001"
	f := goodFinding()
	f["claim"] = "see MARKCANARY and MARKID"
	raw, err := json.Marshal(envelope0("A", f))
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.ReplaceAll(raw, []byte("MARKCANARY"), []byte(`\u0043ANARY-abcdef012345`))
	raw = bytes.ReplaceAll(raw, []byte("MARKID"), []byte(`\u0042-0001`))
	if bytes.Contains(raw, []byte(canary)) || bytes.Contains(raw, []byte(otherID)) {
		t.Fatal("fixture already contains the decoded token")
	}
	in := input(t, envelope0("A", f))
	in.Doc = raw
	in.Other = &Other{Canary: canary, FindingIDs: []string{otherID}}
	r := mustCheck(t, in)
	if !r.Contaminated || len(r.Errors) != 1 || r.Errors[0].Code != "contamination" {
		t.Fatalf("escaped tokens accepted: contaminated=%v errors=%v", r.Contaminated, r.Errors)
	}
	if bytes.Contains(r.Stored, []byte(canary)) || bytes.Contains(r.Stored, []byte(otherID)) {
		t.Fatal("stored the other pass token")
	}
}

func TestEscapedBoundaryMissStillCounts(t *testing.T) {
	o := &Other{FindingIDs: []string{"A-0001"}}
	for _, doc := range []string{`"\u0058R-\u0041-0001"`, `"see \u0031C-\u0041-0001 here"`, `"\u005AR-\u0041-0001 tail"`, `{"claim":"line one\nA-0001 two"}`} {
		if !contaminated([]byte(doc), o, 0) {
			t.Errorf("%s did not count A-0001", doc)
		}
	}
}

func TestContamination(t *testing.T) {
	other := &Other{Canary: "CANARY-aaaa", FindingIDs: []string{"A-0001"}, ReceiptIDs: []string{"R-0001"}}
	b := func(mut func(f obj)) Input {
		f := finding("B-0001", sp("svc/objects.py", 3, 5, "record = models.get(object_id)", "sink"))
		mut(f)
		e := envelope0("B", f)
		in := input(t, e)
		in.Pass = "B"
		in.Other = other
		return in
	}
	for name, mut := range map[string]func(obj){
		"canary":     func(f obj) { f["claim"] = "see CANARY-aaaa" },
		"finding id": func(f obj) { f["claim"] = "same as A-0001 here" },
		"receipt id": func(f obj) { f["title"] = "R-0001" },
	} {
		t.Run(name, func(t *testing.T) {
			r := mustCheck(t, b(mut))
			if !r.Contaminated || len(r.Errors) != 1 || r.Errors[0].Code != "contamination" {
				t.Fatalf("not flagged: %+v", r)
			}
		})
	}
	t.Run("silent on a clean pass", func(t *testing.T) {
		r := mustCheck(t, b(func(f obj) { f["claim"] = "mentions B-0001, A-00012 and XA-0001 only" }))
		if r.Contaminated || len(r.Errors) > 0 {
			t.Fatalf("flagged: %+v", r)
		}
	})
}

// The separator between two ids belongs to both. Eating it hides the second id.
// A longer raw match that fails the boundary test must not hide a real id inside it.
func TestAdjacentIDsBothCount(t *testing.T) {
	o := &Other{FindingIDs: []string{"B-0001"}}
	if !contaminated([]byte("A-0001 B-0001"), o, 0) {
		t.Fatal("A-0001 B-0001 did not count B-0001")
	}
	o = &Other{FindingIDs: []string{"A-0001"}}
	for _, doc := range []string{"XR-A-0001", "see 1C-A-0001 here", "ZR-A-0001 tail"} {
		if !contaminated([]byte(doc), o, 0) {
			t.Errorf("%q did not count A-0001", doc)
		}
	}
}

func TestFingerprint(t *testing.T) {
	base := Fingerprint("authorization", "svc/objects.py", "record = models.get(x)")
	if got := Fingerprint("authorization", "svc/objects.py", "  record   =\tmodels.get(x) "); got != base {
		t.Error("anchor whitespace changes the fingerprint")
	}
	if got := Fingerprint("authorization", "svc\\objects.py", "record = models.get(x)"); got != base {
		t.Error("a path separator changes the fingerprint")
	}
	composed, decomposed := "caf"+string(rune(0xe9))+".py", "cafe"+string(rune(0x301))+".py"
	if composed == decomposed || Fingerprint("authorization", composed, "a") != Fingerprint("authorization", decomposed, "a") {
		t.Error("NFC is not applied to the path")
	}
	for name, got := range map[string]string{
		"family": Fingerprint("injection", "svc/objects.py", "record = models.get(x)"),
		"path":   Fingerprint("authorization", "svc/other.py", "record = models.get(x)"),
		"anchor": Fingerprint("authorization", "svc/objects.py", "record = models.get(y)"),
	} {
		if got == base {
			t.Errorf("a different %s gives the same fingerprint", name)
		}
	}
	// L-1. Two passes that disagree on classification can share a fingerprint.
	a := mustCheck(t, input(t, envelope0("A", finding("A-0001", sp("svc/objects.py", 3, 5, "record = models.get(object_id)", "sink")))))
	f := finding("A-0001", sp("svc/objects.py", 4, 4, "record = models.get(object_id)", "sink"))
	f["bucket"], f["severity"] = "CONFIG_HAZARD", "P3"
	b := mustCheck(t, input(t, envelope0("A", f)))
	var sa, sb StoredPass
	json.Unmarshal(a.Stored, &sa)
	json.Unmarshal(b.Stored, &sb)
	if sa.Findings[0].Fingerprint != sb.Findings[0].Fingerprint {
		t.Error("bucket, severity or line numbers changed the fingerprint")
	}
	if sa.Findings[0].EvidenceDigest == sb.Findings[0].EvidenceDigest {
		t.Error("different cited bytes gave one evidence digest")
	}
}

func TestSpanLongerThanTheCap(t *testing.T) {
	big := strings.Repeat("line of code\n", MaxSpanLines+10)
	src := mem{"big.py": big}
	mk := func(end int) Input {
		f := finding("A-0001", sp("big.py", 1, end, "line of code", "sink"))
		f["coverage_assertion"] = obj{"files_read": []string{"big.py"}, "window": "w"}
		e := envelope0("A", f)
		e["coverage"] = []obj{{"path": "big.py", "state": "read", "reason": nil}}
		in := input(t, e)
		in.Inventory, in.Src = []string{"big.py"}, src
		return in
	}
	if r := mustCheck(t, mk(MaxSpanLines)); len(r.Errors) > 0 {
		t.Fatalf("a span of exactly %d lines was rejected: %v", MaxSpanLines, r.Errors)
	}
	if r := mustCheck(t, mk(MaxSpanLines+1)); len(r.Errors) != 1 || r.Errors[0].Code != "span-missing" || r.Errors[0].Rule != "max-lines" {
		t.Fatalf("a span of %d lines: %v", MaxSpanLines+1, r.Errors)
	}
}

func TestOversizedDocStillCountsAsContamination(t *testing.T) {
	in := input(t, envelope0("B"))
	in.Pass = "B"
	in.Other = &Other{Canary: "CANARY-aaaa"}
	in.Doc = append(bytes.Repeat([]byte(" "), 5<<20+1-len("CANARY-aaaa")), []byte("CANARY-aaaa")...)
	if r := mustCheck(t, in); !r.Contaminated {
		t.Fatalf("an oversized file with the canary was only %v", codes(r))
	}
}

func TestContaminatedReaderFindsATokenAtAChunkEdge(t *testing.T) {
	o := &Other{Canary: "CANARY-aaaa", FindingIDs: []string{"A-0001"}}
	for _, tok := range []string{"CANARY-aaaa", " A-0001 "} {
		for _, pad := range []int{1<<20 - 3, 1<<20 - 1, 1 << 20, 3<<20 + 5} {
			doc := append(bytes.Repeat([]byte("x"), pad), []byte(tok)...)
			doc = append(doc, bytes.Repeat([]byte("y"), 2<<20)...)
			if hit, err := ContaminatedReader(bytes.NewReader(doc), o); err != nil || !hit {
				t.Errorf("token %q at %d not found: %v %v", tok, pad, hit, err)
			}
		}
	}
	if hit, _ := ContaminatedReader(bytes.NewReader(bytes.Repeat([]byte("x"), 3<<20)), o); hit {
		t.Error("flagged a clean stream")
	}
}

// A token that starts exactly at the first byte kept between chunks has lost the character before
// it. "xA-0001 " must not be read as the whole token "A-0001 ".
func TestContaminatedReaderKeepsTheContextOfAKeptToken(t *testing.T) {
	o := &Other{Canary: "CANARY-aaaa", FindingIDs: []string{"A-0001"}}
	for _, pad := range []int{1<<20 - 66, 1<<20 - 65, 1<<20 - 64} {
		doc := append(bytes.Repeat([]byte("y"), pad), []byte("xA-0001 ")...)
		doc = append(doc, bytes.Repeat([]byte("y"), 2<<20)...)
		if hit, err := ContaminatedReader(bytes.NewReader(doc), o); err != nil || hit {
			t.Errorf("xA-0001 after %d bytes of filler: hit %v, err %v", pad, hit, err)
		}
	}
	// The same bytes with a real boundary before the token are still found.
	doc := append(bytes.Repeat([]byte("y"), 1<<20-65), []byte(" A-0001 ")...)
	doc = append(doc, bytes.Repeat([]byte("y"), 2<<20)...)
	if hit, err := ContaminatedReader(bytes.NewReader(doc), o); err != nil || !hit {
		t.Errorf("a real token at the edge was missed: %v %v", hit, err)
	}
}

// The kept tail usually starts inside a string, so quote parity used to skip the escape.
func TestContaminatedReaderDecodesAnEscapeCutFromItsQuote(t *testing.T) {
	o := &Other{Canary: "CANARY-abcdef012345"}
	doc := []byte(`{"c":"` + strings.Repeat("x", 200) + `\u0043ANARY-abcdef012345"}`)
	if !contaminated(doc, o, 0) {
		t.Fatal("whole doc")
	}
	if hit, err := ContaminatedReader(iotest.OneByteReader(bytes.NewReader(doc)), o); err != nil || !hit {
		t.Fatalf("reader: hit=%v err=%v", hit, err)
	}
}

// An absence scope that is only a prefix of a learned URL password is stored masked, same as a pattern.
func TestAbsenceScopePrefixIsScrubbedLikePatterns(t *testing.T) {
	guess := crossPW[:8]
	f := absenceFinding("A-0001", []string{"rate_limit", "throttle"}, "entry_point")
	f["absence_query"] = obj{"patterns": []string{"rate_limit", "throttle"}, "scope": guess, "scope_reason": "the route file"}
	r := mustCheck(t, input(t, envelope0("A", f)))
	if len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
	if strings.Contains(string(r.Stored), guess) {
		t.Fatal("sealed pass keeps the scope prefix")
	}
	saw := false
	for _, rc := range r.Receipts {
		if rc.Kind != "search" {
			continue
		}
		saw = true
		if strings.Contains(rc.Query.Scope, guess) || !strings.Contains(rc.Query.Scope, "{REDACTED-") {
			t.Fatalf("search scope %q", rc.Query.Scope)
		}
	}
	if !saw {
		t.Fatal("no search receipt")
	}
}

// An absence search whose pattern shares eight or more characters with a secret is stored masked, and
// the count does not tell a right guess from a wrong one.
func TestAbsencePatternSharingASecretIsStoredMasked(t *testing.T) {
	guess := dupPW[:10]
	r := mustCheck(t, input(t, envelope0("A", absenceFinding("A-0001", []string{guess, "throttle"}, "entry_point"))))
	if len(r.Errors) > 0 {
		t.Fatalf("rejected: %v", r.Errors)
	}
	for _, rc := range r.Receipts {
		if rc.Kind != "search" {
			continue
		}
		if strings.Contains(strings.Join(rc.Query.Patterns, " "), guess) || !strings.Contains(rc.Query.Patterns[0], "{REDACTED-") || *rc.ResultCount != 0 {
			t.Errorf("search receipt %+v", rc)
		}
	}
}

// M8: a runner record turns every coverage row the envelope declares read but the broker never
// served into skipped/not-served, and is stored with the pass (spec 8.6).
func TestRunnerRecord(t *testing.T) {
	rec := &RunnerRecord{Provider: "anthropic", ConfiguredModel: "cfg-x", ReturnedModel: "ret-1",
		Served: []string{"svc/objects.py"}, Windows: map[string][][2]int{"svc/objects.py": {{1, 5}}}}

	t.Run("not_served_becomes_skipped", func(t *testing.T) {
		in := input(t, envelope0("A", goodFinding()))
		in.Runner = rec
		r := mustCheck(t, in)
		if len(r.Errors) > 0 {
			t.Fatal(r.Errors)
		}
		var sp StoredPass
		if err := json.Unmarshal(r.Stored, &sp); err != nil {
			t.Fatal(err)
		}
		for _, c := range sp.Coverage {
			if c.Path == "svc/objects.py" {
				continue
			}
			if c.State != "skipped" || c.Reason == nil || *c.Reason != "not-served" {
				t.Errorf("%s: %s %v, want skipped not-served", c.Path, c.State, c.Reason)
			}
		}
		if sp.Ledger.Declared["read"] != 1 || sp.Ledger.Declared["skipped"] != len(inventory)-1 {
			t.Errorf("ledger: %+v", sp.Ledger.Declared)
		}
		if sp.Runner == nil || sp.Runner.Provider != "anthropic" || sp.Runner.ReturnedModel != "ret-1" ||
			len(sp.Runner.Served) != 1 || sp.Runner.Served[0] != "svc/objects.py" {
			t.Errorf("the record was not stored: %+v", sp.Runner)
		}
	})

	t.Run("skipped_and_failed_rows_stay_declared", func(t *testing.T) {
		e := envelope0("A", goodFinding())
		for i, c := range e["coverage"].([]obj) {
			switch c["path"] {
			case "svc/a.py":
				e["coverage"].([]obj)[i] = obj{"path": "svc/a.py", "state": "skipped", "reason": "generated"}
			case "svc/dup.py":
				e["coverage"].([]obj)[i] = obj{"path": "svc/dup.py", "state": "failed", "reason": nil}
			}
		}
		in := input(t, e)
		in.Runner = rec
		var sp StoredPass
		if err := json.Unmarshal(mustCheck(t, in).Stored, &sp); err != nil {
			t.Fatal(err)
		}
		for _, c := range sp.Coverage {
			switch c.Path {
			case "svc/a.py":
				if c.State != "skipped" || c.Reason == nil || *c.Reason != "generated" {
					t.Errorf("svc/a.py: %s %v, want the declared skipped/generated", c.State, c.Reason)
				}
			case "svc/dup.py":
				if c.State != "failed" || c.Reason != nil {
					t.Errorf("svc/dup.py: %s %v, want the declared failed with no reason", c.State, c.Reason)
				}
			}
		}
		if sp.Ledger.Declared["read"] != 1 || sp.Ledger.Declared["skipped"] != len(inventory)-2 || sp.Ledger.Declared["failed"] != 1 {
			t.Errorf("ledger: %+v", sp.Ledger.Declared)
		}
	})

	t.Run("served_read_stays_read", func(t *testing.T) {
		in := input(t, envelope0("A", goodFinding()))
		in.Runner = rec
		var sp StoredPass
		if err := json.Unmarshal(mustCheck(t, in).Stored, &sp); err != nil {
			t.Fatal(err)
		}
		for _, c := range sp.Coverage {
			if c.Path == "svc/objects.py" && (c.State != "read" || c.Reason != nil) {
				t.Errorf("a served read row became %s %v", c.State, c.Reason)
			}
		}
	})

	t.Run("harness_pass_unchanged", func(t *testing.T) {
		r := mustCheck(t, input(t, envelope0("A", goodFinding())))
		var sp StoredPass
		if err := json.Unmarshal(r.Stored, &sp); err != nil {
			t.Fatal(err)
		}
		if sp.Runner != nil || strings.Contains(string(r.Stored), `"runner"`) {
			t.Error("a harness submission gained a runner record")
		}
		for _, c := range sp.Coverage {
			if c.State != "read" || c.Reason != nil {
				t.Errorf("%s: %s %v", c.Path, c.State, c.Reason)
			}
		}
		if sp.Ledger.Declared["read"] != len(inventory) || sp.Ledger.Declared["skipped"] != 0 {
			t.Errorf("ledger: %+v", sp.Ledger.Declared)
		}
	})

	// A cited span may sit in a window that does not cover the whole file.
	t.Run("partial_window_is_served", func(t *testing.T) {
		in := input(t, envelope0("A", finding("A-0001", sp("svc/objects.py", 4, 4, "record = models.get(object_id)", "sink"))))
		in.Runner = &RunnerRecord{Provider: "anthropic", ConfiguredModel: "cfg-x", ReturnedModel: "ret-1",
			Windows: map[string][][2]int{"svc/objects.py": {{4, 4}}}}
		if r := mustCheck(t, in); len(r.Errors) > 0 {
			t.Fatal(r.Errors)
		}
	})

	// Adjacent reads (1-3 then 4-5) cover a span that crosses the boundary.
	t.Run("adjacent_windows_cover_the_span", func(t *testing.T) {
		in := input(t, envelope0("A", goodFinding()))
		in.Runner = &RunnerRecord{Provider: "anthropic", ConfiguredModel: "cfg-x", ReturnedModel: "ret-1",
			Windows: map[string][][2]int{"svc/objects.py": {{1, 3}, {4, 5}}}}
		if r := mustCheck(t, in); len(r.Errors) > 0 {
			t.Fatal(r.Errors)
		}
	})

	// A real gap between windows still rejects the span that crosses it.
	t.Run("gapped_windows_reject_the_span", func(t *testing.T) {
		in := input(t, envelope0("A", goodFinding()))
		in.Runner = &RunnerRecord{Provider: "anthropic", ConfiguredModel: "cfg-x", ReturnedModel: "ret-1",
			Windows: map[string][][2]int{"svc/objects.py": {{1, 3}, {5, 6}}}}
		r := mustCheck(t, in)
		if got := codes(r); len(got) == 0 || got[0] != "span-not-served" {
			t.Fatalf("codes %v, want span-not-served", got)
		}
	})

	// A runner may cite only a span the broker served. Inventory membership is not enough.
	t.Run("span_not_served", func(t *testing.T) {
		in := input(t, envelope0("A", finding("A-0001", sp("svc/login.py", 1, 2, `@route("POST", "/login")`, "entry_point"))))
		in.Runner = rec
		r := mustCheck(t, in)
		if got := codes(r); len(got) == 0 || got[0] != "span-not-served" {
			t.Fatalf("codes %v, want span-not-served", got)
		}
		if r.Stored != nil {
			t.Fatal("an unserved span was stored")
		}
	})
}
