package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var dir = filepath.Join("..", "..", "schemas")

// TestClosed subtest name -> schema file stem.
var closed = map[string]string{
	"finding": "finding", "receipt": "receipt", "assessment": "assessment", "envelope": "envelope",
	"report": "report", "compat_harness": "compat-harness", "compat_api": "compat-api",
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parse(t *testing.T, b []byte) any {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// compile loads every schema file under its $id first, so a $ref between files never leaves the disk.
func compile(t *testing.T, stem string) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	files, _ := filepath.Glob(filepath.Join(dir, "*.schema.json"))
	var id string
	for _, f := range files {
		doc := parse(t, read(t, f))
		u := doc.(map[string]any)["$id"].(string)
		if err := c.AddResource(u, doc); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == stem+".schema.json" {
			id = u
		}
	}
	s, err := c.Compile(id)
	if err != nil {
		t.Fatalf("%s: %v", stem, err)
	}
	return s
}

// objectPaths lists the path of every JSON object in v, the root included.
func objectPaths(v any, p []any) [][]any {
	var out [][]any
	switch x := v.(type) {
	case map[string]any:
		out = append(out, append([]any(nil), p...))
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, objectPaths(x[k], append(append([]any(nil), p...), k))...)
		}
	case []any:
		for i, e := range x {
			out = append(out, objectPaths(e, append(append([]any(nil), p...), i))...)
		}
	}
	return out
}

// plant puts one unknown field into the object at path p of doc.
func plant(doc any, p []any) {
	cur := doc
	for _, step := range p {
		switch s := step.(type) {
		case string:
			cur = cur.(map[string]any)[s]
		case int:
			cur = cur.([]any)[s]
		}
	}
	cur.(map[string]any)["zz_unknown_field"] = "x"
}

// openObjects returns the JSON pointer of every schema object that lists properties but does not
// set additionalProperties to false. The branches of if, then, else and not only add constraints to
// an enclosing object that is closed itself, so they are not walked.
func openObjects(v any, p string) []string {
	var out []string
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["properties"]; ok && x["additionalProperties"] != false {
			out = append(out, p)
		}
		for k, e := range x {
			if k == "if" || k == "then" || k == "else" || k == "not" {
				continue
			}
			out = append(out, openObjects(e, p+"/"+k)...)
		}
	case []any:
		for i, e := range x {
			out = append(out, openObjects(e, fmt.Sprintf("%s/%d", p, i))...)
		}
	}
	sort.Strings(out)
	return out
}

func TestClosed(t *testing.T) {
	for name, stem := range closed {
		t.Run(name, func(t *testing.T) {
			s := compile(t, stem)
			raw := read(t, filepath.Join(dir, "examples", stem+".valid.json"))
			if err := s.Validate(parse(t, raw)); err != nil {
				t.Fatalf("the valid example is rejected: %v", err)
			}
			paths := objectPaths(parse(t, raw), nil)
			if len(paths) == 0 {
				t.Fatal("the valid example holds no object")
			}
			for _, p := range paths {
				doc := parse(t, raw)
				plant(doc, p)
				if s.Validate(doc) == nil {
					t.Errorf("an unknown field at %v is accepted", p)
				}
			}
		})
	}
}

func TestEveryObjectSchemaIsClosed(t *testing.T) {
	for _, stem := range closed {
		doc := parse(t, read(t, filepath.Join(dir, stem+".schema.json")))
		if open := openObjects(doc, ""); len(open) > 0 {
			t.Errorf("%s: schema objects with properties and no additionalProperties false: %s", stem, strings.Join(open, " "))
		}
	}
	// A planted open object is reported, a closed one is not.
	var planted any
	_ = json.Unmarshal([]byte(`{"properties":{"a":{"properties":{},"additionalProperties":false}}}`), &planted)
	if got := openObjects(planted, ""); len(got) != 1 || got[0] != "" {
		t.Fatalf("the helper missed a planted open object: %v", got)
	}
}

func TestSchemaFilesCompileAndABrokenOneDoesNot(t *testing.T) {
	for _, stem := range closed {
		compile(t, stem)
	}
	c := jsonschema.NewCompiler()
	var broken any
	_ = json.Unmarshal([]byte(`{"type":"strng"}`), &broken)
	if err := c.AddResource("https://example.invalid/broken.json", broken); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Compile("https://example.invalid/broken.json"); err == nil {
		t.Fatal("a schema with an unknown type compiled")
	}
}

func TestExamples(t *testing.T) {
	var idx struct {
		Cases []struct {
			Schema, Example string
			Valid           bool
		}
	}
	if err := json.Unmarshal(read(t, filepath.Join(dir, "examples", "index.json")), &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Cases) != 2*len(closed) {
		t.Fatalf("want a valid and an invalid example per schema, got %d cases", len(idx.Cases))
	}
	for _, c := range idx.Cases {
		s := compile(t, strings.TrimSuffix(c.Schema, ".schema.json"))
		err := s.Validate(parse(t, read(t, filepath.Join(dir, "examples", c.Example))))
		if c.Valid && err != nil {
			t.Errorf("%s: want valid, got %v", c.Example, err)
		}
		if !c.Valid && err == nil {
			t.Errorf("%s: want invalid, was accepted", c.Example)
		}
	}
}

// set writes one field into the object at path p of doc.
func set(doc any, p []any, key string, val any) {
	cur := doc
	for _, step := range p {
		switch s := step.(type) {
		case string:
			cur = cur.(map[string]any)[s]
		case int:
			cur = cur.([]any)[s]
		}
	}
	cur.(map[string]any)[key] = val
}

// The path rule is written without lookahead so the Go validator can compile it: nothing absolute,
// no ".." segment, not empty.
func TestPathRule(t *testing.T) {
	up := ".." // built, so the leak check does not read the planted paths as a real one
	bad := []string{"", "/abs/file", up + "/x", "a/" + up + "/b", "a/" + up, up}
	good := []string{"a.go", "a/b.go", "..x", "a/.b", "a/b..c", "a/..b/c", "./a"}
	for _, stem := range []string{"receipt", "finding"} {
		s := compile(t, stem)
		raw := read(t, filepath.Join(dir, "examples", stem+".valid.json"))
		n := 0
		for _, p := range objectPaths(parse(t, raw), nil) {
			var holder map[string]any
			doc := parse(t, raw)
			cur := doc
			for _, step := range p {
				switch x := step.(type) {
				case string:
					cur = cur.(map[string]any)[x]
				case int:
					cur = cur.([]any)[x]
				}
			}
			holder = cur.(map[string]any)
			if _, ok := holder["path"].(string); !ok {
				continue
			}
			n++
			for _, v := range bad {
				d := parse(t, raw)
				set(d, p, "path", v)
				if s.Validate(d) == nil {
					t.Errorf("%s %v: path %q is accepted", stem, p, v)
				}
			}
			for _, v := range good {
				d := parse(t, raw)
				set(d, p, "path", v)
				if err := s.Validate(d); err != nil {
					t.Errorf("%s %v: path %q is rejected: %v", stem, p, v, err)
				}
			}
		}
		if n == 0 {
			t.Fatalf("%s: the valid example holds no path field", stem)
		}
	}
}
