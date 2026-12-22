package skillcheck

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/schema"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// frontmatterProblems checks the header of SKILL.md: exactly the portable keys name and description.
func frontmatterProblems(text, wantName string) []string {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return []string{"SKILL.md does not start with ---"}
	}
	head, _, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return []string{"SKILL.md frontmatter is not closed"}
	}
	kv := map[string]string{}
	var out []string
	for _, l := range strings.Split(head, "\n") {
		k, v, ok := strings.Cut(l, ": ")
		if !ok {
			return append(out, "frontmatter line is not key: value: "+l)
		}
		kv[k] = v
	}
	var keys []string
	for k := range kv {
		keys = append(keys, k)
	}
	out = append(out, setProblems("frontmatter keys", keys, []string{"name", "description"})...)
	if kv["name"] != wantName {
		out = append(out, fmt.Sprintf("frontmatter name %q, want %q", kv["name"], wantName))
	}
	if n := len(kv["description"]); n == 0 || n > 1024 {
		out = append(out, fmt.Sprintf("frontmatter description has %d characters, want 1 to 1024", n))
	}
	return out
}

func TestFrontmatter(t *testing.T) {
	if p := frontmatterProblems(readFile(t, filepath.Join(skillDir, "SKILL.md")), "crosslens"); len(p) != 0 {
		t.Fatal(p)
	}
	good := "---\nname: crosslens\ndescription: x\n---\nbody\n"
	cases := map[string]struct{ text, want string }{
		"unclosed":      {"---\nname: crosslens\n", "not closed"},
		"no_header":     {"# crosslens\n", "does not start"},
		"extra_key":     {"---\nname: crosslens\ndescription: x\ntools: all\n---\n", "unexpected tools"},
		"missing_key":   {"---\nname: crosslens\n---\n", "missing description"},
		"wrong_name":    {"---\nname: other\ndescription: x\n---\n", `name "other"`},
		"long_desc":     {"---\nname: crosslens\ndescription: " + strings.Repeat("x", 1025) + "\n---\n", "1025 characters"},
		"not_key_value": {"---\nname crosslens\n---\n", "not key: value"},
	}
	if p := frontmatterProblems(good, "crosslens"); len(p) != 0 {
		t.Fatalf("good frontmatter flagged: %v", p)
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := frontmatterProblems(tc.text, "crosslens")
			if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), tc.want) {
				t.Fatalf("problems %v, want one containing %q", p, tc.want)
			}
		})
	}
}

// mdStems lists the .md files directly inside dir, without the extension.
func mdStems(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".md"))
	}
	return out
}

func TestHarnessPagesMatchSurfaces(t *testing.T) {
	surfaces := schemaEnum(t, "compat-harness", "surface")
	if len(surfaces) != 5 {
		t.Fatalf("compat-harness schema lists %d surfaces: %v", len(surfaces), surfaces)
	}
	if p := setProblems("harness pages", mdStems(t, filepath.Join(skillDir, "harness")), surfaces); len(p) != 0 {
		t.Fatal(p)
	}
	if p := setProblems("x", []string{"a"}, []string{"a", "b"}); len(p) != 1 || !strings.Contains(p[0], "missing b") {
		t.Fatalf("missing page not reported: %v", p)
	}
	if p := setProblems("x", []string{"a", "c"}, []string{"a"}); len(p) != 1 || !strings.Contains(p[0], "unexpected c") {
		t.Fatalf("extra page not reported: %v", p)
	}
}

func TestLensPagesMatchSpec(t *testing.T) {
	var lenses []string
	for _, l := range strings.Split(readFile(t, specPath), "\n") {
		if strings.HasPrefix(l, "| **lens**") {
			lenses = spans(l)
		}
	}
	if len(lenses) != 4 {
		t.Fatalf("spec vocabulary row gives %d lenses: %v", len(lenses), lenses)
	}
	var have []string
	for _, s := range mdStems(t, skillDir) {
		if l, ok := strings.CutPrefix(s, "lens-"); ok {
			have = append(have, l)
		}
	}
	if p := setProblems("lens pages", have, lenses); len(p) != 0 {
		t.Fatal(p)
	}
}

// The first release cannot claim a live session for Kimi Code, and no harness page may use the
// word "works".
func TestHarnessPagesDoNotOverstate(t *testing.T) {
	for _, f := range skillFiles(t) {
		if filepath.Base(filepath.Dir(f)) != "harness" {
			continue
		}
		text := readFile(t, f)
		if strings.Contains(strings.ToLower(text), "works") {
			t.Errorf("%s uses the word works", f)
		}
		if strings.HasSuffix(f, "kimi.md") && !strings.Contains(text, "install-verified, not yet run in a live session") {
			t.Errorf("%s does not state the install-verified status", f)
		}
	}
}

var errorCodeSection = []string{"## ", "### "}

