package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Round 5: no gate trusts a binary it did not just build. These tests use the real Go toolchain on
// a small module, because the point is what really gets compiled.

// realGateRepo is a gateRepo whose tools/leakcheck is the given main.go in a module of its own, with
// one gate, zz.sh, that runs the built tool and expects it to print want.
func realGateRepo(t *testing.T, mainSrc, want string) string {
	t.Helper()
	body := `expect_rc 0 "$LEAKCHECK"` + "\n" + `expect_eq "$(cat "$WORK/out")" ` + want + ` "behaviour"` + "\n"
	return realGateBody(t, mainSrc, body)
}

// realGateBody is realGateRepo with the gate body given in full.
func realGateBody(t *testing.T, mainSrc, body string) string {
	t.Helper()
	dir := gateRepo(t, body)
	mod, _ := os.ReadFile(filepath.Join(absRoot, "go.mod"))
	ver := ""
	for _, ln := range strings.Split(string(mod), "\n") {
		if v, ok := strings.CutPrefix(ln, "go "); ok {
			ver = v
		}
	}
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.test/m\n\ngo "+ver+"\n")
	writeFile(t, filepath.Join(dir, "tools/leakcheck/main.go"), mainSrc)
	return dir
}

// runZZ runs the gate directly with a private TMPDIR and reports whether the gate left anything in it.
func runZZ(t *testing.T, dir string, env ...string) (int, string) {
	t.Helper()
	tmp := t.TempDir()
	rc, out := bashIn(dir, append([]string{"TMPDIR=" + tmp, "CROSSLENS_MILESTONE=m0"}, env...), "bash", "acceptance/zz.sh")
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("the run left temporary files behind: %v", left)
	}
	return rc, out
}

const printOne = "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"one\") }\n"

// A: a source changed after a successful run is what the next run tests.
func TestReview3_A(t *testing.T) {
	dir := realGateRepo(t, printOne, "one")
	if rc, out := runZZ(t, dir); rc != 0 {
		t.Fatalf("first run: %d %s", rc, out)
	}
	writeFile(t, filepath.Join(dir, "tools/leakcheck/main.go"), strings.Replace(printOne, "one", "two", 1))
	if rc, out := runZZ(t, dir); rc != 1 || !strings.Contains(out, "got 'two'") {
		t.Errorf("the new behaviour must be the one tested: %d %s", rc, out)
	}
}

// B: a symlinked source file whose target changes.
func TestReview3_B(t *testing.T) {
	src := "package main\nimport \"fmt\"\nfunc main() { fmt.Println(msg()) }\n"
	dir := realGateRepo(t, src, "one")
	outside := filepath.Join(t.TempDir(), "msg.go")
	writeFile(t, outside, "package main\nfunc msg() string { return \"one\" }\n")
	if err := os.Symlink(outside, filepath.Join(dir, "tools/leakcheck/msg.go")); err != nil {
		t.Fatal(err)
	}
	if rc, out := runZZ(t, dir); rc != 0 {
		t.Fatalf("first run: %d %s", rc, out)
	}
	writeFile(t, outside, "package main\nfunc msg() string { return \"two\" }\n")
	if rc, out := runZZ(t, dir); rc != 1 || !strings.Contains(out, "got 'two'") {
		t.Errorf("a changed link target must be what is tested: %d %s", rc, out)
	}
}

// C: an imported local package outside tools/, cmd/ and internal/.
func TestReview3_C(t *testing.T) {
	src := "package main\nimport (\n\t\"fmt\"\n\t\"example.test/m/pkg/msg\"\n)\nfunc main() { fmt.Println(msg.Msg) }\n"
	dir := realGateRepo(t, src, "one")
	lib := filepath.Join(dir, "pkg/msg/msg.go")
	writeFile(t, lib, "package msg\nconst Msg = \"one\"\n")
	if rc, out := runZZ(t, dir); rc != 0 {
		t.Fatalf("first run: %d %s", rc, out)
	}
	writeFile(t, lib, "package msg\nconst Msg = \"two\"\n")
	if rc, out := runZZ(t, dir); rc != 1 || !strings.Contains(out, "got 'two'") {
		t.Errorf("a changed imported package must be what is tested: %d %s", rc, out)
	}
}

// D: a file embedded with go:embed.
func TestReview3_D(t *testing.T) {
	src := "package main\nimport (\n\t_ \"embed\"\n\t\"fmt\"\n)\n//go:embed msg.txt\nvar msg string\nfunc main() { fmt.Print(msg) }\n"
	dir := realGateRepo(t, src, "one")
	txt := filepath.Join(dir, "tools/leakcheck/msg.txt")
	writeFile(t, txt, "one\n")
	if rc, out := runZZ(t, dir); rc != 0 {
		t.Fatalf("first run: %d %s", rc, out)
	}
	writeFile(t, txt, "two\n")
	if rc, out := runZZ(t, dir); rc != 1 || !strings.Contains(out, "got 'two'") {
		t.Errorf("a changed embedded file must be what is tested: %d %s", rc, out)
	}
}

// E: a test that writes a .go file while it runs makes the gate fail and counts the path.
func TestReview3_E(t *testing.T) {
	dir := realGateRepo(t, printOne, "one")
	writeFile(t, filepath.Join(dir, "tools/leakcheck/gen_test.go"), `package main

import (
	"os"
	"testing"
)

func TestGen(t *testing.T) {
	if os.Getenv("ZZ_WRITE") != "" {
		os.WriteFile("zz_gen.go", []byte("package main\nfunc init() {}\n"), 0o644)
	}
}
`)
	if rc, out := runZZ(t, dir); rc != 0 {
		t.Fatalf("a test that writes nothing: %d %s", rc, out)
	}
	rc, out := runZZ(t, dir, "ZZ_WRITE=1")
	if rc != 5 || !strings.Contains(out, "tree changed") || !strings.Contains(out, "1 path(s) differ") {
		t.Errorf("a test that writes a source must fail the build and count it: %d %s", rc, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "tools/leakcheck/zz_gen.go")); err != nil {
		t.Errorf("the probe did not write the file: %v", err)
	}
}

// F: a stale or hostile binary in bin/, and a tool variable pointing at it, are ignored.
func TestReview3_F(t *testing.T) {
	dir := realGateRepo(t, printOne, "one")
	hostile := filepath.Join(dir, "bin/leakcheck")
	writeFile(t, hostile, "#!/bin/sh\necho hostile\n")
	writeFile(t, filepath.Join(dir, "bin/.digest"), "anything\n")
	if err := os.Chmod(hostile, 0o755); err != nil {
		t.Fatal(err)
	}
	if rc, out := runZZ(t, dir); rc != 0 {
		t.Errorf("bin/ must not be read: %d %s", rc, out)
	}
	if rc, out := runZZ(t, dir, "LEAKCHECK="+hostile); rc != 0 {
		t.Errorf("a tool variable naming bin/ must be ignored: %d %s", rc, out)
	}
}

// G: prove-gates.sh with no argument, and with a gate that does not exist.
func TestReview3_G(t *testing.T) {
	for name, args := range map[string][]string{
		"no-argument":  {"acceptance/prove-gates.sh"},
		"unknown-gate": {"acceptance/prove-gates.sh", "nosuchgate"},
	} {
		rc, out := bashIn(absRoot, nil, "bash", args...)
		want := "usage: prove-gates.sh"
		if name == "unknown-gate" {
			want = "no gate file"
		}
		if rc == 0 || !strings.Contains(out, want) {
			t.Errorf("%s: want a non-zero exit and %q, got %d\n%s", name, want, rc, out)
		}
	}
}
