package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sourceDirs are the repo trees the crosslens binary is built from; the
// generated tool builds ./cmd/... at runtime, so a scratch repo needs them.
var sourceDirs = []string{"cmd", "compat", "internal", "schemas", "skill"}

// tempRepo copies the files and source trees gen-notices needs into an
// isolated directory and builds the tool, so no test ever writes under the
// repo root. Returns the scratch directory (its own go.mod makes it the
// tool's repo root) and the built binary.
func tempRepo(t *testing.T, files ...string) (string, string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("failed to get repo root: %v", err)
	}
	dir := t.TempDir()
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), data, 0o644); err != nil {
			t.Fatalf("copy %s: %v", f, err)
		}
	}
	var copyDir func(src, dst string)
	copyDir = func(src, dst string) {
		t.Helper()
		entries, err := os.ReadDir(src)
		if err != nil {
			t.Fatalf("read dir %s: %v", src, err)
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dst, err)
		}
		for _, e := range entries {
			s, d := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
			if e.IsDir() {
				copyDir(s, d)
				continue
			}
			data, err := os.ReadFile(s)
			if err != nil {
				t.Fatalf("read %s: %v", s, err)
			}
			if err := os.WriteFile(d, data, 0o644); err != nil {
				t.Fatalf("copy %s: %v", s, err)
			}
		}
	}
	for _, d := range sourceDirs {
		copyDir(filepath.Join(root, d), filepath.Join(dir, d))
	}
	bin := filepath.Join(dir, "gen-notices")
	build := exec.Command("go", "build", "-o", bin, "./tools/gen-notices")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build gen-notices: %v\n%s", err, out)
	}
	return dir, bin
}

func TestGenerateNotices(t *testing.T) {
	dir, bin := tempRepo(t, "go.mod", "go.sum", "THIRD_PARTY.md", "THIRD_PARTY_NOTICES")

	cmd := exec.Command(bin)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gen_notices failed: %v\noutput: %s", err, string(output))
	}

	content, err := os.ReadFile(filepath.Join(dir, "THIRD_PARTY_NOTICES"))
	if err != nil {
		t.Fatalf("failed to read THIRD_PARTY_NOTICES: %v", err)
	}

	contentStr := string(content)
	if !strings.Contains(contentStr, "# Third-Party Notices") {
		t.Error("THIRD_PARTY_NOTICES does not contain expected header")
	}
	if !strings.Contains(contentStr, "Direct Dependencies") {
		t.Error("THIRD_PARTY_NOTICES does not contain Direct Dependencies section")
	}
	if !strings.Contains(contentStr, "Indirect Dependencies") {
		t.Error("THIRD_PARTY_NOTICES does not contain Indirect Dependencies section")
	}
	// The notices must list what the built binary links, not every module in
	// the module graph: golang.org/x/tools is not linked into the crosslens
	// binary, so it must not appear (crosslens issue #80 finding 2).
	for _, phantom := range []string{"golang.org/x/tools", "golang.org/x/mod", "golang.org/x/sync", "github.com/dlclark/regexp2"} {
		if strings.Contains(contentStr, phantom) {
			t.Errorf("THIRD_PARTY_NOTICES names %s, which is not linked into the binary", phantom)
		}
	}
	// What the binary links must be present.
	for _, linked := range []string{"github.com/santhosh-tekuri/jsonschema/v6", "golang.org/x/text"} {
		if !strings.Contains(contentStr, linked) {
			t.Errorf("THIRD_PARTY_NOTICES omits %s, which is linked into the binary", linked)
		}
	}
}

