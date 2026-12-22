package run

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// The run id shape as the spec states it, written here so a regression in the production pattern
// cannot relax this test with it.
var newIDShape = regexp.MustCompile(`^run-[0-9a-f]{12}$`)

// stubMachine replaces the machine identity with a fixed value for the whole test, so nothing
// that reaches the lock reads the real machine (ioreg on macOS, /etc/machine-id on Linux).
func stubMachine(t *testing.T) {
	t.Helper()
	old := machineID
	machineID = func() string { return "m1-testmachine" }
	t.Cleanup(func() { machineID = old })
}

// skipUnlessUnprivileged refuses to run where the permission bits do not bind: on Windows, or as
// root, whose reads and writes ignore them.
func skipUnlessUnprivileged(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("windows does not enforce the permission bits this refusal needs")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the permission bits this refusal needs")
	}
}

// A refusal carries its exit code, its stable code and its message to the command line unchanged.
// The refusal comes from an exported entry point, not from the constructor.
func TestErrorAccessors(t *testing.T) {
	_, err := Open(t.TempDir(), "run-none")
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("Open did not refuse: %v", err)
	}
	if e.Error() != "no run \"run-none\" in the state directory" {
		t.Fatalf("message %q", e.Error())
	}
	if e.ExitCode() != 4 {
		t.Fatalf("exit code %d, want 4", e.ExitCode())
	}
	if e.ErrCode() != "run-not-found" {
		t.Fatalf("code %q", e.ErrCode())
	}
}

// A fresh id is a plain name, starts with the run prefix and never repeats.
func TestNewID(t *testing.T) {
	id := NewID()
	if !newIDShape.MatchString(id) {
		t.Fatalf("id %q is not the shape the spec states", id)
	}
	if other := NewID(); other == id {
		t.Fatalf("two ids are the same: %q", id)
	}
}

func manifestFixture(run string) *Manifest {
	return &Manifest{Tool: "0.1.0", Run: run, CreatedAt: "2026-10-11T00:00:00Z", Tier: "T1",
		Passes: []string{"A", "B"}, Lenses: map[string]string{"A": "contract"},
		Snapshot: snapshot.Snapshot{Repo: "/repo", GitDir: "/repo/.git", Ref: "HEAD", Commit: "0123456789abcdef", Digest: "sha256:0123456789abcdef"}}
}

func prepared(t *testing.T, run string) *Run {
	t.Helper()
	stubMachine(t)
	state := t.TempDir()
	r, err := Prepare(state, manifestFixture(run))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// wantRefusal fails unless err is this run refusal with its stable code and exit code.
func wantRefusal(t *testing.T, err error, exit int, code, message string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v is not a run refusal", err)
	}
	if e.ExitCode() != exit {
		t.Fatalf("exit code %d, want %d", e.ExitCode(), exit)
	}
	if e.ErrCode() != code {
		t.Fatalf("code %q, want %q", e.ErrCode(), code)
	}
	if message != "" && !strings.Contains(e.Error(), message) {
		t.Fatalf("message %q does not say %q", e.Error(), message)
	}
}

// Prepare writes the manifest and the initial state as revision 1, with every declared pass open,
// and refuses to prepare the same run twice.
func TestPrepareAndLoad(t *testing.T) {
	r := prepared(t, "run-prep")
	if r.ID != "run-prep" || filepath.Base(r.Dir) != "run-prep" {
		t.Fatalf("run %+v", r)
	}
	l, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	if l.Revision != 1 {
		t.Fatalf("revision %d, want 1", l.Revision)
	}
	if l.Manifest.Schema != "crosslens.manifest/1" || l.Manifest.Run != "run-prep" || l.Manifest.Repo != "/repo" || l.Manifest.GitDir != "/repo/.git" {
		t.Fatalf("manifest %+v", l.Manifest)
	}
	if l.State.Schema != "crosslens.state/1" || l.State.RunStatus != "prepared" {
		t.Fatalf("state %+v", l.State)
	}
	for _, p := range []string{"A", "B"} {
		if l.State.Passes[p].State != "open" {
			t.Fatalf("pass %s is %q, want open", p, l.State.Passes[p].State)
		}
	}
	if _, err := Prepare(filepath.Dir(filepath.Dir(r.Dir)), manifestFixture("run-prep")); err == nil {
		t.Fatal("a second prepare of the same run was accepted")
	} else {
		wantRefusal(t, err, 4, "run-exists", "cannot create the run directory")
	}
}

