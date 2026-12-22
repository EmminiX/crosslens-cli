package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("..", "..", "schemas", "examples", "envelope.valid.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	put := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	type result struct {
		Valid  bool
		Errors []struct{ Code, Path, Rule string }
	}
	check := func(path string, rc int, valid bool, code string) {
		t.Helper()
		got, out, errs := do("validate", path)
		if got != rc {
			t.Fatalf("exit %d, want %d (stderr %q)", got, rc, errs)
		}
		if rc == exitInput {
			if out != "" || errs == "" {
				t.Errorf("an unreadable file must print nothing on stdout and a reason on stderr, got %q and %q", out, errs)
			}
			return
		}
		var r result
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatalf("stdout is not JSON: %q", out)
		}
		if r.Valid != valid || (code == "") != (len(r.Errors) == 0) || (code != "" && r.Errors[0].Code != code) {
			t.Errorf("got %+v, want valid=%v code=%q", r, valid, code)
		}
	}
	check(put("good.json", string(good)), exitOK, true, "")
	check(put("bad.json", strings.Replace(string(good), `"pass": "A"`, `"pass": "A", "note": "x"`, 1)), exitValidation, false, "schema")
	check(put("tool.json", strings.Replace(string(good), `"standard":`, `"fingerprint": "ab", "standard":`, 1)), exitValidation, false, "tool-only-field")
	check(put("cut.json", string(good)[:100]), exitValidation, false, "schema")
	// Valid JSON whose top level is not an object breaks the schema: exit 5, never a crash.
	for name, body := range map[string]string{"array": `[]`, "null": `null`, "number": `1`, "string": `"x"`} {
		check(put("top-"+name+".json", body), exitValidation, false, "schema")
	}
	check(filepath.Join(dir, "missing.json"), exitInput, false, "")
	check(dir, exitInput, false, "")
	// Test empty path
	check("", exitInput, false, "")
}

func TestValidateEmptyAndMissingPath(t *testing.T) {
	// Test empty path
	rc, out, errs := do("validate", "")
	if rc != exitInput {
		t.Fatalf("empty path: exit %d, want %d", rc, exitInput)
	}
	if out != "" {
		t.Errorf("empty path: stdout should be empty, got %q", out)
	}
	if !strings.Contains(errs, "no file given") {
		t.Errorf("empty path: stderr should contain 'no file given', got %q", errs)
	}

	// Test missing file
	rc, out, errs = do("validate", "nonexistent.json")
	if rc != exitInput {
		t.Fatalf("missing file: exit %d, want %d", rc, exitInput)
	}
	if out != "" {
		t.Errorf("missing file: stdout should be empty, got %q", out)
	}
	if !strings.Contains(errs, `"nonexistent.json"`) {
		t.Errorf("missing file: stderr should contain the path in quotes, got %q", errs)
	}
	if !strings.Contains(errs, "no such file") {
		t.Errorf("missing file: stderr should contain 'no such file', got %q", errs)
	}
}
