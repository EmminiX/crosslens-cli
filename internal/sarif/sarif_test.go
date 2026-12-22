package sarif

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/redact"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

var schemaFile = filepath.Join("..", "..", "third_party", "schemas", "sarif-schema-2.1.0.json")

// validate checks doc against the vendored SARIF 2.1.0 schema, formats included.
func validate(t testing.TB, doc []byte) error {
	t.Helper()
	raw, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	sch, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	const url = "https://example.test/sarif-schema-2.1.0.json"
	if err := c.AddResource(url, sch); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(url)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	return s.Validate(inst)
}

func str(s string) *string { return &s }
func num(n int) *int       { return &n }

func fp(c byte) string { return strings.Repeat(string(c), 64) }

func span(path string, a, b int, role string) Span {
	return Span{Path: path, StartLine: a, EndLine: b, Role: role}
}

func finding(id, bucket, family, sev, policy, status string, c byte, spans ...Span) Finding {
	return Finding{
		ID: id, Title: "Title of " + id, Claim: "Claim of " + id + ".", Bucket: bucket,
		Severity: sev, ControlFamily: family, SourceSpans: spans, Fingerprint: fp(c),
		PolicySeverity: policy, Status: status,
	}
}

func baseReport(fs ...Finding) Report {
	r := Report{
		Run: "run-0001", RequestedTier: "T2", ReachedTier: "T2",
		TierSentence: "Two passes, declared separate by the operator. Separation was not enforced by crosslens.",
		RunStatus:    "complete", PartialReasons: []string{}, Findings: fs,
	}
	r.Manifest.ToolVersion = "0.1.0"
	r.Scope.Selected = Count{Files: 30, Bytes: 40000}
	return r
}

// fullT2 holds every status and every level.
func fullT2() Report {
	absent := finding("A-0004", "HARDENING", "rate-limiting", "P2", "P2", "confirmed", '4',
		span("api/other.py", 1, 5, "source"), span("api/login.py", 10, 20, "entry_point"))
	absent.AbsenceQuery = &Absence{Patterns: []string{"rate_limit", "throttle"}, Scope: "inventory"}
	absent.ProofReceipts = []string{"R-0001", "R-0002"}
	r := baseReport(
		finding("A-0001", "BLOCKER", "authorization", "P1", "P1", "confirmed", '1', span("api/export.py", 41, 58, "sink")),
		finding("A-0002", "BLOCKER", "logging", "P1", "P1", "confirmed", '2', span("api/reset.py", 7, 7, "sink")),
		finding("B-0003", "CONFIG_HAZARD", "configuration", "P1", "P1", "confirmed", '3', span("api/hooks.py", 3, 9, "config")),
		absent,
		finding("A-0005", "FUTURE_FOOTGUN", "data-exposure", "P3", "P3", "confirmed", '5', span("api/cache.py", 12, 14, "sink")),
		finding("B-0006", "DOC_DRIFT", "documentation", "P2", "P2", "unresolved", '6', span("README.md", 20, 20, "doc")),
		finding("A-0007", "BLOCKER", "concurrency", "P0", "P0", "unadjudicated", '7', span("api/pay.py", 30, 60, "sink")),
		// merged into a P1 target: shown severity P3, policy severity P1
		finding("A-0008", "BLOCKER", "authorization", "P3", "P1", "confirmed", '8', span("api/export.py", 50, 52, "sink")),
		finding("A-0009", "BLOCKER", "input-validation", "P2", "P2", "dropped", '9', span("api/create.py", 1, 4, "sink")),
		finding("B-0010", "BLOCKER", "authorization", "P1", "P1", "merged", 'a', span("api/export.py", 44, 46, "sink")),
		finding("A-0011", "BLOCKER", "authorization", "P1", "P1", "candidate", 'b', span("api/export.py", 1, 2, "sink")),
	)
	r.Receipts = []Receipt{
		{ID: "R-0001", IssuedTo: "A", Finding: "A-0004", Kind: "search", ResultCount: num(0)},
		{ID: "R-0002", IssuedTo: "critique", Finding: "A-0004", Kind: "search", ResultCount: num(7)},
	}
	return r
}

type triple struct{ finding, fingerprint, level string }