func TestErrorCodesMatchSpec(t *testing.T) {
	// The list is the first paragraph of the section. Later prose names other things in code spans.
	list, _, _ := strings.Cut(strings.TrimLeft(section(readFile(t, specPath), "### 8.7", errorCodeSection...), "\n"), "\n\n")
	spec := spans(list)
	skill := spans(section(readFile(t, filepath.Join(skillDir, "core-contract.md")), "## Stable error codes", "## "))
	if len(spec) < 10 {
		t.Fatalf("spec section 8.7 gave %d codes: %v", len(spec), spec)
	}
	if p := setProblems("error codes", dedupe(skill), dedupe(spec)); len(p) != 0 {
		t.Fatal(p)
	}
	if p := setProblems("error codes", dedupe(append([]string{"span-missing"}, spec...)), dedupe(spec)); len(p) != 0 {
		t.Fatalf("a repeated code must not count as extra: %v", p)
	}
	if p := setProblems("error codes", spec[1:], spec); len(p) != 1 {
		t.Fatalf("a dropped code was not reported: %v", p)
	}
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

var jsonBlockRE = regexp.MustCompile("(?s)```json\n(.*?)\n```")

var blockSchema = map[string]string{
	"crosslens.pass/1":       "envelope",
	"crosslens.assessment/1": "assessment",
	"crosslens.critique/1":   "critique",
}

// jsonBlockProblems validates every json block of text against the schema its "schema" field names.
func jsonBlockProblems(schemas map[string]*jsonschema.Schema, file, text string) (problems []string, n int) {
	for _, m := range jsonBlockRE.FindAllStringSubmatch(text, -1) {
		n++
		var head struct {
			Schema string `json:"schema"`
			Run    string `json:"run"`
		}
		if err := json.Unmarshal([]byte(m[1]), &head); err != nil {
			problems = append(problems, fmt.Sprintf("%s: json block %d does not parse: %v", file, n, err))
			continue
		}
		stem, ok := blockSchema[head.Schema]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: json block %d names schema %q, which is not a submitted file", file, n, head.Schema))
			continue
		}
		if stem == "critique" {
			errs, err := schema.ValidateCritique([]byte(m[1]), head.Run)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: json block %d: %v", file, n, err))
			} else if len(errs) != 0 {
				problems = append(problems, fmt.Sprintf("%s: json block %d breaks critique document: %v", file, n, errs))
			}
			continue
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(m[1]))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: json block %d: %v", file, n, err))
		} else if err := schemas[stem].Validate(v); err != nil {
			problems = append(problems, fmt.Sprintf("%s: json block %d breaks %s.schema.json: %v", file, n, stem, err))
		}
	}
	return problems, n
}

func TestJSONExamplesValidateAgainstSchemas(t *testing.T) {
	schemas := loadSchemas(t)
	total := 0
	for _, f := range skillFiles(t) {
		if filepath.Ext(f) != ".md" {
			continue
		}
		p, n := jsonBlockProblems(schemas, f, readFile(t, f))
		total += n
		for _, s := range p {
			t.Error(s)
		}
	}
	if total < 2 {
		t.Fatalf("expected an envelope and an assessment example in the skill, found %d json blocks", total)
	}

	good := "```json\n" + readFile(t, filepath.Join(schemasDir, "examples", "assessment.valid.json")) + "\n```"
	if p, n := jsonBlockProblems(schemas, "g.md", good); n != 1 || len(p) != 0 {
		t.Fatalf("valid example flagged: %v", p)
	}
	bad := map[string]string{
		"invalid_example":  "```json\n" + readFile(t, filepath.Join(schemasDir, "examples", "assessment.invalid.json")) + "\n```",
		"unknown_schema":   "```json\n{\"schema\": \"crosslens.receipt/1\"}\n```",
		"not_json":         "```json\n{oops\n```",
		"tool_only_field":  "```json\n{\"schema\":\"crosslens.assessment/1\",\"status\":\"confirmed\"}\n```",
		"envelope_no_body": "```json\n{\"schema\":\"crosslens.pass/1\"}\n```",
	}
	for name, text := range bad {
		t.Run(name, func(t *testing.T) {
			if p, _ := jsonBlockProblems(schemas, "b.md", text); len(p) == 0 {
				t.Fatal("violation not caught")
			}
		})
	}
}

func TestJSONExamplesValidateCritiqueWrapper(t *testing.T) {
	schemas := loadSchemas(t)
	valid := `{"schema":"crosslens.critique/1","run":"run-0001","reviewer":{"kind":"harness","name":"reviewer","model":"model"},"assessments":[{"schema":"crosslens.assessment/1","finding":"A-0001","decision":"keep","reason":"confirmed","receipts":["R-0001"],"new_bucket":null,"new_severity":null,"merge_into":null,"search_adequacy":null}]}`
	if p, n := jsonBlockProblems(schemas, "critique.md", "```json\n"+valid+"\n```"); n != 1 || len(p) != 0 {
		t.Fatalf("valid critique wrapper flagged: %v", p)
	}
	invalid := strings.Replace(valid, `"decision":"keep"`, `"decision":"unknown"`, 1)
	p, n := jsonBlockProblems(schemas, "critique.md", "```json\n"+invalid+"\n```")
	if n != 1 || len(p) != 1 || !strings.Contains(p[0], "breaks critique document") {
		t.Fatalf("invalid nested assessment was not reported through the critique checker: %v", p)
	}
}
