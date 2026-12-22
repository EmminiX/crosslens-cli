package schema

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// valid returns the published valid pass envelope, decoded for editing.
func valid(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "schemas", "examples", "envelope.valid.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func finding(m map[string]any) map[string]any { return m["findings"].([]any)[0].(map[string]any) }

func TestValidatePass(t *testing.T) {
	good := marshal(t, valid(t))
	if errs, err := ValidatePass(good); err != nil || len(errs) != 0 {
		t.Fatalf("the valid example is not silent: %v %v", errs, err)
	}
	many := valid(t)
	f := finding(many)
	all := make([]any, 501)
	for i := range all {
		all[i] = f
	}
	many["findings"] = all
	cases := []struct {
		name string
		doc  []byte
		want []Error
	}{
		{"missing field", marshal(t, func() any { m := valid(t); delete(m, "coverage"); return m }()), []Error{{"schema", "", "required"}}},
		{"unknown top-level field", marshal(t, func() any { m := valid(t); m["note"] = "x"; return m }()), []Error{{"schema", "/" + keyToken("note"), "additionalProperties"}}},
		{"unknown finding field", marshal(t, func() any { m := valid(t); finding(m)["zz"] = 1; return m }()), []Error{{"schema", "/findings/0/" + keyToken("zz"), "additionalProperties"}}},
		{"tool-only field", marshal(t, func() any { m := valid(t); finding(m)["fingerprint"] = "ab"; return m }()), []Error{{"tool-only-field", "/findings/0/" + keyToken("fingerprint"), "additionalProperties"}}},
		{"several tool-only fields", marshal(t, func() any {
			m := valid(t)
			finding(m)["status"] = "confirmed"
			finding(m)["evidence_digest"] = "x"
			return m
		}()),
			[]Error{{"tool-only-field", "/findings/0/" + keyToken("status"), "additionalProperties"}, {"tool-only-field", "/findings/0/" + keyToken("evidence_digest"), "additionalProperties"}}},
		{"severity outside the scale", marshal(t, func() any { m := valid(t); finding(m)["severity"] = "P4"; return m }()), []Error{{"schema", "/findings/0/severity", "enum"}}},
		{"hardening above P2", marshal(t, func() any { m := valid(t); finding(m)["bucket"] = "HARDENING"; return m }()), []Error{{"schema", "/findings/0/severity", "enum"}}},
		{"pass B takes a B id only", marshal(t, func() any { m := valid(t); m["pass"] = "B"; return m }()), []Error{{"schema", "/findings/0/id", "pattern"}}},
		{"unknown pass", marshal(t, func() any { m := valid(t); m["pass"] = "C"; return m }()), []Error{{"schema", "/pass", "enum"}}},
		{"more than 500 findings", marshal(t, many), []Error{{"size-limit", "/findings", "maxItems"}}},
		{"over 5 MiB", bytes.Repeat([]byte(" "), MaxEnvelopeBytes+1), []Error{{"size-limit", "", "maxBytes"}}},
		{"truncated JSON", good[:len(good)/2], []Error{{"schema", "", "json"}}},
		{"empty file", nil, []Error{{"schema", "", "json"}}},
		{"top level is an array", []byte(`[]`), []Error{{"schema", "", "type"}}},
		{"top level is null", []byte(`null`), []Error{{"schema", "", "type"}}},
		{"top level is a number", []byte(`1`), []Error{{"schema", "", "type"}}},
		{"top level is a string", []byte(`"x"`), []Error{{"schema", "", "type"}}},
	}
	for _, c := range cases {
		got, err := ValidatePass(c.doc)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// An unknown key is a value from the file. The path names the location, not the key.
func TestAdditionalPropertyPathOmitsTheKey(t *testing.T) {
	key := "gh" + "p_" + strings.Repeat("a", 36)
	m := valid(t)
	m[key] = 1
	got, err := ValidatePass(marshal(t, m))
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

// A reported error never carries a value from the file: a planted secret-shaped value must not
// reach the output, whatever rule it breaks.
func TestValidatePassNeverEchoesValues(t *testing.T) {
	m := valid(t)
	finding(m)["severity"] = "sk-planted-value-0123456789"
	finding(m)["title"] = 12345
	errs, err := ValidatePass(marshal(t, m))
	if err != nil || len(errs) == 0 {
		t.Fatalf("planted file accepted: %v %v", errs, err)
	}
	if out := string(marshal(t, errs)); strings.Contains(out, "planted") || strings.Contains(out, "12345") {
		t.Errorf("an error carries a value from the file: %s", out)
	}
}

func TestSecurityEvidenceVerdicts(t *testing.T) {
	boundary := func() map[string]string {
		return map[string]string{
			"actor": "Fixture reader", "input": "Fixture record reference", "control": "Fixture ownership rule",
			"boundary_crossed": "Fixture account to a second fixture account", "affected_resource": "Synthetic record", "result": "Report lists the synthetic record",
		}
	}
	confirmed := func() map[string]any {
		return map[string]any{"verdict": "confirmed", "likelihood": "medium", "impact": "medium", "severity": "low", "boundary": boundary()}
	}
	needs := func() map[string]any {
		return map[string]any{"verdict": "needs_validation", "unseen_fact": "Whether the sample setting is enabled.", "owner_check": "Read the sample setting in the administrator settings."}
	}
	cases := []struct {
		name  string
		value map[string]any
		valid bool
	}{
		{"confirmed", confirmed(), true},
		{"needs_validation", needs(), true},
		{"rejected", map[string]any{"verdict": "rejected", "reason": "The fixture applies the ownership rule."}, true},
		{"missing verdict", nil, false},
		{"missing boundary", map[string]any{"verdict": "confirmed", "likelihood": "low", "impact": "low", "severity": "low"}, false},
		{"missing actor", func() map[string]any {
			e := confirmed()
			delete(e["boundary"].(map[string]string), "actor")
			return e
		}(), false},
		{"above impact", func() map[string]any { e := confirmed(); e["severity"] = "high"; return e }(), false},
		{"needs_validation with severity", func() map[string]any { e := needs(); e["severity"] = "low"; return e }(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			envelope := valid(t)
			envelope["lens"] = "security"
			f := finding(envelope)
			if tc.value != nil {
				delete(f, "severity")
				f["security_evidence"] = tc.value
			}
			problems, err := ValidatePass(marshal(t, envelope))
			if err != nil || (len(problems) == 0) != tc.valid {
				t.Fatalf("errors %v; schema error %v", problems, err)
			}
		})
	}
}
