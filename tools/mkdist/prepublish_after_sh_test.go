package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pubAs commits everything as the public identity, or as another one for a single field.
func pubAs(t *testing.T, dir string, args ...string) {
	t.Helper()
	pubGit(t, dir, "add", "-A")
	pubGit(t, dir, append([]string{"-c", "user.name=crosslens", "-c", "user.email=noreply@github.com", "commit", "-q", "--allow-empty"}, args...)...)
}

// TestPrepublishFollowUp runs prepublish.sh --after in a scratch export: two published commits, which
// the stand-in public repository also holds, and one new commit on top.
func TestPrepublishFollowUp(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "release", "prepublish.sh"))
	if err != nil {
		t.Fatal(err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	type repo struct{ dir, public, after string }
	const (
		notOne  = "HEAD is not exactly one commit on top of "
		badRef  = "1 refs are not the commit or one of its ancestors"
		badName = "the author and the committer must both be crosslens <noreply@github.com>"
	)
	nothing := func(*testing.T, *repo) {}
	other := func(t *testing.T, r *repo) { // a commit beside HEAD, on a branch of its own
		pubGit(t, r.dir, "checkout", "-q", "-b", "side", r.after)
		pubAs(t, r.dir, "-m", "side")
		pubGit(t, r.dir, "checkout", "-q", "main")
	}
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *repo)
		want  string // the refusal, empty for a pass
		fail  string // the git call that breaks, empty for none
	}{
		{"follow-up", nothing, "", ""},
		{"tags and branches on published commits", func(t *testing.T, r *repo) {
			pubGit(t, r.dir, "tag", "v1", r.after)
			pubGit(t, r.dir, "tag", "v0", r.after+"^")
			pubGit(t, r.dir, "tag", "v2")
			pubGit(t, r.dir, "update-ref", "refs/remotes/origin/main", r.after)
		}, "", ""},
		{"public repository with more refs", func(t *testing.T, r *repo) {
			pubGit(t, r.public, "update-ref", "refs/heads/x/refs/heads/main", r.after+"^")
			pubGit(t, r.public, "tag", "main", r.after+"^")
		}, "", ""},
		{"leak found", func(t *testing.T, r *repo) { pubWrite(t, r.dir, "leak", "x"); pubAs(t, r.dir, "--amend", "-m", "new") }, "the release gate refused", ""},
		{"two commits on top", func(t *testing.T, r *repo) { pubAs(t, r.dir, "-m", "newer") }, notOne, ""},
		{"nothing on top", func(t *testing.T, r *repo) { pubGit(t, r.dir, "reset", "-q", "--hard", r.after) }, notOne, ""},
		{"merge", func(t *testing.T, r *repo) {
			other(t, r)
			pubGit(t, r.dir, "reset", "-q", "--hard", r.after)
			pubGit(t, r.dir, "-c", "user.name=crosslens", "-c", "user.email=noreply@github.com", "merge", "-q", "--no-ff", "-m", "merge", "side")
		}, notOne, ""},
		{"extra branch", other, badRef, ""},
		{"extra tag", func(t *testing.T, r *repo) {
			other(t, r)
			pubGit(t, r.dir, "tag", "v2", "side")
			pubGit(t, r.dir, "branch", "-q", "-D", "side")
		}, badRef, ""},
		{"annotated tag", func(t *testing.T, r *repo) { pubGit(t, r.dir, "tag", "-a", "-m", "private", "v2") }, badRef, ""},
		{"wrong base", func(t *testing.T, r *repo) { r.after = pubGit(t, r.dir, "rev-parse", r.after+"^") }, notOne, ""},
		{"unknown base", func(t *testing.T, r *repo) { r.after = strings.Repeat("a", 40) }, notOne, ""},
		{"public main is behind the base", func(t *testing.T, r *repo) { pubGit(t, r.public, "update-ref", "refs/heads/main", r.after+"^") }, "main of ", ""},
		{"public repository without main", func(t *testing.T, r *repo) { pubGit(t, r.public, "branch", "-m", "main", "old") }, "is at no commit, not at", ""},
		{"rewritten base", func(t *testing.T, r *repo) {
			pubGit(t, r.dir, "reset", "-q", "--hard", r.after)
			pubAs(t, r.dir, "--amend", "-m", "rewritten")
			r.after = pubGit(t, r.dir, "rev-parse", "HEAD")
			pubAs(t, r.dir, "-m", "new")
		}, "main of ", ""},
		{"wrong author", func(t *testing.T, r *repo) {
			pubAs(t, r.dir, "--amend", "-m", "new", "--author", "crosslens <someone@example.com>")
		}, badName, ""},
		{"wrong committer", func(t *testing.T, r *repo) { pubGit(t, r.dir, "commit", "-q", "--amend", "-m", "new") }, badName, ""},
		{"broken parents", nothing, "", "rev-list --parents"},
		{"broken ancestors", nothing, "", "rev-list HEAD"},
		{"broken identity", nothing, "", "%cn <%ce>"},
		{"broken public answer", nothing, "", "ls-remote"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outside := t.TempDir()
			r := &repo{dir: filepath.Join(outside, "repo"), public: filepath.Join(outside, "public.git")}
			pubWrite(t, outside, "deny.txt", "intended\n")
			pubWrite(t, r.dir, "tools/release/prepublish.sh", string(script))
			// The gate must see the whole history, not only the new commit.
			pubWrite(t, r.dir, "acceptance/release.sh", `[ "$(git rev-list --all --count)" = 3 ] || exit 1`+"\n"+pubGate)
			pubGit(t, r.dir, "init", "-q", "-b", "main")
			pubAs(t, r.dir, "-m", "first")
			pubAs(t, r.dir, "-m", "second")
			r.after = pubGit(t, r.dir, "rev-parse", "HEAD")
			pubGit(t, r.dir, "clone", "-q", "--bare", r.dir, r.public)
			pubWrite(t, r.dir, "new.txt", "new\n")
			pubAs(t, r.dir, "-m", "new")
			tc.setup(t, r)
			path, hit := os.Getenv("PATH"), filepath.Join(outside, "hit")
			if tc.fail != "" {
				pubWrite(t, outside, "bin/git", "#!/bin/sh\ncase \"$*\" in *'"+tc.fail+"'*) : >'"+hit+"'; exit 1 ;; esac\nexec '"+realGit+"' \"$@\"\n")
				path = filepath.Join(outside, "bin") + string(os.PathListSeparator) + path
			}
			cmd := exec.Command("bash", "tools/release/prepublish.sh", "--after", r.after)
			cmd.Dir = r.dir
			cmd.Env = append(os.Environ(), "PATH="+path, "CROSSLENS_PUBLIC_URL="+r.public, "CROSSLENS_DENYLIST="+filepath.Join(outside, "deny.txt"),
				"CROSSLENS_RELEASE_AUTHOR=Owner <owner@example.com>", "GOCACHE=/cache", "GOFLAGS=", "LEAKCHECK=", "CROSSLENS_DIST=")
			b, err := cmd.CombinedOutput()
			out := string(b)
			if tc.fail != "" {
				if _, serr := os.Stat(hit); serr != nil {
					t.Fatalf("the script never made this call: %s\n%s", tc.fail, out)
				}
			}
			if tc.want != "" || tc.fail != "" {
				if err == nil || !strings.Contains(out, tc.want) || strings.Contains(out, "PASS") || strings.Contains(out, "OVERRIDE") {
					t.Errorf("err=%v, want a refusal with %q%q\n%s", err, tc.want, tc.fail, out)
				}
				return
			}
			// With another public repository named, a good result must never read as a pass.
			line := " prepublish " + pubGit(t, r.dir, "log", "-1", "--format=%H tree %T") + " after " + r.after + " on "
			if want := "\nOVERRIDE" + line + r.public + "\n"; err != nil || strings.Contains(out, "PASS") ||
				!strings.Contains(out, "scopes run: tree lessons history\n") || !strings.HasSuffix(out, want) {
				t.Errorf("%v, want %q\n%s", err, want, out)
			}
			// Without it the default address is asked. The stand-in git answers for that address only.
			const address = "https://github.com/EmminiX/crosslens-cli.git"
			pubWrite(t, outside, "default/git", "#!/bin/sh\n[ \"$*\" = 'ls-remote "+address+"' ] && exec '"+realGit+"' ls-remote '"+r.public+"'\nexec '"+realGit+"' \"$@\"\n")
			cmd = exec.Command("bash", "tools/release/prepublish.sh", "--after", r.after)
			cmd.Dir = r.dir
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(outside, "default")+string(os.PathListSeparator)+path, "CROSSLENS_PUBLIC_URL=",
				"CROSSLENS_DENYLIST="+filepath.Join(outside, "deny.txt"), "CROSSLENS_RELEASE_AUTHOR=Owner <owner@example.com>", "GOCACHE=/cache")
			b, err = cmd.CombinedOutput()
			if want := "\nPASS" + line + address + "\n"; err != nil || strings.Contains(string(b), "OVERRIDE") || !strings.HasSuffix(string(b), want) {
				t.Errorf("%v, want %q\n%s", err, want, b)
			}
			// The first-release mode still refuses the same repository.
			cmd = exec.Command("bash", "tools/release/prepublish.sh")
			cmd.Dir, cmd.Env = r.dir, append(os.Environ(), "CROSSLENS_DENYLIST="+filepath.Join(outside, "deny.txt"))
			if b, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(b), "REFUSED") {
				t.Errorf("the first-release mode accepted a follow-up: %v\n%s", err, b)
			}
		})
	}
}
