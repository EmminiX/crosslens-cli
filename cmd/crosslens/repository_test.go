package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReleaseRepository(t *testing.T) {
	const project = "github.com/EmminiX/crosslens-cli"
	root := filepath.Join("..", "..")
	check := func(file, want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil || !strings.Contains(string(data), want) {
			t.Errorf("%s must identify %s", file, want)
		}
	}
	check("go.mod", "module "+project+"\n")
	check("SECURITY.md", "`https://"+project+"/security/advisories/new`")
	schemas, err := filepath.Glob(filepath.Join(root, "schemas", "*.schema.json"))
	if err != nil || len(schemas) == 0 {
		t.Fatal("no release schemas")
	}
	for _, file := range schemas {
		name := "schemas/" + filepath.Base(file)
		check(name, "https://"+project+"/"+name)
	}
}

// TestCheckoutKeepsBytes: Git for Windows converts line endings unless the repository forbids it.
// The skill bundle is embedded and the recorded digests are of the committed bytes, so a clone with
// core.autocrlf=true must check out exactly what was committed.
func TestCheckoutKeepsBytes(t *testing.T) {
	index := filepath.Join(t.TempDir(), "index")
	if err := os.WriteFile(index, []byte("the caller's index"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_INDEX_FILE", index) // as inside a git hook
	defer func() {
		if b, err := os.ReadFile(index); err != nil || string(b) != "the caller's index" {
			t.Errorf("the caller's index was changed: %q %v", b, err)
		}
	}()
	attributes, err := os.ReadFile(filepath.Join("..", "..", ".gitattributes"))
	if err != nil {
		t.Fatal(err)
	}
	src, clone := t.TempDir(), filepath.Join(t.TempDir(), "clone")
	files := map[string]string{".gitattributes": string(attributes), "lf.md": "a\nb\n", "crlf.txt": "a\r\nb\r\n"}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(src, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"-C", src, "init", "-q"}, {"-C", src, "add", "-A"},
		{"-C", src, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "files"},
		{"clone", "-q", "--no-local", "-c", "core.autocrlf=true", src, clone},
	} {
		cmd := exec.Command("git", args...)
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") }),
			"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(clone, name)); err != nil || string(got) != want {
			t.Errorf("%s was checked out as %q, committed as %q (%v)", name, got, want, err)
		}
	}
}
