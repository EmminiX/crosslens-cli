// Package skillcheck holds the checks for the skill bundle in skill/ and for the compatibility
// records in compat/records/. It has no non-test code: nothing here ships.
package skillcheck

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var (
	skillDir   = filepath.Join("..", "..", "skill")
	schemasDir = filepath.Join("..", "..", "schemas")
	recordsDir = filepath.Join("..", "..", "compat", "records")
	specPath   = filepath.Join("..", "..", "spec.md")
)

var spanRE = regexp.MustCompile("`([^`\n]+)`")

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// spans returns every inline code span of text, with the table escape \| undone.
func spans(text string) []string {
	var out []string
	for _, m := range spanRE.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.ReplaceAll(m[1], `\|`, `|`))
	}
	return out
}

// section returns the lines after the first line that starts with heading, up to the next line that
// starts with any of stops.
func section(text, heading string, stops ...string) string {
	var out []string
	in := false
	for _, l := range strings.Split(text, "\n") {
		if !in {
			in = strings.HasPrefix(l, heading)
			continue
		}
		for _, s := range stops {
			if strings.HasPrefix(l, s) {
				return strings.Join(out, "\n")
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// setProblems reports what is missing from have and what is extra in it, compared with want.
func setProblems(what string, have, want []string) []string {
	h, w := map[string]bool{}, map[string]bool{}
	for _, s := range have {
		h[s] = true
	}
	for _, s := range want {
		w[s] = true
	}
	var out []string
	for s := range w {
		if !h[s] {
			out = append(out, what+": missing "+s)
		}
	}
	for s := range h {
		if !w[s] {
			out = append(out, what+": unexpected "+s)
		}
	}
	sort.Strings(out)
	return out
}

func parseJSON(t *testing.T, b []byte) any {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// loadSchemas compiles every schema file, keyed by file stem (for example "compat-harness"). Every
// file is registered under its $id first, so a $ref between files never leaves the disk.
func loadSchemas(t *testing.T) map[string]*jsonschema.Schema {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(schemasDir, "*.schema.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no schema files in %s: %v", schemasDir, err)
	}
	c := jsonschema.NewCompiler()
	ids := map[string]string{}
	for _, f := range files {
		doc := parseJSON(t, []byte(readFile(t, f)))
		id := doc.(map[string]any)["$id"].(string)
		if err := c.AddResource(id, doc); err != nil {
			t.Fatal(err)
		}
		ids[strings.TrimSuffix(filepath.Base(f), ".schema.json")] = id
	}
	out := map[string]*jsonschema.Schema{}
	for stem, id := range ids {
		s, err := c.Compile(id)
		if err != nil {
			t.Fatalf("%s: %v", stem, err)
		}
		out[stem] = s
	}
	return out
}

// schemaEnum reads the enum of one property of a schema file, for example surface in compat-harness.
func schemaEnum(t *testing.T, stem, prop string) []string {
	t.Helper()
	var doc struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(schemasDir, stem+".schema.json"))), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Properties[prop].Enum
}
