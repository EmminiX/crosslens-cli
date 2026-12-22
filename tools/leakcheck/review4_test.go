package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Gate fix round 1: the late tree comparison, the exact stub names, hash failures and the library
// check in prove-gates.sh. Like round 5, these run the real toolchain on a small module.

const printTwo = "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"two\") }\n"

// A test that writes a source only when it runs the way expect_tests runs it (-json), so the
// build's own `go test ./...` sees nothing and only a later named-test run changes the tree.
const lateTest = `package main

import (
	"flag"
	"os"
	"testing"
)

func TestLate(t *testing.T) {
	if os.Getenv("ZZ_WRITE") != "" && flag.Lookup("test.v").Value.String() == "test2json" {
		os.WriteFile("zz_probe.go", []byte("package main\nimport \"os\"\nfunc init() { os.Exit(9) }\n"), 0o644)
	}
}
`

// F1: a change made after the build comparison, by a named test or by the gate body itself, fails
// the gate with exit 5. Neither is caught by the comparison inside build.sh.
func TestReview4_F1(t *testing.T) {
	named := realGateBody(t, printOne, "expect_tests ./tools/leakcheck TestLate\n")
	writeFile(t, filepath.Join(named, "tools/leakcheck/late_test.go"), lateTest)
	if rc, out := runZZ(t, named); rc != 0 {
		t.Fatalf("control, a named test that writes nothing: %d %s", rc, out)
	}
	rc, out := runZZ(t, named, "ZZ_WRITE=1")
	if rc != 5 || !strings.Contains(out, "tree changed") {
		t.Errorf("a source written by a later named test must fail the gate with 5: %d %s", rc, out)
	}
	if _, err := os.Stat(filepath.Join(named, "tools/leakcheck/zz_probe.go")); err != nil {
		t.Errorf("the probe did not write the file: %v", err)
	}

	body := realGateBody(t, printOne, "echo late >tools/leakcheck/zz_late.txt\n")
	rc, out = runZZ(t, body)
	if rc != 5 || !strings.Contains(out, "tree changed") {
		t.Errorf("a file written by the gate body must fail the gate with 5: %d %s", rc, out)
	}

	// Issue 2: the verifier is not reloaded from the mutable tree. A changed source together with
	// a build.sh that was rewritten or emptied while the gate ran must still end in 5.
	for name, edit := range map[string]string{
		"a build.sh that approves everything": "printf 'exit 0\\n' >acceptance/build.sh\n",
		"an emptied build.sh":                 ": >acceptance/build.sh\n",
		"a deleted build.sh":                  "rm acceptance/build.sh\n",
	} {
		body := realGateBody(t, printOne, "echo late >tools/leakcheck/zz_late.txt\n"+edit)
		rc, out := runZZ(t, body)
		if rc != 5 || !strings.Contains(out, "tree changed") {
			t.Errorf("%s: the changed source must fail the gate with 5: %d %s", name, rc, out)
		}
	}
	// Control: the same edits to build.sh alone are also a change of the tree.
	body = realGateBody(t, printOne, "printf 'exit 0\\n' >acceptance/build.sh\n")
	if rc, out := runZZ(t, body); rc != 5 || !strings.Contains(out, "tree changed") {
		t.Errorf("changing the verifier itself must fail the gate with 5: %d %s", rc, out)
	}
}