// TestGetDirectDependenciesSkipsBlockIndirect plants a go.mod whose block-form
// require ( ... ) marks a module // indirect and expects it NOT counted as
// direct (crosslens issue #80 finding 3).
func TestGetDirectDependenciesSkipsBlockIndirect(t *testing.T) {
	dir := t.TempDir()
	goMod := `module github.com/EmminiX/crosslens-cli

go 1.26.6

require (
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	golang.org/x/text v0.43.0
)

require (
	golang.org/x/tools v0.51.0 // indirect
)
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("failed to plant go.mod: %v", err)
	}

	direct, err := getDirectDependencies(dir)
	if err != nil {
		t.Fatalf("getDirectDependencies: %v", err)
	}
	for _, dep := range direct {
		if dep == "golang.org/x/tools" {
			t.Fatalf("block-form // indirect require counted as direct: %v", direct)
		}
	}
	for _, want := range []string{"github.com/santhosh-tekuri/jsonschema/v6", "golang.org/x/text"} {
		found := false
		for _, dep := range direct {
			if dep == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("direct dependency %s missing from %v", want, direct)
		}
	}
}

func TestCheckDependencies(t *testing.T) {
	dir, bin := tempRepo(t, "go.mod", "go.sum", "THIRD_PARTY.md", "THIRD_PARTY_NOTICES")

	cmd := exec.Command(bin, "--check")
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Check should pass for current repository state: %v\noutput: %s", err, string(output))
	}
}

func TestCheckFailsOnMissingDependencyEntry(t *testing.T) {
	dir, bin := tempRepo(t, "go.mod", "go.sum", "THIRD_PARTY.md")

	thirdPartyPath := filepath.Join(dir, "THIRD_PARTY.md")
	orig, err := os.ReadFile(thirdPartyPath)
	if err != nil {
		t.Fatalf("failed to read THIRD_PARTY.md: %v", err)
	}

	var kept []string
	for _, line := range strings.Split(string(orig), "\n") {
		if strings.HasPrefix(line, "| github.com/santhosh-tekuri/jsonschema/v6 | https:") {
			continue
		}
		kept = append(kept, line)
	}
	if err := os.WriteFile(thirdPartyPath, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatalf("failed to plant missing entry: %v", err)
	}

	cmd := exec.Command(bin, "--check")
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("--check exited 0 with a planted missing dependency entry; want 1\noutput: %s", string(output))
	}
}

func TestCheckFailsOnStaleNotices(t *testing.T) {
	dir, bin := tempRepo(t, "go.mod", "go.sum", "THIRD_PARTY.md", "THIRD_PARTY_NOTICES")

	noticesPath := filepath.Join(dir, "THIRD_PARTY_NOTICES")
	content, err := os.ReadFile(noticesPath)
	if err != nil {
		t.Fatalf("failed to read THIRD_PARTY_NOTICES: %v", err)
	}
	if !strings.Contains(string(content), "v6.0.3") {
		t.Fatalf("fixture THIRD_PARTY_NOTICES lacks expected version v6.0.3")
	}
	stale := strings.Replace(string(content), "v6.0.3", "v9.9.9", 1)
	if err := os.WriteFile(noticesPath, []byte(stale), 0o644); err != nil {
		t.Fatalf("failed to plant stale version: %v", err)
	}

	cmd := exec.Command(bin, "--check")
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("--check exited 0 with a planted stale THIRD_PARTY_NOTICES; want 1\noutput: %s", string(output))
	}
	if !strings.Contains(string(output), "THIRD_PARTY_NOTICES") {
		t.Fatalf("--check failure should name THIRD_PARTY_NOTICES\noutput: %s", string(output))
	}
}

// tempModule plants a throwaway module: a go.mod that requires a local module
// under dep/ (a replace, so no network), a tiny cmd, and the THIRD_PARTY.md row
// naming that dependency. It is its own repo root, so nothing here touches the
// real tree.
func tempModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	write("go.mod", `module example.com/fixture

go 1.26

require example.com/dep v0.0.0

replace example.com/dep => ./dep
`)
	write("dep/go.mod", "module example.com/dep\n\ngo 1.26\n")
	write("dep/dep.go", "package dep\n\n// Name is the fixture dependency.\nfunc Name() string { return \"dep\" }\n")
	write("cmd/app/main.go", "package main\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/dep\"\n)\n\nfunc main() { fmt.Println(dep.Name()) }\n")
	write("THIRD_PARTY.md", `# Third-party material

| Name | Source | Version | Licence | Digest | Used for |
|---|---|---|---|---|---|
| example.com/dep | https://example.com/dep | v0.0.0 | MIT | none, not vendored | the fixture |
`)
	return dir
}

// genNotices runs the generator once in dir so a later --check has a matching
// THIRD_PARTY_NOTICES to compare against.
func genNotices(t *testing.T, dir string) {
	t.Helper()
	var out, errb strings.Builder
	if got := inDir(t, dir, func() int { return run(nil, &out, &errb) }); got != 0 {
		t.Fatalf("generate: exit %d, want 0\nstdout: %s\nstderr: %s", got, out.String(), errb.String())
	}
}

// inDir runs fn with dir as the working directory.
func inDir(t *testing.T, dir string, fn func() int) int {
	t.Helper()
	t.Chdir(dir)
	return fn()
}

// TestRunCheckPassesOnKnownGoodFixture is the control: on a fixture whose
// THIRD_PARTY.md and THIRD_PARTY_NOTICES both match the binary, --check exits 0.
func TestRunCheckPassesOnKnownGoodFixture(t *testing.T) {
	dir := tempModule(t)
	genNotices(t, dir)

	var out, errb strings.Builder
	code := inDir(t, dir, func() int { return run([]string{"--check"}, &out, &errb) })
	if code != 0 {
		t.Fatalf("--check on a good fixture: exit %d, want 0\nstdout: %s\nstderr: %s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "All dependencies have entries in THIRD_PARTY.md") {
		t.Fatalf("--check stdout should confirm the gate passed\nstdout: %s", out.String())
	}
}

// TestRunCheckFailsOnMissingDependencyEntry removes the row for a direct
// dependency from THIRD_PARTY.md and asserts the --check gate exits 1 and names
// it. Without the gate this test is green on a repo that has the dependency
// and no entry for it.
func TestRunCheckFailsOnMissingDependencyEntry(t *testing.T) {
	dir := tempModule(t)
	genNotices(t, dir)

	thirdPartyPath := filepath.Join(dir, "THIRD_PARTY.md")
	orig, err := os.ReadFile(thirdPartyPath)
	if err != nil {
		t.Fatalf("read THIRD_PARTY.md: %v", err)
	}
	var kept []string
	for _, line := range strings.Split(string(orig), "\n") {
		if strings.HasPrefix(line, "| example.com/dep ") {
			continue
		}
		kept = append(kept, line)
	}
	if err := os.WriteFile(thirdPartyPath, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatalf("plant missing entry: %v", err)
	}

	var out, errb strings.Builder
	code := inDir(t, dir, func() int { return run([]string{"--check"}, &out, &errb) })
	if code != 1 {
		t.Fatalf("--check with a dependency missing from THIRD_PARTY.md: exit %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "Missing entries in THIRD_PARTY.md") || !strings.Contains(errb.String(), "example.com/dep") {
		t.Fatalf("--check should name the missing dependency\nstderr: %s", errb.String())
	}
}

// TestRunCheckFailsOnStaleNotices edits the committed THIRD_PARTY_NOTICES so it
// no longer matches the generated text and asserts the gate exits 1.
func TestRunCheckFailsOnStaleNotices(t *testing.T) {
	dir := tempModule(t)
	genNotices(t, dir)

	noticesPath := filepath.Join(dir, "THIRD_PARTY_NOTICES")
	content, err := os.ReadFile(noticesPath)
	if err != nil {
		t.Fatalf("read THIRD_PARTY_NOTICES: %v", err)
	}
	if !strings.Contains(string(content), "v0.0.0") {
		t.Fatalf("fixture THIRD_PARTY_NOTICES lacks the dependency version\n%s", content)
	}
	stale := strings.Replace(string(content), "v0.0.0", "v9.9.9", 1)
	if err := os.WriteFile(noticesPath, []byte(stale), 0o644); err != nil {
		t.Fatalf("plant stale notices: %v", err)
	}

	var out, errb strings.Builder
	code := inDir(t, dir, func() int { return run([]string{"--check"}, &out, &errb) })
	if code != 1 {
		t.Fatalf("--check with a stale THIRD_PARTY_NOTICES: exit %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "THIRD_PARTY_NOTICES is stale") {
		t.Fatalf("--check should report the notices as stale\nstderr: %s", errb.String())
	}
}

// TestRunFailsWithoutGoMod asserts the gate exits 1 rather than passing when
// there is no go.mod above the working directory.
func TestRunFailsWithoutGoMod(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "THIRD_PARTY.md"), []byte("| Name |\n|---|\n"), 0o644); err != nil {
		t.Fatalf("write THIRD_PARTY.md: %v", err)
	}

	var out, errb strings.Builder
	code := inDir(t, dir, func() int { return run([]string{"--check"}, &out, &errb) })
	if code != 1 {
		t.Fatalf("--check with no go.mod: exit %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "go.mod not found") {
		t.Fatalf("--check should report the missing go.mod\nstderr: %s", errb.String())
	}
}

// TestRunRejectsUnknownFlag keeps the exit code for a bad invocation at 2.
func TestRunRejectsUnknownFlag(t *testing.T) {
	var out, errb strings.Builder
	if code := run([]string{"--not-a-flag"}, &out, &errb); code != 2 {
		t.Fatalf("unknown flag: exit %d, want 2", code)
	}
}

// TestRunReportsUnusableModule covers the two ways getDependencies refuses to
// produce a dependency list: a tree that does not build, and a binary that
// links nothing.
func TestRunReportsUnusableModule(t *testing.T) {
	for _, tc := range []struct {
		name, main, want string
	}{
		{"does not build", "package main\n\nfunc main() { undefined() }\n", "go build ./cmd/... failed"},
		{"links nothing", "package main\n\nfunc main() {}\n", "reported no dependencies"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/bare\n\ngo 1.26\n"), 0o644); err != nil {
				t.Fatalf("write go.mod: %v", err)
			}
			if err := os.MkdirAll(filepath.Join(dir, "cmd", "app"), 0o755); err != nil {
				t.Fatalf("mkdir cmd/app: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "cmd", "app", "main.go"), []byte(tc.main), 0o644); err != nil {
				t.Fatalf("write main.go: %v", err)
			}

			var out, errb strings.Builder
			code := inDir(t, dir, func() int { return run([]string{"--check"}, &out, &errb) })
			if code != 1 {
				t.Fatalf("exit %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errb.String())
			}
			if !strings.Contains(errb.String(), tc.want) {
				t.Fatalf("stderr should mention %q\nstderr: %s", tc.want, errb.String())
			}
		})
	}
}

func TestExtractModulePath(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"golang.org/x/text (unicode/norm)", "golang.org/x/text"},
		{"github.com/santhosh-tekuri/jsonschema/v6", "github.com/santhosh-tekuri/jsonschema/v6"},
		{"SARIF 2.1.0 JSON Schema (errata 01)", "2.1.0"},
		{"example.com/x,", "example.com/x"},
		{"Local records", "Local"},
		{"", ""},
	} {
		if got := extractModulePath(tc.in); got != tc.want {
			t.Errorf("extractModulePath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestGetModulesFromThirdPartyMD(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "THIRD_PARTY.md")
	body := `# Third-party material

| Name | Source | Version |
|---|---|---|
| golang.org/x/text (unicode/norm) | https://golang.org/x/text | v0.43.0 |
| example.com/dep | https://example.com/dep | v0.0.0 |

not a table row
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write THIRD_PARTY.md: %v", err)
	}
	got, err := getModulesFromThirdPartyMD(path)
	if err != nil {
		t.Fatalf("getModulesFromThirdPartyMD: %v", err)
	}
	for _, want := range []string{"golang.org/x/text", "example.com/dep"} {
		found := false
		for _, m := range got {
			if m == want {
				found = true
			}
		}
		if !found {
			t.Errorf("module %q missing from %v", want, got)
		}
	}
	if len(got) != 2 {
		t.Errorf("got %d modules, want 2 (the separator row is skipped): %v", len(got), got)
	}

	if _, err := getModulesFromThirdPartyMD(filepath.Join(dir, "absent.md")); err == nil {
		t.Error("a missing THIRD_PARTY.md should be an error")
	}
}

func TestGetModulesWithLicenseFiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"plain/LICENSE", "markdown/LICENSE.md", "none/README", "loose.txt"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}
	got, err := getModulesWithLicenseFiles(dir)
	if err != nil {
		t.Fatalf("getModulesWithLicenseFiles: %v", err)
	}
	if strings.Join(got, ",") != "markdown,plain" {
		t.Errorf("got %v, want [markdown plain]", got)
	}
	if _, err := getModulesWithLicenseFiles(filepath.Join(dir, "absent")); err == nil {
		t.Error("a missing directory should be an error")
	}
}

// TestGenerateNoticesWithoutGoMod covers generateNotices' own refusal when the
// repo root has no go.mod to classify against.
func TestGenerateNoticesWithoutGoMod(t *testing.T) {
	if _, err := generateNotices(t.TempDir(), []string{"example.com/dep v0.0.0"}); err == nil {
		t.Error("generateNotices with no go.mod should be an error")
	}
}
