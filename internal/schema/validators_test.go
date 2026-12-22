package schema

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var exDir = filepath.Join("..", "..", "schemas", "examples")

// critiqueDoc returns a valid critique file for run, decoded for editing.
func critiqueDoc(t *testing.T, run string) map[string]any {
	t.Helper()
	a := parse(t, read(t, filepath.Join(exDir, "assessment.valid.json")))
	return map[string]any{
		"schema":      "crosslens.critique/1",
		"run":         run,
		"reviewer":    map[string]any{"kind": "harness", "name": "reviewer", "model": "model"},
		"assessments": []any{a},
	}
}

func assessment(m map[string]any) map[string]any { return m["assessments"].([]any)[0].(map[string]any) }

// TestValidateCritique walks the whole contract of a critique file: the valid shape, every refusal
// the envelope itself can give, and the refusals inside one assessment.
func TestValidateCritique(t *testing.T) {
	many := critiqueDoc(t, "run-0001")
	a := assessment(many)
	all := make([]any, MaxAssessments+1)
	for i := range all {
		all[i] = a
	}
	many["assessments"] = all
	cases := []struct {
		name string
		doc  []byte
		want []Error
	}{
		{"valid file", marshal(t, critiqueDoc(t, "run-0001")), nil},
		{"over 5 MiB", append(marshal(t, critiqueDoc(t, "run-0001")), make([]byte, MaxEnvelopeBytes)...), []Error{{"size-limit", "", "maxBytes"}}},
		{"truncated JSON", []byte(`{"schema": "crosslens.critiq`), []Error{{"schema", "", "json"}}},
		{"top level is an array", []byte(`[]`), []Error{{"schema", "", "type"}}},
		{"unknown top-level field", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["note"] = "x"; return m }()), []Error{{"schema", "/" + keyToken("note"), "additionalProperties"}}},
		{"receipt field at the top", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["receipts"] = []any{}; return m }()), []Error{{"tool-only-field", "/" + keyToken("receipts"), "additionalProperties"}}},
		{"served_spans at the top", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["served_spans"] = 1; return m }()), []Error{{"tool-only-field", "/" + keyToken("served_spans"), "additionalProperties"}}},
		{"authority at the top", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["authority"] = "declared"; return m }()), []Error{{"tool-only-field", "/" + keyToken("authority"), "additionalProperties"}}},
		{"wrong schema const", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["schema"] = "crosslens.critique/2"; return m }()), []Error{{"schema", "/schema", "const"}}},
		{"run mismatch", marshal(t, critiqueDoc(t, "run-9999")), []Error{{"schema", "/run", "mismatch"}}},
		{"reviewer missing", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); delete(m, "reviewer"); return m }()), []Error{{"schema", "/reviewer", "reviewer"}}},
		{"reviewer is a string", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["reviewer"] = "x"; return m }()), []Error{{"schema", "/reviewer", "reviewer"}}},
		{"reviewer with an extra field", marshal(t, func() any {
			m := critiqueDoc(t, "run-0001")
			m["reviewer"].(map[string]any)["extra"] = 1
			return m
		}()), []Error{{"schema", "/reviewer", "reviewer"}}},
		{"reviewer kind unknown", marshal(t, func() any {
			m := critiqueDoc(t, "run-0001")
			m["reviewer"].(map[string]any)["kind"] = "human"
			return m
		}()), []Error{{"schema", "/reviewer", "reviewer"}}},
		{"reviewer name over 100 runes", marshal(t, func() any {
			m := critiqueDoc(t, "run-0001")
			m["reviewer"].(map[string]any)["name"] = strings.Repeat("x", 101)
			return m
		}()), []Error{{"schema", "/reviewer", "reviewer"}}},
		{"assessments not a list", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["assessments"] = 1; return m }()), []Error{{"schema", "/assessments", "type"}}},
		{"more than MaxAssessments", marshal(t, many), []Error{{"size-limit", "/assessments", "maxItems"}}},
		{"assessment is a string", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); m["assessments"] = []any{"x"}; return m }()), []Error{{"schema", "/assessments/0", "type"}}},
		{"receipt object where an id belongs", marshal(t, func() any {
			m := critiqueDoc(t, "run-0001")
			assessment(m)["receipts"] = []any{map[string]any{"served": true}}
			return m
		}()), []Error{{"tool-only-field", "/assessments/0/receipts/0", "tool-only"}}},
		{"authority inside an assessment", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); assessment(m)["authority"] = "declared"; return m }()), []Error{{"tool-only-field", "/assessments/0/" + keyToken("authority"), "tool-only"}}},
		{"reviewer inside an assessment", marshal(t, func() any {
			m := critiqueDoc(t, "run-0001")
			assessment(m)["reviewer"] = map[string]any{"kind": "harness", "name": "x", "model": "y"}
			return m
		}()), []Error{{"tool-only-field", "/assessments/0/" + keyToken("reviewer"), "tool-only"}}},
		{"assessment misses a required field", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); delete(assessment(m), "reason"); return m }()), []Error{{"schema", "/assessments/0", "required"}}},
		{"decision outside the enum", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); assessment(m)["decision"] = "accept"; return m }()), []Error{{"schema", "/assessments/0/decision", "enum"}}},
		{"finding id off the pattern", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); assessment(m)["finding"] = "A-7"; return m }()), []Error{{"schema", "/assessments/0/finding", "pattern"}}},
		{"receipt id off the pattern", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); assessment(m)["receipts"] = []any{"R-31"}; return m }()), []Error{{"schema", "/assessments/0/receipts/0", "pattern"}}},
		{"evidence decision without a receipt", marshal(t, func() any { m := critiqueDoc(t, "run-0001"); assessment(m)["receipts"] = []any{}; return m }()), []Error{{"assessment-missing-receipt", "/assessments/0/receipts", "minItems"}}},
		{"unresolved without a receipt", marshal(t, func() any {
			m := critiqueDoc(t, "run-0001")
			assessment(m)["decision"] = "unresolved"
			assessment(m)["receipts"] = []any{}
			return m
		}()), nil},
	}
	for _, c := range cases {
		got, err := ValidateCritique(c.doc, "run-0001")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// A hand-written assessment key is a value from the file. The path names the location, not the key.
func TestHandWrittenReceiptKeyOmitsTheName(t *testing.T) {
	key := "receipt-" + "gh" + "p_" + strings.Repeat("a", 36)
	m := critiqueDoc(t, "run-0001")
	assessment(m)[key] = "x"
	got, err := ValidateCritique(marshal(t, m), "run-0001")
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if strings.Contains(got[0].Path, key) || strings.Contains(got[0].Path, "p_") {
		t.Fatalf("path holds the key: %s", got[0].Path)
	}
	if got[0].Code != "tool-only-field" || got[0].Rule != "tool-only" || got[0].Path != "/assessments/0/"+keyToken(key) {
		t.Fatalf("%+v", got[0])
	}
}

// An unknown critique key is a value from the file. The path names the location, not the key.
func TestCritiqueAdditionalPropertyPathOmitsTheKey(t *testing.T) {
	key := "gh" + "p_" + strings.Repeat("a", 36)
	m := critiqueDoc(t, "run-0001")
	m[key] = 1
	got, err := ValidateCritique(marshal(t, m), "run-0001")
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if strings.Contains(got[0].Path, key) || strings.Contains(got[0].Path, "p_") {
		t.Fatalf("path holds the key: %s", got[0].Path)
	}
	if got[0].Code != "schema" || got[0].Rule != "additionalProperties" || got[0].Path != "/"+keyToken(key) {
		t.Fatalf("%+v", got[0])
	}
}

// TestValidateRecord checks both compatibility records against the schema their schema field names.
func TestValidateRecord(t *testing.T) {
	harness := func(t *testing.T) map[string]any {
		return parse(t, read(t, filepath.Join(exDir, "compat-harness.valid.json"))).(map[string]any)
	}
	api := func(t *testing.T) map[string]any {
		return parse(t, read(t, filepath.Join(exDir, "compat-api.valid.json"))).(map[string]any)
	}
	cases := []struct {
		name string
		doc  []byte
		want []Error
	}{
		{"valid harness record", read(t, filepath.Join(exDir, "compat-harness.valid.json")), nil},
		{"valid api record", read(t, filepath.Join(exDir, "compat-api.valid.json")), nil},
		{"truncated JSON", []byte(`{"schema": "crosslens.compat`), []Error{{"schema", "", "json"}}},
		{"top level is an array", []byte(`[]`), []Error{{"schema", "", "json"}}},
		{"unknown schema", marshal(t, func() any { m := harness(t); m["schema"] = "crosslens.compat.other/1"; return m }()), []Error{{"schema", "/schema", "const"}}},
		{"extra field", marshal(t, func() any { m := harness(t); m["status"] = "verified"; return m }()), []Error{{"schema", "/" + keyToken("status"), "additionalProperties"}}},
		{"missing required field", marshal(t, func() any { m := harness(t); delete(m, "notes"); return m }()), []Error{{"schema", "", "required"}}},
		{"check outside the enum", marshal(t, func() any {
			m := harness(t)
			m["checks"].(map[string]any)["W1"].(map[string]any)["passed"] = "yes"
			return m
		}()), []Error{{"schema", "/checks/W1/passed", "type"}}},
		{"api budget token floor", marshal(t, func() any {
			m := api(t)
			m["budget"].(map[string]any)["max_tokens"] = 0
			return m
		}()), []Error{{"schema", "/budget/max_tokens", "minimum"}, {"schema", "/budget/max_tokens", "type"}}},
	}
	for _, c := range cases {
		got, err := ValidateRecord(c.doc)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// TestValidateReport checks a rendered report against the published schema.
func TestValidateReport(t *testing.T) {
	valid := func(t *testing.T) map[string]any {
		return parse(t, read(t, filepath.Join(exDir, "report.valid.json"))).(map[string]any)
	}
	cases := []struct {
		name string
		doc  []byte
		want []Error
	}{
		{"valid report", read(t, filepath.Join(exDir, "report.valid.json")), nil},
		{"truncated JSON", []byte(`{"schema": "crosslens.rep`), []Error{{"schema", "", "json"}}},
		{"top level is an array", []byte(`[]`), []Error{{"schema", "", "type"}}},
		{"top level is null", []byte(`null`), []Error{{"schema", "", "type"}}},
		{"extra top-level field", marshal(t, func() any { m := valid(t); m["note"] = "x"; return m }()), []Error{{"schema", "/" + keyToken("note"), "additionalProperties"}}},
		{"tier outside the enum", marshal(t, func() any { m := valid(t); m["requested_tier"] = "T9"; return m }()), []Error{{"schema", "/requested_tier", "enum"}}},
		{"run off the pattern", marshal(t, func() any { m := valid(t); m["run"] = "bad run"; return m }()), []Error{{"schema", "/run", "pattern"}}},
		{"pass state outside the enum", marshal(t, func() any {
			m := valid(t)
			m["passes"].([]any)[0].(map[string]any)["state"] = "closed"
			return m
		}()), []Error{{"schema", "/passes/0/state", "enum"}}},
		{"missing required field", marshal(t, func() any { m := valid(t); delete(m, "spend"); return m }()), []Error{{"schema", "", "required"}}},
	}
	for _, c := range cases {
		got, err := ValidateReport(c.doc)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
