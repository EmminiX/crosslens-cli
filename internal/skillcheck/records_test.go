package skillcheck

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var recordSchema = map[string]string{
	"crosslens.compat.harness/1": "compat-harness",
	"crosslens.compat.api/1":     "compat-api",
}

// recordProblems validates one compatibility record: it must parse, name a known record schema,
// validate against it, and live in a file called <surface>-<platform>.json.
func recordProblems(schemas map[string]*jsonschema.Schema, file string, data []byte) []string {
	var head struct {
		Schema   string `json:"schema"`
		Surface  string `json:"surface"`
		Platform string `json:"platform"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return []string{file + ": does not parse: " + err.Error()}
	}
	stem, ok := recordSchema[head.Schema]
	if !ok {
		return []string{fmt.Sprintf("%s: schema %q is not a compatibility record schema", file, head.Schema)}
	}
	var out []string
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(string(data)))
	if err != nil {
		return []string{file + ": " + err.Error()}
	}
	if err := schemas[stem].Validate(v); err != nil {
		out = append(out, fmt.Sprintf("%s: breaks %s.schema.json: %v", file, stem, err))
	}
	if want := head.Surface + "-" + head.Platform + ".json"; filepath.Base(file) != want {
		out = append(out, fmt.Sprintf("%s: file name must be %s", file, want))
	}
	return out
}

// dirProblems checks every record in dir. An empty or missing tree is itself a problem: the compat
// table changes only when a live run record is committed there, so no records must never pass.
func dirProblems(t *testing.T, schemas map[string]*jsonschema.Schema, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		return []string{dir + ": no compatibility records found"}
	}
	var out []string
	for _, f := range files {
		out = append(out, recordProblems(schemas, f, []byte(readFile(t, f)))...)
	}
	t.Logf("%d compatibility records checked in %s", len(files), dir)
	return out
}

func TestRecordsMatchSchemas(t *testing.T) {
	schemas := loadSchemas(t)
	for _, p := range dirProblems(t, schemas, recordsDir) {
		t.Error(p)
	}
	t.Run("empty_dir_fails", func(t *testing.T) {
		got := dirProblems(t, schemas, t.TempDir())
		if len(got) == 0 || !strings.Contains(got[0], "no compatibility records found") {
			t.Fatalf("empty records dir passed: %v", got)
		}
	})
}

func TestRecordCheckCatchesViolations(t *testing.T) {
	schemas := loadSchemas(t)
	ex := func(name string) string { return readFile(t, filepath.Join(schemasDir, "examples", name)) }
	cases := []struct {
		name, file, text, want string
	}{
		{"harness_record", "claude-code-linux.json", ex("compat-harness.valid.json"), ""},
		{"api_record", "plain-api-linux.json", ex("compat-api.valid.json"), ""},
		{"stored_status", "claude-code-linux.json", ex("compat-harness.invalid.json"), "breaks compat-harness.schema.json"},
		{"third_provider", "plain-api-linux.json", ex("compat-api.invalid.json"), "breaks compat-api.schema.json"},
		{"wrong_file_name", "kimi-linux.json", ex("compat-harness.valid.json"), "file name must be claude-code-linux.json"},
		{"unknown_schema", "x.json", `{"schema":"crosslens.receipt/1"}`, "not a compatibility record schema"},
		{"not_json", "x.json", `{oops`, "does not parse"},
		{"unknown_field", "claude-code-linux.json",
			strings.Replace(ex("compat-harness.valid.json"), `"notes": []`, `"notes": [], "verified": true`, 1),
			"breaks compat-harness.schema.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := recordProblems(schemas, tc.file, []byte(tc.text))
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("good record flagged: %v", got)
				}
				return
			}
			if len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), tc.want) {
				t.Fatalf("problems %v, want one containing %q", got, tc.want)
			}
		})
	}
}
