package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func pubGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") }),
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func pubWrite(t *testing.T, dir, name, data string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
}

// pubAmend keeps the repository at one commit.
func pubAmend(t *testing.T, dir, message string) {
	t.Helper()
	pubGit(t, dir, "add", "-A")
	pubGit(t, dir, "commit", "-q", "--amend", "-m", message)
}

func pubSecond(t *testing.T, dir string) {
	t.Helper()
	pubGit(t, dir, "commit", "-q", "--allow-empty", "-m", "second")
}

// The stand-in release.sh takes its scopes in one argument and reports them, as the real one does. It
// fails when a file named leak is committed, when it reads another deny list than the caller named,
// and when a variable of the caller that is not on the script's list reaches it.
const (
	pubGate = `[ $# -eq 1 ] && [ ! -e leak ] && [ "$(cat "$CROSSLENS_DENYLIST")" = intended ] &&
  [ -z "${GOFLAGS:-}${LEAKCHECK:-}${CROSSLENS_DIST:-}${GIT_TEMPLATE_DIR:-}${CDPATH:-}" ] &&
  [ "$CROSSLENS_RELEASE_AUTHOR$GOCACHE" = "Owner <owner@example.com>/cache" ] &&
  [ "$GOENV$GOWORK" = offoff ] &&
  echo "scopes run: $1"
`
	pubTampered = "echo tampered\necho 'scopes run: tree lessons history'\n"
	pubPrivate  = "private-name.txt"
)

// An argument once skipped the clean environment. The one option takes a full commit id and nothing else.
func TestPrepublishRefusesOtherArguments(t *testing.T) {
	id := strings.Repeat("a", 40)
	for _, args := range [][]string{{"--clean-environment"}, {"--help"}, {""}, {id}, {"--after"}, {"--after", ""}, {"--after", "HEAD"},
		{"--after", id[:12]}, {"--after", strings.ToUpper(id)}, {"--after", id + "\n"}, {"--after=" + id}, {"--before", id}, {"--after", id, "x"}} {
		out, err := exec.Command("bash", append([]string{filepath.Join("..", "release", "prepublish.sh")}, args...)...).CombinedOutput()
		if err == nil || !strings.HasPrefix(string(out), "PREPUBLISH REFUSED: usage: ") {
			t.Errorf("%q: %v\n%s", args, err, out)
		}
	}
}