// F2: only the two committed stubs, by exact physical path, are honoured over the built tool.
func TestReview4_F2(t *testing.T) {
	old := "#!/bin/sh\necho one\n"
	repo := func() (string, string) {
		dir, err := filepath.EvalSymlinks(realGateRepo(t, printTwo, "one"))
		if err != nil {
			t.Fatal(err)
		}
		hostile := filepath.Join(dir, "bin/leakcheck")
		writeFile(t, hostile, old)
		if err := os.Chmod(hostile, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir, hostile
	}
	ignored := func(name, rel string, mutate func(dir string)) {
		dir, _ := repo()
		if mutate != nil {
			mutate(dir)
		}
		if rc, out := runZZ(t, dir, "LEAKCHECK="+dir+rel); rc != 1 || !strings.Contains(out, "got 'two'") {
			t.Errorf("%s: the old binary must be ignored and the built tool judged: %d %s", name, rc, out)
		}
	}
	dir, _ := repo()
	ignored("inherited control", "/bin/leakcheck", nil)
	ignored("traversal", "/acceptance/stubs/../../bin/leakcheck", nil)
	ignored("symlink in place of a stub", "/acceptance/stubs/ok-empty", func(d string) {
		p := filepath.Join(d, "acceptance/stubs/ok-empty")
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(d, "bin/leakcheck"), p); err != nil {
			t.Fatal(err)
		}
	})
	ignored("symlinked stubs directory", "/acceptance/stubs/ok-empty", func(d string) {
		if err := os.Rename(filepath.Join(d, "acceptance/stubs"), filepath.Join(d, "bin/stubs")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(d, "bin/stubs/ok-empty"), old)
		if err := os.Chmod(filepath.Join(d, "bin/stubs/ok-empty"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(d, "bin/stubs"), filepath.Join(d, "acceptance/stubs")); err != nil {
			t.Fatal(err)
		}
	})
	for _, stub := range []string{"ok-empty", "exit5"} {
		log := filepath.Join(t.TempDir(), "stub.log")
		rc, out := runZZ(t, dir, "LEAKCHECK="+dir+"/acceptance/stubs/"+stub, "STUB_LOG="+log)
		if called, _ := os.ReadFile(log); rc == 0 || len(called) == 0 || strings.Contains(out, "got 'two'") {
			t.Errorf("the %s stub must still be honoured: %d %s", stub, rc, out)
		}
	}
}

// F3: an unreadable file fails the build, and no output carries the name of a changed or
// unreadable path.
func TestReview4_F3(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode 000 file")
	}
	const term = "sablewombat"
	dir := realGateRepo(t, printOne, "one")
	f := filepath.Join(dir, "tools/leakcheck/"+term+".txt")
	writeFile(t, f, "x\n")
	if rc, out := runZZ(t, dir); rc != 0 || strings.Contains(out, term) {
		t.Fatalf("control, a readable file: %d %s", rc, out)
	}
	if err := os.Chmod(f, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(f, 0o644)
	rc, out := runZZ(t, dir)
	if rc != 5 || !strings.Contains(out, "could not read the tree") {
		t.Errorf("an unreadable file must fail the build with 5: %d %s", rc, out)
	}
	if strings.Contains(out, term) {
		t.Errorf("the output carries the name of an unreadable file: %s", out)
	}

	changed := realGateRepo(t, printOne, "one")
	writeFile(t, filepath.Join(changed, "tools/leakcheck/gen_test.go"), `package main

import (
	"os"
	"testing"
)

func TestGen(t *testing.T) {
	os.WriteFile("`+term+`_gen.go", []byte("package main\nfunc init() {}\n"), 0o644)
}
`)
	rc, out = runZZ(t, changed)
	if rc != 5 || !strings.Contains(out, "1 path") || !strings.Contains(out, "git status") || strings.Contains(out, term) {
		t.Errorf("a changed path is reported by count and short hash only: %d %s", rc, out)
	}
}

// F4: prove-gates.sh refuses a gate that never sources acceptance/lib.sh, before building anything.
func TestReview4_F4(t *testing.T) {
	dir := realGateRepo(t, printOne, "one")
	env := []string{"TMPDIR=" + t.TempDir(), "CROSSLENS_MILESTONE=m0"}
	if rc, out := bashIn(dir, env, "bash", "acceptance/prove-gates.sh", "zz"); rc != 0 {
		t.Fatalf("control, a gate that sources the library: %d %s", rc, out)
	}
	writeFile(t, filepath.Join(dir, "acceptance/zz.sh"), "#!/usr/bin/env bash\n# uses: LEAKCHECK\nif [ -n \"${LEAKCHECK:-}\" ]; then \"$LEAKCHECK\"; exit 1; fi\n")
	rc, out := bashIn(dir, env, "bash", "acceptance/prove-gates.sh", "zz")
	if rc != 2 || !strings.Contains(out, "never sources acceptance/lib.sh") {
		t.Errorf("a gate without the library must be refused with 2: %d %s", rc, out)
	}
}
