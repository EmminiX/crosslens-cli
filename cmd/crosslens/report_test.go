package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type shortStdout struct{}

func (shortStdout) Write([]byte) (int, error) { return 0, errors.New("short write") }

func TestReportStdoutWriteError(t *testing.T) {
	run := critRun(t, "T0")
	if rc, out, e := do("converge", "--run", run); rc != 0 {
		t.Fatalf("converge: %d %s %s", rc, out, e)
	}
	rc := report(parsed{flags: map[string][]string{"run": {run}, "format": {"md"}}}, shortStdout{}, io.Discard)
	if rc != exitInput {
		t.Fatalf("report ignored a stdout write error, exit %d", rc)
	}
}

func TestWriteAsideSyncsBeforeRename(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "report.md")
	body := []byte("hello report\n")
	if err := writeAside(out, body); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != string(body) {
		t.Fatalf("got %q err %v", got, err)
	}
	src, err := os.ReadFile("report.go")
	if err != nil {
		t.Fatal(err)
	}
	fn := string(src)
	i := strings.Index(fn, "func writeAside")
	if i < 0 {
		t.Fatal("writeAside not found")
	}
	j := strings.Index(fn[i:], "\nfunc ")
	if j < 0 {
		j = len(fn) - i
	}
	bodyFn := fn[i : i+j]
	syncAt, renAt := strings.Index(bodyFn, "f.Sync()"), strings.Index(bodyFn, "os.Rename")
	if syncAt < 0 || renAt < 0 || syncAt > renAt {
		t.Fatalf("writeAside renames without f.Sync first:\n%s", bodyFn)
	}
}