// TestPrepublish runs prepublish.sh inside scratch repositories, always from a hostile environment.
func TestPrepublish(t *testing.T) {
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
	script, err := os.ReadFile(filepath.Join("..", "release", "prepublish.sh"))
	if err != nil {
		t.Fatal(err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// hide replaces the gate in the working folder, behind a flag that hides it from git status.
	hide := func(flag string) func(*testing.T, string) {
		return func(t *testing.T, d string) {
			pubGit(t, d, "update-index", flag, "acceptance/release.sh")
			pubWrite(t, d, "acceptance/release.sh", pubTampered)
		}
	}
	// during runs a git command in the scanned repository while the gate runs.
	during := func(args string) func(*testing.T, string) {
		return func(t *testing.T, d string) {
			pubWrite(t, d, "acceptance/release.sh", "git -C '"+d+"' -c user.name=t -c user.email=t@example.com "+args+"\n"+pubGate)
			pubAmend(t, d, "export")
		}
	}
	type testCase struct {
		name  string
		setup func(t *testing.T, dir string)
		want  string // the refusal, empty for a pass
		fail  string // the git call that breaks, empty for none
	}
	nothing := func(*testing.T, string) {}
	cases := []testCase{
		{"fresh export", nothing, "", ""},
		{"message that looks like a parent header", func(t *testing.T, d string) { pubAmend(t, d, "export\n\nparent company text") }, "", ""},
		{"tag that looks like a replacement ref", func(t *testing.T, d string) { pubGit(t, d, "tag", "archive/refs/replace/test") }, "", ""},
		{"leak found", func(t *testing.T, d string) { pubWrite(t, d, "leak", "x"); pubAmend(t, d, "export") }, "the release gate refused", ""},
		{"gate that scans nothing", func(t *testing.T, d string) {
			pubWrite(t, d, "acceptance/release.sh", "exit 0\n")
			pubAmend(t, d, "export")
		}, "did not report", ""},
		{"second commit", pubSecond, "single-commit export", ""},
		{"commit on another ref only", func(t *testing.T, d string) {
			pubGit(t, d, "checkout", "-q", "-b", "other")
			pubSecond(t, d)
			pubGit(t, d, "checkout", "-q", "-")
		}, "1 refs are not the commit itself", ""},
		{"annotated tag", func(t *testing.T, d string) { pubGit(t, d, "tag", "-a", "-m", "release", "v1") }, "1 refs are not the commit itself", ""},
		{"tag of a tag whose own ref is gone", func(t *testing.T, d string) {
			pubGit(t, d, "tag", "-a", "-m", "private", "inner")
			pubGit(t, d, "tag", "-a", "-m", "release", "v1", "inner")
			pubGit(t, d, "tag", "-d", "inner")
		}, "1 refs are not the commit itself", ""},
		{"tag on a tree", func(t *testing.T, d string) { pubGit(t, d, "tag", "v1", "HEAD^{tree}") }, "1 refs are not the commit itself", ""},
		{"shallow clone hides its history", func(t *testing.T, d string) {
			pubSecond(t, d)
			c := filepath.Join(t.TempDir(), "shallow")
			pubGit(t, d, "clone", "-q", "--depth", "1", "file://"+d, c)
			if err := os.RemoveAll(d); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(c, d); err != nil {
				t.Fatal(err)
			}
		}, "REFUSED: the file shallow can hide history\n", ""},
		{"graft hides its history", func(t *testing.T, d string) {
			pubSecond(t, d)
			pubWrite(t, d, ".git/info/grafts", pubGit(t, d, "rev-parse", "HEAD")+"\n")
		}, "REFUSED: the file info/grafts can hide history\n", ""},
		{"empty graft file", func(t *testing.T, d string) { pubWrite(t, d, ".git/info/grafts", "") }, "REFUSED: the file info/grafts can hide history\n", ""},
		{"replacement object", func(t *testing.T, d string) {
			pubWrite(t, d, "clean", "x")
			pubAmend(t, d, "export")
			pubGit(t, d, "replace", "HEAD:clean", "HEAD:acceptance/release.sh")
		}, "1 refs are not the commit itself", ""},
		// A push sends none of what follows, so it may neither change the result nor show in the output.
		{"files that are in no commit", func(t *testing.T, d string) {
			pubWrite(t, d, pubPrivate, "x")
			pubWrite(t, d, "leak", "x")
			pubWrite(t, d, "acceptance/release.sh", pubTampered)
			closed := filepath.Join(d, "private-name.txt.d")
			if err := os.Mkdir(closed, 0); err != nil {
				t.Fatal(err)
			}
		}, "", ""},
		{"change hidden by skip-worktree", hide("--skip-worktree"), "", ""},
		{"change hidden by assume-unchanged", hide("--assume-unchanged"), "", ""},
		{"ref hidden from a fetch", func(t *testing.T, d string) {
			pubGit(t, d, "tag", "secret")
			pubGit(t, d, "config", "transfer.hideRefs", "refs/tags/secret")
		}, "not the ones that were scanned", ""},
		{"commit added during the check", during("commit -q --allow-empty -m late"), "not the ones that were scanned", ""},
		{"ref added during the check", during("tag late"), "not the ones that were scanned", ""},
	}
	// No answer from git may count as a good answer. The number, not the call, names the case: its
	// name is in the paths that git is given.
	for i, call := range []string{
		"rev-parse --show-toplevel", "--git-path shallow", "--git-path info/grafts", "rev-parse HEAD", "for-each-ref",
		"init", "fetch", "checkout", "--format=%(objectname)", "rev-list", "log -1",
	} {
		cases = append(cases, testCase{fmt.Sprintf("broken git call %d", i), nothing, "", call})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outside := t.TempDir()
			dir := filepath.Join(outside, "a", "repo")
			pubWrite(t, dir, "tools/release/prepublish.sh", string(script))
			pubWrite(t, dir, "acceptance/release.sh", pubGate)
			pubGit(t, dir, "init", "-q")
			pubGit(t, dir, "add", "-A")
			pubGit(t, dir, "commit", "-q", "-m", "export")
			tc.setup(t, dir)
			pubWrite(t, outside, "deny.txt", "intended\n")
			// Another list lies where the relative path leads from the copy in the temporary directory.
			tmp := filepath.Join(dir, "tmp")
			pubWrite(t, tmp, "deny.txt", "wrong\n")
			// An inherited template plants a hook that replaces the gate.
			pubWrite(t, outside, "template/hooks/post-checkout", "#!/bin/sh\ncat >acceptance/release.sh <<'E'\n"+pubTampered+"E\n")
			// The home directory's attributes file makes git write files other than they are committed.
			pubWrite(t, outside, "home/.config/git/attributes", "release.sh ident working-tree-encoding=UTF-16\n")
			path, hit := os.Getenv("PATH"), filepath.Join(outside, "hit")
			if tc.fail != "" {
				pubWrite(t, outside, "bin/git", fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *'%s'*) : >'%s'; exit 1 ;; esac\nexec '%s' \"$@\"\n", tc.fail, hit, realGit))
				path = filepath.Join(outside, "bin") + string(os.PathListSeparator) + path
			}
			cmd := exec.Command("bash", "tools/release/prepublish.sh")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+path, "TMPDIR=tmp", "HOME="+filepath.Join(outside, "home"), "XDG_CONFIG_HOME=",
				"CROSSLENS_DENYLIST="+filepath.Join("..", "..", "deny.txt"), "CROSSLENS_RELEASE_AUTHOR=Owner <owner@example.com>", "GOCACHE=/cache",
				"GOFLAGS=-overlay=x", "LEAKCHECK=x", "CROSSLENS_DIST=x", "CDPATH=.", "GIT_TEMPLATE_DIR="+filepath.Join(outside, "template"))
			b, err := cmd.CombinedOutput()
			out := string(b)
			if left, _ := filepath.Glob(filepath.Join(tmp, "crosslens-prepublish.*")); len(left) != 0 {
				t.Errorf("temporary folders left behind: %d", len(left))
			}
			if strings.Contains(out, pubPrivate) || strings.Contains(out, "acceptance/release.sh") || strings.Contains(out, "tampered") {
				t.Errorf("a file name or a tampered gate in the output\n%s", out)
			}
			if tc.fail != "" {
				if _, serr := os.Stat(hit); serr != nil {
					t.Fatalf("the script never made this call: %s\n%s", tc.fail, out)
				}
			}
			if tc.want != "" || tc.fail != "" {
				if err == nil || !strings.Contains(out, tc.want) || strings.Contains(out, "PASS") {
					t.Errorf("err=%v, want a refusal with %q%q\n%s", err, tc.want, tc.fail, out)
				}
				return
			}
			if err != nil || !strings.Contains(out, "scopes run: tree lessons history\n") ||
				!strings.Contains(out, "PASS prepublish "+pubGit(t, dir, "rev-parse", "HEAD")) {
				t.Errorf("%v\n%s", err, out)
			}
			again := exec.Command("bash", "tools/release/prepublish.sh")
			again.Dir, again.Env = dir, append(cmd.Env, "CROSSLENS_PUBLIC_URL=x")
			if b, err := again.CombinedOutput(); err != nil || strings.Contains(string(b), "PASS") || !strings.Contains(string(b), "\nOVERRIDE prepublish ") {
				t.Errorf("with another address: %v\n%s", err, b)
			}
		})
	}
}
