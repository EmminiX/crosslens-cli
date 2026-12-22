package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A remove failure after a sealed pass must be logged and must not come back as the Update error.
func TestKeepRejectedRemoveErrorDoesNotRollBack(t *testing.T) {
	dir := t.TempDir()
	f := rejectedFile(dir, "A")
	if err := os.Mkdir(f, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f, "stuck"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	err = keepRejected(dir, "A", "accepted", false, nil)
	w.Close()
	os.Stderr = old
	logged, _ := io.ReadAll(r)
	if err != nil {
		t.Fatalf("remove error returned, the sealed pass would roll back: %v", err)
	}
	if !strings.Contains(string(logged), f) {
		t.Fatalf("remove error was not logged: %q", logged)
	}
}