func triples(t *testing.T, doc []byte) []triple {
	t.Helper()
	var log struct {
		Runs []struct {
			Results []struct {
				Level               string            `json:"level"`
				PartialFingerprints map[string]string `json:"partialFingerprints"`
				Properties          map[string]any    `json:"properties"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(doc, &log); err != nil {
		t.Fatal(err)
	}
	var out []triple
	for _, res := range log.Runs[0].Results {
		var f string
		for _, v := range res.PartialFingerprints {
			f = v
		}
		out = append(out, triple{res.Properties["finding"].(string), f, res.Level})
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) })
	return out
}

func TestSarifSchema(t *testing.T) {
	t.Run("full_t2", func(t *testing.T) {
		doc, err := Write(fullT2())
		if err != nil {
			t.Fatal(err)
		}
		if err := validate(t, doc); err != nil {
			t.Fatalf("not valid SARIF 2.1.0: %v", err)
		}
		// Computed here from the report, not by the package: one result per confirmed,
		// unadjudicated or unresolved finding, level from policy_severity.
		want := []triple{
			{"A-0001", fp('1'), "error"}, {"A-0002", fp('2'), "error"}, {"B-0003", fp('3'), "error"},
			{"A-0004", fp('4'), "warning"}, {"A-0005", fp('5'), "note"}, {"B-0006", fp('6'), "warning"},
			{"A-0007", fp('7'), "error"}, {"A-0008", fp('8'), "error"},
		}
		sort.Slice(want, func(i, j int) bool { return fmt.Sprint(want[i]) < fmt.Sprint(want[j]) })
		if got := triples(t, doc); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got  %v\nwant %v", got, want)
		}
	})
	schemaCases(t)
}

func TestValidatorIsNotVacuous(t *testing.T) {
	good, err := Write(fullT2())
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(name string, f func(string) string) {
		t.Run(name, func(t *testing.T) {
			bad := f(string(good))
			if bad == string(good) {
				t.Fatal("mutation changed nothing")
			}
			if validate(t, []byte(bad)) == nil {
				t.Fatal("planted violation passed the schema")
			}
		})
	}
	mutate("version", func(s string) string { return strings.Replace(s, `"version": "2.1.0"`, `"version": "2.0.0"`, 1) })
	mutate("level", func(s string) string { return strings.Replace(s, `"level": "error"`, `"level": "fatal"`, 1) })
	mutate("no_message", func(s string) string { return strings.Replace(s, `"message": {`, `"msg": {`, 1) })
}

func schemaCases(t *testing.T) {
	t.Run("repeated_anchor", func(t *testing.T) {
		// one pass, two defects, one file, one family, same anchor text: equal fingerprints
		a := finding("A-0001", "BLOCKER", "injection", "P1", "P1", "confirmed", 'f', span("api/q.py", 10, 12, "sink"))
		b := finding("A-0002", "BLOCKER", "injection", "P1", "P1", "confirmed", 'f', span("api/q.py", 90, 92, "sink"))
		doc, err := Write(baseReport(b, a))
		if err != nil {
			t.Fatal(err)
		}
		if err := validate(t, doc); err != nil {
			t.Fatal(err)
		}
		want := []triple{{"A-0001", fp('f'), "error"}, {"A-0002", fp('f'), "error"}}
		if got := triples(t, doc); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})
	t.Run("no_findings", func(t *testing.T) {
		doc, err := Write(baseReport())
		if err != nil {
			t.Fatal(err)
		}
		if err := validate(t, doc); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(doc), `"results": []`) {
			t.Fatalf("want an explicit empty results array:\n%s", doc)
		}
	})
	t.Run("report_example_from_the_contract", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join("..", "..", "schemas", "examples", "report.valid.json"))
		if err != nil {
			t.Fatal(err)
		}
		var r Report
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		doc, err := Write(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := validate(t, doc); err != nil {
			t.Fatal(err)
		}
		if got := triples(t, doc); len(got) != 1 || got[0].finding != "A-0007" || got[0].level != "error" {
			t.Fatalf("got %v", got)
		}
	})
}

func TestResultRules(t *testing.T) {
	doc, err := Write(fullT2())
	if err != nil {
		t.Fatal(err)
	}
	var l struct {
		Runs []struct {
			Tool struct {
				Driver struct {
					Rules []struct{ ID string } `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string `json:"ruleId"`
				RuleIndex int    `json:"ruleIndex"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct{ URI string }
						Region           struct{ StartLine, EndLine int }
					}
				}
				RelatedLocations []struct {
					PhysicalLocation struct{ ArtifactLocation struct{ URI string } }
				}
				Properties map[string]any
			} `json:"results"`
			Properties map[string]any `json:"properties"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(doc, &l); err != nil {
		t.Fatal(err)
	}
	run := l.Runs[0]
	byID := map[string]int{}
	for i, r := range run.Results {
		byID[r.Properties["finding"].(string)] = i
		if run.Tool.Driver.Rules[r.RuleIndex].ID != r.RuleID {
			t.Errorf("%v: ruleIndex does not point at ruleId", r.Properties["finding"])
		}
	}
	t.Run("rule_id_is_bucket_and_family", func(t *testing.T) {
		if got := run.Results[byID["A-0001"]].RuleID; got != "BLOCKER/authorization" {
			t.Fatal(got)
		}
	})
	t.Run("only_three_statuses_become_results", func(t *testing.T) {
		for _, id := range []string{"A-0009", "B-0010", "A-0011"} {
			if _, ok := byID[id]; ok || strings.Contains(string(doc), id) {
				t.Errorf("%s is dropped, merged or candidate and must not appear", id)
			}
		}
		if len(run.Results) != 8 {
			t.Errorf("got %d results", len(run.Results))
		}
	})
	t.Run("level_comes_from_policy_severity", func(t *testing.T) {
		// A-0008 shows P3 but a P1 sits in its group
		if got := triples(t, doc); !strings.Contains(fmt.Sprint(got), "A-0008 "+fp('8')+" error") {
			t.Fatalf("A-0008 must be error: %v", got)
		}
		if run.Results[byID["A-0008"]].Properties["severity"] != "P3" {
			t.Fatal("the shown severity must stay visible")
		}
	})
	t.Run("absence_attaches_to_entry_point", func(t *testing.T) {
		r := run.Results[byID["A-0004"]]
		if r.Locations[0].PhysicalLocation.ArtifactLocation.URI != "api/login.py" || r.Locations[0].PhysicalLocation.Region.StartLine != 10 {
			t.Fatalf("primary location: %+v", r.Locations)
		}
		if len(r.RelatedLocations) != 1 || r.RelatedLocations[0].PhysicalLocation.ArtifactLocation.URI != "api/other.py" {
			t.Fatalf("related: %+v", r.RelatedLocations)
		}
		a := r.Properties["absence"].(map[string]any)
		if a["label"] != AbsenceLabel || a["scope"] != "inventory" || a["match_count"] != float64(0) {
			t.Fatalf("absence: %v", a) // 0 is the search run at submit, not the 7 of the critique's own
		}
		if fmt.Sprint(a["patterns"]) != "[rate_limit throttle]" {
			t.Fatalf("patterns: %v", a["patterns"])
		}
	})
	t.Run("run_carries_tier_and_scope", func(t *testing.T) {
		p := run.Properties
		if p["reached_tier"] != "T2" || p["run_status"] != "complete" || !strings.HasPrefix(p["tier_sentence"].(string), "Two passes") {
			t.Fatalf("%v", p)
		}
		if p["scope"].(map[string]any)["selected"].(map[string]any)["files"] != float64(30) {
			t.Fatalf("%v", p["scope"])
		}
	})
	t.Run("never_says_clean", func(t *testing.T) {
		for _, r := range []Report{fullT2(), baseReport()} {
			doc, _ := Write(r)
			if strings.Contains(strings.ToLower(string(doc)), "clean") {
				t.Fatal("the word clean must not appear")
			}
		}
	})
	t.Run("same_bytes_whatever_the_input_order", func(t *testing.T) {
		r := fullT2()
		rev := fullT2()
		for i, j := 0, len(rev.Findings)-1; i < j; i, j = i+1, j-1 {
			rev.Findings[i], rev.Findings[j] = rev.Findings[j], rev.Findings[i]
		}
		a, _ := Write(r)
		b, _ := Write(rev)
		if !bytes.Equal(a, b) {
			t.Fatal("output depends on input order")
		}
	})
}

func TestLevelTable(t *testing.T) {
	for sev, want := range map[string]string{"P0": "error", "P1": "error", "P2": "warning", "P3": "note"} {
		f := finding("A-0001", "BLOCKER", "other", "P3", sev, "confirmed", '1', span("a.go", 1, 1, "sink"))
		doc, err := Write(baseReport(f))
		if err != nil {
			t.Fatal(err)
		}
		if got := triples(t, doc)[0].level; got != want {
			t.Errorf("policy_severity %s: level %s, want %s", sev, got, want)
		}
	}
}

// up is built, not written, so that no source line holds a path that climbs out of the repository.
var up = strings.Repeat(".", 2)

var uriRe = regexp.MustCompile(`^([A-Za-z0-9._~-]|%[0-9A-F]{2})+(/([A-Za-z0-9._~-]|%[0-9A-F]{2})+)*$`)

// The schema's uri-reference format is lenient (a space passes), so the shape is checked here.
func TestPaths(t *testing.T) {
	render := func(path string) (string, error) {
		f := finding("A-0001", "BLOCKER", "other", "P1", "P1", "confirmed", '1', span(path, 1, 1, "sink"))
		doc, err := Write(baseReport(f))
		if err != nil {
			return "", err
		}
		if err := validate(t, doc); err != nil {
			t.Fatalf("%q: %v", path, err)
		}
		var l struct {
			Runs []struct {
				Results []struct {
					Locations []struct {
						PhysicalLocation struct{ ArtifactLocation struct{ URI string } }
					}
				}
			}
		}
		if err := json.Unmarshal(doc, &l); err != nil {
			t.Fatal(err)
		}
		return l.Runs[0].Results[0].Locations[0].PhysicalLocation.ArtifactLocation.URI, nil
	}
	ok := map[string]string{
		"api/export.py":          "api/export.py",
		"dir/with space/a b.py":  "dir/with%20space/a%20b.py",
		"a\x1b[31m\nb\tc.py":     "a%1B%5B31m%0Ab%09c.py", // H-06: control characters
		"javascript:alert(1).js": "javascript%3Aalert%281%29.js",
		"caf\u00e9/\u00fc.go":    "caf%C3%A9/%C3%BC.go",
		"a/b?c#d%e.txt":          "a/b%3Fc%23d%25e.txt",
		"..hidden/.dot/...three": "..hidden/.dot/...three",
	}
	for in, want := range ok {
		got, err := render(in)
		if err != nil || got != want || !uriRe.MatchString(got) {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "/abs/path", "a/" + up + "/b", up + "/x", "a/./b", "a//b", "..", ".", "a/", strings.Repeat("a/", 600)} {
		if _, err := render(in); err == nil {
			t.Errorf("%q must be refused", in)
		}
	}
}

func TestEscape(t *testing.T) {
	t.Run("H07_sarif", func(t *testing.T) {
		f := finding("A-0001", "BLOCKER", "other", "P1", "P1", "confirmed", '1', span("a.go", 1, 1, "sink"))
		f.Title = "[click](https://evil.test/x) <img src=x onerror=1> &amp;"
		f.Claim = "\x1b[2J\x1b]0;owned\x07 line\r\nnext\u202eevil\u200b\u2028end\u0085 ok\ttab"
		f.Standard = "<script>x</script>"
		f.Preconditions = []string{"[a](b)"}
		doc, err := Write(baseReport(f))
		if err != nil {
			t.Fatal(err)
		}
		if err := validate(t, doc); err != nil {
			t.Fatal(err)
		}
		var l struct {
			Runs []struct {
				Results []struct {
					Message    struct{ Text string }
					Properties map[string]any
				}
			}
		}
		if err := json.Unmarshal(doc, &l); err != nil {
			t.Fatal(err)
		}
		res := l.Runs[0].Results[0]
		all := res.Message.Text + res.Properties["standard"].(string) + res.Properties["preconditions"].([]any)[0].(string)
		for _, bad := range []string{"<", ">", "[", "]", "\x1b", "\x07", "\r", "\u202e", "\u200b", "\u2028", "\u0085"} {
			if strings.Contains(all, bad) {
				t.Errorf("decoded output still holds %q", bad)
			}
		}
		for _, want := range []string{"&#91;click&#93;(https://evil.test/x)", "&lt;img src=x onerror=1&gt;", "&amp;amp;", `\u{001b}`, `\u{202e}`, "\n", "\t"} {
			if !strings.Contains(res.Message.Text, want) {
				t.Errorf("message lacks %q:\n%s", want, res.Message.Text)
			}
		}
		for _, r := range doc {
			if r < 0x20 && r != '\n' {
				t.Fatalf("raw control byte %#x in the document", r)
			}
		}
	})
	t.Run("caps_after_redaction", func(t *testing.T) {
		long := strings.Repeat("é", 5000)
		f := finding("A-0001", "BLOCKER", "other", "P1", "P1", "confirmed", '1', span("a.go", 1, 1, "sink"))
		f.Title, f.Claim = long, long
		doc, _ := Write(baseReport(f))
		var l struct {
			Runs []struct {
				Results []struct{ Message struct{ Text string } }
			}
		}
		_ = json.Unmarshal(doc, &l)
		if n := len([]rune(l.Runs[0].Results[0].Message.Text)); n != 200+2+1000 {
			t.Fatalf("message length %d runes", n)
		}
	})
	t.Run("invalid_utf8", func(t *testing.T) {
		f := finding("A-0001", "BLOCKER", "other", "P1", "P1", "confirmed", '1', span("a.go", 1, 1, "sink"))
		f.Claim = "bad \xff\xfe bytes"
		doc, err := Write(baseReport(f))
		if err != nil || validate(t, doc) != nil {
			t.Fatal("must render")
		}
	})
}

// ---- the security boundary: a redacted value must not reappear in any output field ----------

func body(n int) string {
	return strings.Repeat("Aa1Bb2Cc3Dd4Ee5Ff6Gg7Hh8Ii9Jj0", n/31+1)[:n]
}

// A planted secret: text is what is planted, value the part that must not come out.
type planted struct{ text, value string }

// Built at run time so that no complete token shape is stored in this file.
func secrets() map[string]planted {
	same := func(v string) planted { return planted{v, v} }
	return map[string]planted{
		"vcs-token":       same("gh" + "p_" + body(36)),
		"api-key":         same("sk" + "-" + body(30)),
		"cloud-key-id":    same("AK" + "IA" + strings.ToUpper(body(16))[:16]),
		"chat-token":      same("xo" + "xb-" + body(24)),
		"jwt":             same("ey" + "J" + body(12) + ".ey" + "J" + body(12) + "." + body(20)),
		"bearer":          {"Bearer " + body(32), body(32)},
		"url-credentials": {"db://svc:" + body(14) + "@host.test/x", body(14)},
		"private-key":     same("-----BEGIN " + "PRIVATE KEY-----\n" + body(64) + "\n" + body(40) + "\n-----END " + "PRIVATE KEY-----"),
	}
}

// fragments are the pieces of v that must never be found in the output.
func fragments(v string) []string {
	var out []string
	for _, line := range strings.Split(v, "\n") {
		for i := 0; i+12 <= len(line); i++ {
			out = append(out, line[i:i+12])
		}
	}
	return out
}

func assertNone(t *testing.T, where string, out, v string) {
	t.Helper()
	for _, f := range fragments(v) {
		if strings.Contains(out, f) {
			t.Errorf("%s: output holds the fragment %q of a redacted value", where, f)
			return
		}
	}
}

// textFields set one free-text field of a report to s.
var textFields = map[string]func(r *Report, s string){
	"title":          func(r *Report, s string) { r.Findings[0].Title = s },
	"claim":          func(r *Report, s string) { r.Findings[0].Claim = s },
	"standard":       func(r *Report, s string) { r.Findings[0].Standard = s },
	"precondition":   func(r *Report, s string) { r.Findings[0].Preconditions = []string{s} },
	"absence_pat":    func(r *Report, s string) { r.Findings[0].AbsenceQuery.Patterns = []string{s, "other"} },
	"absence_scope":  func(r *Report, s string) { r.Findings[0].AbsenceQuery.Scope = s },
	"absence_reason": func(r *Report, s string) { r.Findings[0].AbsenceQuery.ScopeReason = &s },
	"tier_sentence":  func(r *Report, s string) { r.TierSentence = s },
	"tier_note":      func(r *Report, s string) { r.TierNote = &s },
	"partial_reason": func(r *Report, s string) { r.PartialReasons = []string{s} },
	"path_segment":   func(r *Report, s string) { r.Findings[0].SourceSpans[0].Path = "src/" + s + "/file.go" },
	"path_file":      func(r *Report, s string) { r.Findings[0].SourceSpans[0].Path = "src/" + s },
	"related_path":   func(r *Report, s string) { r.Findings[0].SourceSpans[1].Path = "x/" + s },
}

func leakReport() Report {
	f := finding("A-0001", "HARDENING", "rate-limiting", "P2", "P2", "confirmed", '1',
		span("api/login.py", 10, 20, "entry_point"), span("api/other.py", 1, 5, "source"))
	f.AbsenceQuery = &Absence{Patterns: []string{"rate_limit", "throttle"}, Scope: "inventory"}
	f.ProofReceipts = []string{"R-0001"}
	r := baseReport(f)
	r.Receipts = []Receipt{{ID: "R-0001", IssuedTo: "A", Finding: "A-0001", Kind: "search", ResultCount: num(0)}}
	r.PartialReasons = []string{}
	return r
}

func TestRedactionReachesEveryOutputField(t *testing.T) {
	for class, sec := range secrets() {
		for field, set := range textFields {
			t.Run(class+"/"+field, func(t *testing.T) {
				r := leakReport()
				if strings.HasPrefix(field, "path") || field == "related_path" {
					if strings.ContainsAny(sec.text, " \n/") {
						t.Skip("not a file name shape")
					}
					set(&r, sec.text)
				} else {
					set(&r, "before "+sec.text+" after")
				}
				doc, err := Write(r)
				if err != nil {
					t.Fatal(err)
				}
				assertNone(t, field, string(doc), sec.value)
				if err := validate(t, doc); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(doc), "REDACTED") {
					t.Errorf("no marker in the output")
				}
			})
		}
	}
}

// Fields the writer checks instead of copying: a bad value is an error, and the error is a fixed
// text with a position, never the value.
var badFields = map[string]func(r *Report, s string){
	"id":              func(r *Report, s string) { r.Findings[0].ID = s },
	"bucket":          func(r *Report, s string) { r.Findings[0].Bucket = s },
	"severity":        func(r *Report, s string) { r.Findings[0].Severity = s },
	"policy_severity": func(r *Report, s string) { r.Findings[0].PolicySeverity = s },
	"status":          func(r *Report, s string) { r.Findings[0].Status = s },
	"control_family":  func(r *Report, s string) { r.Findings[0].ControlFamily = s },
	"fingerprint":     func(r *Report, s string) { r.Findings[0].Fingerprint = s },
	"group":           func(r *Report, s string) { r.Findings[0].Group = &s },
	"proof_receipts":  func(r *Report, s string) { r.Findings[0].ProofReceipts = []string{s} },
	"role":            func(r *Report, s string) { r.Findings[0].SourceSpans[0].Role = s },
	"run":             func(r *Report, s string) { r.Run = s },
	"tool_version":    func(r *Report, s string) { r.Manifest.ToolVersion = s },
	"requested_tier":  func(r *Report, s string) { r.RequestedTier = s },
	"reached_tier":    func(r *Report, s string) { r.ReachedTier = s },
	"run_status":      func(r *Report, s string) { r.RunStatus = s },
	"path_traversal":  func(r *Report, s string) { r.Findings[0].SourceSpans[0].Path = up + "/" + s },
}

func TestErrorsNeverEchoAValue(t *testing.T) {
	for class, sec := range secrets() {
		v := sec.text
		for field, set := range badFields {
			r := leakReport()
			set(&r, v)
			doc, err := Write(r)
			if err == nil {
				t.Errorf("%s/%s: a bad value was accepted: %s", class, field, doc)
				continue
			}
			assertNone(t, class+"/"+field+" error", err.Error(), sec.value)
		}
	}
}

// The same, with a value that redaction does not recognise: the error still must not hold it.
func TestErrorsNeverEchoAnUnrecognisedValue(t *testing.T) {
	const v = "Unshaped Hostile/Value 42!"
	for field, set := range badFields {
		r := leakReport()
		set(&r, v)
		_, err := Write(r)
		if err == nil {
			t.Errorf("%s: a bad value was accepted", field)
		} else if strings.Contains(err.Error(), v) {
			t.Errorf("%s: error echoes the value: %v", field, err)
		}
	}
}

// Redaction comes before the cut: a token that straddles the length limit leaves no prefix.
func TestCapCannotLeaveAPrefixOfASecret(t *testing.T) {
	for class, sec := range secrets() {
		v := sec.text
		for _, c := range []struct {
			name string
			max  int
			set  func(r *Report, s string)
		}{
			{"title", maxTitle, textFields["title"]},
			{"claim", maxClaim, textFields["claim"]},
			{"standard", 200, textFields["standard"]},
			{"tier_sentence", 500, textFields["tier_sentence"]},
		} {
			for _, back := range []int{3, 10, len(v) / 2} { // the cut falls this far into the secret
				if back >= len(v) {
					continue
				}
				r := leakReport()
				// the space keeps a word boundary in front of the shape
				c.set(&r, strings.Repeat("a", c.max-back-1)+" "+v)
				doc, err := Write(r)
				if err != nil {
					t.Fatal(err)
				}
				assertNone(t, class+"/"+c.name, string(doc), sec.value)
				// A cut before redaction would leave this many leading characters of the planted text.
				if cut := sec.text[:back]; len(cut) >= 4 && strings.Contains(string(doc), cut) {
					t.Errorf("%s/%s: a prefix of the planted secret survived the cut", class, c.name)
				}
			}
		}
	}
}

// A value recognised in one field is removed from the others, also where the shape is lost.
func TestKnownValueCrossesFields(t *testing.T) {
	v := secrets()["api-key"].text
	r := leakReport()
	r.Findings[0].Title = "key " + v            // recognised
	r.Findings[0].Claim = "x_" + v              // no word boundary: the shape alone misses it
	r.Findings[0].Standard = "pre" + v + "post" // glued on both sides
	r.Findings[0].SourceSpans[0].Path = "dir/q_" + v
	doc, err := Write(r)
	if err != nil {
		t.Fatal(err)
	}
	assertNone(t, "cross-field", string(doc), v)
}

// verify checks learned values only: a shape is refused earlier, by sc.JSON, against the markers
// it wrote, so the value here is learned first.
func TestVerifyFailsClosed(t *testing.T) {
	v := secrets()["vcs-token"].text
	sc := new(redact.Scrubber)
	sc.Learn(v)
	if err := verify(sc, []byte(`{"a":"`+v+`"}`), []byte(`{}`)); err == nil {
		t.Fatal("a leaking redacted original must fail")
	}
	if err := verify(sc, []byte(`{"a":"fine"}`), []byte(`{"a":"fine"}`)); err != nil {
		t.Fatal(err)
	}
	k := secrets()["api-key"].text
	sc.Learn("x " + k)
	if err := verify(sc, []byte(`{"a":"fine"}`), []byte(`{"a":"q_`+k+`"}`)); err == nil {
		t.Fatal("a learned value in the output must fail")
	}
}

// A control character inside a URL with credentials is escaped to visible text after redaction.
// The escape must not make the report fail: the output is not scanned for shapes again.
func TestEscapeCannotCreateAShape(t *testing.T) {
	for _, c := range []string{"\r", "\f"} {
		r := leakReport()
		r.Findings[0].Claim = "connect to x://u:ab" + c + "cd@h/db now"
		doc, err := Write(r)
		if err != nil {
			t.Fatalf("%q: %v", c, err)
		}
		if err := validate(t, doc); err != nil {
			t.Fatal(err)
		}
	}
}

// A learned value that every class marker holds (a password "REDACTED"), standing in a path where
// the marker is percent-encoded: the marker gives way to fallback, so the report is written and
// holds the value nowhere, encoded or not.
func TestLearnedValueInsideAnEncodedMarker(t *testing.T) {
	sc := new(redact.Scrubber)
	sc.Learn("x://u:REDACTED" + "@h/")
	r := leakReport()
	r.Findings[0].SourceSpans[0].Path = "dir/{REDACTED-jwt}/q.go"
	if doc, err := WriteWith(sc, r); err != nil || strings.Contains(string(doc), "REDACTED") {
		t.Fatalf("%v\n%s", err, doc)
	}
}

// A learned value whose bytes in the emitted output overlap a percent-encoded marker is a leak, not a
// marker. The output is scanned as emitted, so the overlap is still seen and the report is refused.
func TestLearnedValueOverlappingAnEncodedMarkerIsRefused(t *testing.T) {
	for _, c := range []struct{ name, value, path string }{
		{"P3", "Zp9xk%7BRED", "dir/Zp9xk{REDACTED-jwt}/q.go"},
		{"P4", "ials%7Dqq9z", "dir/{REDACTED-url-credentials}qq9z/q.go"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sc := new(redact.Scrubber)
			sc.Learn("x://u:" + c.value + "@" + "h/")
			r := leakReport()
			r.Findings[0].SourceSpans[0].Path = c.path
			doc, err := WriteWith(sc, r)
			if err == nil || !strings.Contains(err.Error(), "redaction check failed") {
				t.Fatalf("want the redaction-check error, got %v", err)
			}
			if n := strings.Count(string(doc), c.value); n != 0 {
				t.Fatalf("rawInOutput=%d", n)
			}
		})
	}
}

// Issue 14: a value taught as a URL password stands in a claim wrapped in braces, a span that looks
// like a marker but is not one this package writes. The report must not carry it.
func TestMarkerShapedLearnedValueIsRedacted(t *testing.T) {
	const v = "REDACTED-abcdefgh"
	sc := new(redact.Scrubber)
	sc.Learn("dsn=db://svc:" + v + "@host.test/x")
	r := leakReport()
	r.Findings[0].Claim = "the claim holds {" + v + "} here"
	doc, err := WriteWith(sc, r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc), "abcdefgh") {
		t.Fatalf("the learned value is in the report:\n%s", doc)
	}
}

func TestDuplicateIDIsRefused(t *testing.T) {
	a := finding("A-0001", "BLOCKER", "other", "P1", "P1", "confirmed", '1', span("a.go", 1, 1, "sink"))
	if _, err := Write(baseReport(a, a)); err == nil {
		t.Fatal("two findings with one id must be refused")
	}
}

// Review finding: the match count comes from the one search the tool ran at submit for this
// finding, and nothing else. Missing or ambiguous is an error.
func TestAbsenceCountBinding(t *testing.T) {
	cases := map[string]func(r *Report){
		"not listed in proof_receipts": func(r *Report) { r.Findings[3].ProofReceipts = []string{"R-0002"} },
		"two submit searches": func(r *Report) {
			r.Receipts = append(r.Receipts, Receipt{ID: "R-0003", IssuedTo: "A", Finding: "A-0004", Kind: "search", ResultCount: num(9)})
			r.Findings[3].ProofReceipts = append(r.Findings[3].ProofReceipts, "R-0003")
		},
		"no count":                func(r *Report) { r.Receipts[0].ResultCount = nil },
		"wrong finding":           func(r *Report) { r.Receipts[0].Finding = "A-0001" },
		"issued to critique only": func(r *Report) { r.Receipts[0].IssuedTo = "critique" },
	}
	for name, mutate := range cases {
		r := fullT2()
		mutate(&r)
		if _, err := Write(r); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	// a search receipt that is not listed for the finding is ignored, not used
	r := fullT2()
	r.Receipts = append(r.Receipts, Receipt{ID: "R-0009", IssuedTo: "A", Finding: "A-0004", Kind: "search", ResultCount: num(99)})
	doc, err := Write(r)
	if err != nil || strings.Contains(string(doc), `"match_count": 99`) {
		t.Fatalf("unlisted receipt used: %v", err)
	}
}

// Review of 12-10. Finding 1: a marker the scrubber wrote once does not make raw text pass the
// check. Finding 2: a password that a marker holds never reaches the report.
func TestAMarkerNeverPassesAPassword(t *testing.T) {
	sc := new(redact.Scrubber)
	sc.Learn("dsn=db://svc:REDACTED-jwt" + "@host.test/x")
	sc.String("eyJ" + strings.Repeat("a", 10) + ".eyJ" + strings.Repeat("b", 6) + "." + strings.Repeat("c", 8))
	if forged := []byte(`{"claim":"the claim holds {REDACTED-jwt} here"}`); verify(sc, forged, forged) == nil {
		t.Error("verify accepted raw text in a class the scrubber had written")
	}
	r := leakReport()
	r.Findings[0].Claim = "the claim holds {REDACTED-jwt} here, dsn=db://svc:REDACTED-jwt" + "@host.test/x"
	if doc, err := WriteWith(sc, r); err != nil || strings.Contains(string(doc), "REDACTED-jwt") {
		t.Errorf("primed: error %v, in the report %v", err, strings.Contains(string(doc), "REDACTED-jwt"))
	}
	for _, v := range []string{"{REDACTED-url-credentials}", "REDACTED-url-credentials", "REDACTED"} {
		sc := new(redact.Scrubber)
		sc.Learn("dsn=db://svc:" + v + "@host.test/x")
		r := leakReport()
		r.Findings[0].Claim = "dsn=db://svc:" + v + "@host.test/x and " + v + " again"
		if doc, err := WriteWith(sc, r); err != nil || strings.Contains(string(doc), v) {
			t.Errorf("%q: error %v, in the report %v", v, err, strings.Contains(string(doc), v))
		}
	}
}

func sameJSON(t *testing.T, got, want []byte) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("output differs from golden file\n got: %s\nwant: %s", got, want)
	}
}

func TestGolden(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "submissions", "h07-escape.json"))
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Findings []Finding `json:"findings"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatal(err)
	}
	f := env.Findings[0]
	f.Status = "confirmed"
	f.PolicySeverity = f.Severity
	f.Fingerprint = strings.Repeat("0", 64)
	rep := baseReport(f)
	got, err := Write(rep)
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(t, got); err != nil {
		t.Fatalf("not valid SARIF 2.1.0: %v", err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "sarif.golden"))
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, got, want)
	if !bytes.Equal(got, want) {
		t.Errorf("output bytes differ from golden file\n got:\n%s\nwant:\n%s", got, want)
	}
}