// Roots names the audited repository as the manifest pins it, without the lock, and refuses a run
// whose manifest is gone or does not name a repository.
func TestRoots(t *testing.T) {
	r := prepared(t, "run-roots")
	roots, err := r.Roots()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(roots, []string{"/repo", "/repo/.git"}) {
		t.Fatalf("roots %v", roots)
	}
	if err := os.Remove(filepath.Join(r.Dir, ManifestFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Roots(); err == nil {
		t.Fatal("a run without a manifest was accepted")
	} else {
		wantRefusal(t, err, 4, "state-corrupt", "no readable "+ManifestFile)
	}
	r2 := prepared(t, "run-roots2")
	if err := os.WriteFile(filepath.Join(r2.Dir, ManifestFile), []byte(`{"repo": "", "git_dir": ""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = r2.Roots()
	if err == nil {
		t.Fatal("a manifest that names no repository was accepted")
	}
	wantRefusal(t, err, 4, "state-corrupt", "does not name the audited repository")
}

// Load refuses an empty run directory, a document no revision committed, a file that no longer
// matches its commit line, and a committed document that is not valid JSON.
func TestLoadRefusals(t *testing.T) {
	stubMachine(t)
	state := t.TempDir()
	if err := os.MkdirAll(filepath.Join(state, "runs", "run-empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	empty, _ := Open(state, "run-empty")
	_, err := empty.Load()
	if err == nil {
		t.Fatal("an empty run directory was accepted")
	}
	wantRefusal(t, err, 4, "run-not-found", "no run")
	bad, err := Create(state, "run-bad", map[string][]byte{ManifestFile: []byte("not json"), StateFile: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = bad.Load()
	if err == nil {
		t.Fatal("an invalid committed document was accepted")
	}
	wantRefusal(t, err, 4, "state-corrupt", ManifestFile+" is not valid")
	r := prepared(t, "run-load")
	if err := r.Update("second", func(tx *Tx) error { return tx.Write("c.json", []byte("three")) }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, ManifestFile), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = r.Load()
	if err == nil {
		t.Fatal("a rewritten committed document was accepted")
	}
	wantRefusal(t, err, 4, "state-corrupt", "does not match its commit line")
	err = r.View(func(tx *Tx) error {
		_, err := tx.Read("nope.json")
		return err
	})
	if err == nil {
		t.Fatal("a file no revision names was accepted")
	}
	wantRefusal(t, err, 4, "state-missing", "the run has no nope.json")
}

// A state directory or run path that cannot be created is refused with its code.
func TestCreateRefusals(t *testing.T) {
	stubMachine(t)
	f := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Create(f, "run-x", map[string][]byte{"a.json": []byte("one")})
	if err == nil {
		t.Fatal("a state directory that is a file was accepted")
	}
	wantRefusal(t, err, 3, "state-not-writable", "cannot create the state directory")
	state := t.TempDir()
	if err := os.MkdirAll(filepath.Join(state, "runs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "runs", "not-a-run"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Open(state, "not-a-run")
	if err == nil {
		t.Fatal("a file where a run directory should be was accepted")
	}
	wantRefusal(t, err, 4, "run-not-found", "no run")
}

// A run directory that cannot be written to refuses the update before anything is committed.
func TestUpdateRefusesWhenNotWritable(t *testing.T) {
	skipUnlessUnprivileged(t)
	stubMachine(t)
	state := t.TempDir()
	r, err := Create(state, "run-ro", map[string][]byte{"a.json": []byte("one")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(r.Dir, 0o700)
	err = r.Update("blocked", func(tx *Tx) error { return tx.Write("b.json", []byte("two")) })
	if err == nil {
		t.Fatal("a read-only run directory was accepted")
	}
	// The message is the raw filesystem error, so only the code and exit are stable here.
	wantRefusal(t, err, 4, "state-not-writable", "")
}

// A forged events.log line is refused: the store recovers only from torn writes, never from a log
// that does not name the next revision.
func TestViewRefusesAForgedLogLine(t *testing.T) {
	stubMachine(t)
	r, _ := newRun(t)
	f, err := os.OpenFile(filepath.Join(r.Dir, "events.log"), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("forged\n")
	f.Close()
	err = r.View(func(tx *Tx) error { return nil })
	if err == nil {
		t.Fatal("a forged events.log line was accepted")
	}
	wantRefusal(t, err, 4, "state-corrupt", "is not the next revision")
}

// Without the environment variables the state directory falls back to the per-user platform
// directory, and without a home directory there is none. crosslens supports macOS and Linux only.
func TestStateDirFallsBackToHome(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("crosslens supports macOS and Linux only")
	}
	t.Setenv("CROSSLENS_STATE_DIR", "")
	t.Setenv("XDG_STATE_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	want := filepath.Join(home, "Library", "Application Support", "crosslens")
	if runtime.GOOS != "darwin" {
		want = filepath.Join(home, ".local", "state", "crosslens")
	}
	if d, err := StateDir(); err != nil || d != want {
		t.Fatalf("dir %q %v, want %q", d, err, want)
	}
	t.Setenv("HOME", "")
	_, err := StateDir()
	if err == nil {
		t.Fatal("a missing home directory was accepted")
	}
	wantRefusal(t, err, 3, "no-state-dir", "set CROSSLENS_STATE_DIR")
}

// A path with a .. after a part that does not exist cannot be resolved and is refused.
func TestCheckOutsideRefusesDotDotAfterAMissingPart(t *testing.T) {
	base := t.TempDir()
	// Joined as a plain string: filepath.Join would clean the .. away before the check sees it.
	p := base + "/missing/../out"
	err := CheckOutside(nil, p)
	if err == nil {
		t.Fatal("a .. after a missing part was accepted")
	}
	wantRefusal(t, err, 3, "inside-target", "has a .. after a part that does not exist")
}

// A root that cannot be examined is refused instead of silently skipped.
func TestCheckOutsideRefusesAnUnreadableRepository(t *testing.T) {
	skipUnlessUnprivileged(t)
	base := t.TempDir()
	hidden := filepath.Join(base, "hidden")
	root := filepath.Join(hidden, "repo")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(hidden, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(hidden, 0o700)
	err := CheckOutside([]string{root}, filepath.Join(base, "out"))
	if err == nil {
		t.Fatal("an unreadable repository was accepted")
	}
	wantRefusal(t, err, 3, "repository-unreadable", "cannot examine the audited repository")
}
