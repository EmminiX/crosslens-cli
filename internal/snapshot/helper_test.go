package snapshot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testRepo is a throwaway repository built with ordinary git, in a directory the test owns.
type testRepo struct {
	t   *testing.T
	dir string
}

func gitEnvForTests() []string {
	return append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Test Author", "GIT_AUTHOR_EMAIL=author@example.com",
		"GIT_COMMITTER_NAME=Test Author", "GIT_COMMITTER_EMAIL=author@example.com",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = gitEnvForTests()
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRepo(t *testing.T) *testRepo {
	t.Helper()
	// EvalSymlinks: a temp directory behind a link must compare equal to what git reports.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "-b", "main")
	return &testRepo{t, dir}
}

func (r *testRepo) write(p, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) symlink(target, p string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		r.t.Fatal(err)
	}
}

// commit stages the working tree, adds any gitlinks, commits and returns the commit id.
func (r *testRepo) commit(gitlinks ...string) string {
	r.t.Helper()
	gitIn(r.t, r.dir, "add", "-A")
	for _, g := range gitlinks {
		gitIn(r.t, r.dir, "update-index", "--add", "--cacheinfo", "160000,0123456789abcdef0123456789abcdef01234567,"+g)
	}
	gitIn(r.t, r.dir, "commit", "-q", "--allow-empty", "-m", "snapshot")
	return gitIn(r.t, r.dir, "rev-parse", "HEAD")
}

func (r *testRepo) capture(o Options) *Snapshot {
	r.t.Helper()
	if o.Limits == (Limits{}) {
		o.Limits = DefaultLimits()
	}
	ctx := context.Background()
	loc, err := Locate(ctx, r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	s, err := Capture(ctx, loc, "HEAD", o)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

// excluded returns the reason a path was excluded with, or "" when it was not excluded.
func (s *Snapshot) reasonFor(p string) string {
	for _, x := range s.Excluded {
		if x.Path == p {
			return x.Reason
		}
	}
	return ""
}

func (s *Snapshot) selected(p string) bool {
	_, ok := s.file(p)
	return ok
}

// credential returns a value shaped like a credential, made at run time so no literal is committed.
func credential(t *testing.T) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "tok_" + hex.EncodeToString(b)
}

func wantCode(t *testing.T, err error, exit int, code string) {
	t.Helper()
	e, ok := err.(*Error)
	if !ok {
		t.Fatalf("want error %d %s, got %v", exit, code, err)
	}
	if e.Exit != exit || e.Code != code {
		t.Fatalf("want error %d %s, got %d %s (%s)", exit, code, e.Exit, e.Code, e.Msg)
	}
}

// dd is a parent-directory segment, built here so no source line spells a climbing path.
const dd = ".."
