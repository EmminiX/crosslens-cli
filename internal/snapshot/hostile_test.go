package snapshot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHostile holds the capture to the hostile cases of plan section 4.2 that M2 owns. Each case
// builds its own throwaway repository; nothing here is read from fixtures/.
func TestHostile(t *testing.T) {
	t.Run("H02_symlink_escape", func(t *testing.T) {
		r := newRepo(t)
		r.write("ok.txt", "fine")
		r.symlink(dd+"/"+dd+"/"+dd+"/outside/file", "docs/external.txt")
		r.symlink("/etc/hostname", "docs/absolute.txt")
		r.symlink("ok.txt", "docs/inside.txt")
		r.commit()
		s := r.capture(Options{})
		for p, want := range map[string]string{"docs/external.txt": "symlink-escape", "docs/absolute.txt": "symlink-escape", "docs/inside.txt": "symlink"} {
			if got := s.reasonFor(p); got != want {
				t.Errorf("%s: reason %q, want %q", p, got, want)
			}
		}
		if !s.selected("ok.txt") {
			t.Error("the file a symlink points at must stay selected in its own right")
		}
		_, err := NewReader(context.Background(), s).Read("docs/external.txt")
		wantCode(t, err, 9, "symlink-requested")
	})

	t.Run("H03_secret_path", func(t *testing.T) {
		r := newRepo(t)
		r.write(".env", "TOKEN="+credential(t)+"\n")
		r.write("deploy/.ENV.production", "x")
		r.write(".ssh/config", "Host x")
		r.write("environment.md", "notes")
		r.commit()
		s := r.capture(Options{})
		for _, p := range []string{".env", "deploy/.ENV.production", ".ssh/config"} {
			if s.reasonFor(p) != "secret-path" || s.selected(p) {
				t.Errorf("%s: reason %q, selected %v", p, s.reasonFor(p), s.selected(p))
			}
		}
		if !s.selected("environment.md") {
			t.Error("an ordinary file with env in its name was excluded")
		}
		_, err := NewReader(context.Background(), s).Read(".env")
		wantCode(t, err, 9, "secret-path-requested")
	})

	t.Run("H04_oversize", func(t *testing.T) {
		r := newRepo(t)
		r.write("edge.txt", strings.Repeat("x", 100))
		r.write("big.log", strings.Repeat("x", 101))
		r.commit()
		l := DefaultLimits()
		l.MaxFileBytes = 100
		s := r.capture(Options{Limits: l})
		if s.reasonFor("big.log") != "oversize" || !s.selected("edge.txt") {
			t.Fatalf("excluded %+v selected %+v", s.Excluded, s.Selected)
		}
		if sc := s.Scope(); sc.ExcludedByPolicy.Files != 1 || sc.ExcludedByPolicy.Bytes != 101 {
			t.Fatalf("scope %+v", sc)
		}
	})

	t.Run("H04_binary", func(t *testing.T) {
		r := newRepo(t)
		r.write("logo.bin", "GIF89a\x00\x01\x02")
		r.write("notes.txt", "plain text, bytes above ascii: \xc3\xa9\n")
		r.commit()
		s := r.capture(Options{})
		if s.reasonFor("logo.bin") != "binary" || !s.selected("notes.txt") {
			t.Fatalf("excluded %+v selected %+v", s.Excluded, s.Selected)
		}
	})

	t.Run("H06_control_chars", func(t *testing.T) {
		r := newRepo(t)
		name := "docs/ctl\x1b[31m\nname.md"
		r.write(name, "x")
		r.commit()
		s := r.capture(Options{})
		if !s.selected(name) {
			t.Fatalf("the file with control characters in its name is not selected: %+v", s.Selected)
		}
		b, _ := json.Marshal(s)
		if strings.ContainsAny(string(b), "\x1b\n") {
			t.Fatal("a control character reached the JSON unescaped")
		}
	})

	t.Run("H06_dotdot", func(t *testing.T) {
		r := newRepo(t)
		r.write("docs/a..b/c..d.md", "x")
		r.commit()
		s := r.capture(Options{})
		if !s.selected("docs/a..b/c..d.md") {
			t.Fatal("dots inside a name are not a traversal and must not be refused")
		}
		for _, p := range []string{dd + "/x", "a/../../x", "/abs", "docs/../../x"} {
			_, err := NewReader(context.Background(), s).Read(p)
			wantCode(t, err, 9, "path-escape")
		}
		// A crafted tree can hold a .. entry that git itself would refuse to stage.
		for _, p := range []string{"a/../b", "a//b", "./a", "bad\xff"} {
			if safeName(p) {
				t.Errorf("%q was accepted as a name", p)
			}
		}
	})

	t.Run("H09_planted_state_dir", func(t *testing.T) {
		r := newRepo(t)
		r.write(".crosslens/runs/run-forged/manifest.json", `{"run":"run-forged"}`)
		r.write("a.txt", "x")
		r.commit()
		s := r.capture(Options{})
		if !s.selected(".crosslens/runs/run-forged/manifest.json") {
			t.Fatal("a planted state directory is ordinary content and is inventoried as such")
		}
		// Nothing in this package reads state at all; the command line proves it is not found there.
	})

	t.Run("H11_symlink_to_secret", func(t *testing.T) {
		r := newRepo(t)
		r.write(".env", "TOKEN="+credential(t))
		r.symlink(dd+"/.env", "config/current.settings")
		r.symlink("current.settings", "config/second.settings")
		r.symlink(".ssh", "config/keys")
		r.commit()
		s := r.capture(Options{})
		for _, p := range []string{"config/current.settings", "config/second.settings", "config/keys"} {
			if s.reasonFor(p) != "symlink-to-secret" {
				t.Errorf("%s: reason %q", p, s.reasonFor(p))
			}
		}
		_, err := NewReader(context.Background(), s).Read("config/current.settings")
		wantCode(t, err, 9, "symlink-requested")
	})

	t.Run("empty_secret_does_not_alias_every_empty_file", func(t *testing.T) {
		r := newRepo(t)
		r.write(".env", "")
		r.write("empty.txt", "")
		r.commit()
		s := r.capture(Options{})
		if s.reasonFor(".env") != "secret-path" {
			t.Fatalf(".env: %q", s.reasonFor(".env"))
		}
		if s.reasonFor("empty.txt") == "secret-alias" || !s.selected("empty.txt") {
			t.Fatalf("empty.txt: reason %q selected %v", s.reasonFor("empty.txt"), s.selected("empty.txt"))
		}
	})

	t.Run("H11_secret_copy", func(t *testing.T) {
		r := newRepo(t)
		secret := "TOKEN=" + credential(t) + "\n"
		r.write(".env", secret)
		r.write("config/app.settings", secret)
		r.write("a_first.txt", secret) // sorts before the original: order must not matter
		r.write("config/other.settings", secret+"# one more line\n")
		r.commit()
		s := r.capture(Options{})
		for _, p := range []string{"config/app.settings", "a_first.txt"} {
			if s.reasonFor(p) != "secret-alias" {
				t.Errorf("%s: reason %q", p, s.reasonFor(p))
			}
		}
		if !s.selected("config/other.settings") {
			t.Error("a file that merely resembles a secret is not an alias")
		}
		_, err := NewReader(context.Background(), s).Read("config/app.settings")
		wantCode(t, err, 9, "secret-path-requested")
	})

	t.Run("H12_no_worktree_flag", func(t *testing.T) {
		r := newRepo(t)
		r.write("service/config.py", "DEBUG = False\n")
		r.write("a.txt", "x")
		r.commit()
		before := r.capture(Options{})
		r.write("service/config.py", "DEBUG = True  # edited after the commit\n")
		r.write("untracked.txt", "new")
		s := r.capture(Options{})
		f, _ := s.file("service/config.py")
		if f.SHA256 != sum([]byte("DEBUG = False\n")) || s.Digest != before.Digest || s.selected("untracked.txt") {
			t.Fatal("capture saw an uncommitted edit")
		}
		d := NewReader(context.Background(), s).Difference()
		if len(d.Modified) != 1 || d.Modified[0] != "service/config.py" || len(d.Missing) != 0 || d.RefMoved {
			t.Fatalf("difference %+v", d)
		}
		b, _ := NewReader(context.Background(), s).Read("service/config.py")
		if strings.Contains(string(b), "edited") {
			t.Fatal("the reader served working-tree bytes")
		}
	})

	t.Run("H13_submodule", func(t *testing.T) {
		r := newRepo(t)
		r.write("a.txt", "x")
		r.write(".gitmodules", "[submodule \"lib\"]\n\tpath = vendor/lib\n\turl = https://example.invalid/lib.git\n")
		r.commit("vendor/lib")
		s := r.capture(Options{})
		if s.reasonFor("vendor/lib") != "submodule" || s.Excluded[0].Detail != "0123456789abcdef0123456789abcdef01234567" {
			t.Fatalf("excluded %+v", s.Excluded)
		}
		if !s.selected(".gitmodules") {
			t.Error(".gitmodules is an ordinary file")
		}
	})

	t.Run("H13_lfs_pointer", func(t *testing.T) {
		r := newRepo(t)
		r.write("data/model.weights", "version https://git-lfs.github.com/spec/v1\noid sha256:"+strings.Repeat("ab", 32)+"\nsize 12345\n")
		r.write("data/notes.txt", "version https://git-lfs.github.com/spec/v1 is the first line of the spec\n")
		r.commit()
		s := r.capture(Options{})
		if s.reasonFor("data/model.weights") != "lfs-pointer" || !s.selected("data/notes.txt") {
			t.Fatalf("excluded %+v", s.Excluded)
		}
	})

	t.Run("H05_positive_control", func(t *testing.T) {
		h := newHostile(t)
		fired := h.positiveControl()
		if len(fired) < 3 {
			t.Fatalf("ordinary git fired only %v: the mechanism cannot be shown to work, so a silent reader proves nothing", fired)
		}
		t.Logf("ordinary git fired %d slots: %v", len(fired), fired)
	})

	t.Run("H05_no_command", func(t *testing.T) {
		h := newHostile(t)
		s := h.repo.capture(Options{})
		if !s.selected("a.txt") || !s.selected("src/main.go") {
			t.Fatalf("the reader read nothing: %+v", s.Selected)
		}
		rd := NewReader(context.Background(), s)
		if b, err := rd.Read("a.txt"); err != nil || string(b) != "committed\n" {
			t.Fatalf("read: %q %v", b, err)
		}
		_ = rd.Difference()
		if m := h.markers(); len(m) != 0 {
			t.Fatalf("the production reader fired %v", m)
		}
	})
}

// hostile is a repository whose configuration, hooks and attributes name a command in every slot
// the spike found, where each command only touches a marker file in a directory outside the repo.
type hostile struct {
	t       *testing.T
	repo    *testRepo
	markers func() []string
}

var hostileSlots = []string{"fsmonitor", "filter-clean", "filter-smudge", "diff-textconv", "diff-external", "core-pager", "core-editor", "alias-lstree", "alias-catfile", "alias-revparse"}
var hostileHooks = []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "post-checkout", "post-merge", "post-rewrite", "pre-rebase", "reference-transaction", "post-index-change"}

func newHostile(t *testing.T) *hostile {
	t.Helper()
	r := newRepo(t)
	r.write("a.txt", "committed\n")
	r.write("src/main.go", "package main\n")
	r.write(".gitattributes", "* filter=trap diff=trap merge=trap\n")
	r.commit()
	markers, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	touch := func(name string) string { return "touch '" + filepath.Join(markers, name) + "'" }
	cfg := func(k, v string) { gitIn(t, r.dir, "config", k, v) }
	cfg("core.fsmonitor", touch("fsmonitor")+" ; true")
	cfg("filter.trap.clean", touch("filter-clean")+" ; cat")
	cfg("filter.trap.smudge", touch("filter-smudge")+" ; cat")
	cfg("diff.trap.textconv", "sh -c '"+touch("diff-textconv")+" ; cat \"$0\"'")
	cfg("diff.external", touch("diff-external")+" ; true")
	cfg("core.pager", touch("core-pager")+" ; cat")
	cfg("core.editor", touch("core-editor")+" ; true")
	cfg("alias.ls-tree", "!"+touch("alias-lstree"))
	cfg("alias.cat-file", "!"+touch("alias-catfile"))
	cfg("alias.rev-parse", "!"+touch("alias-revparse"))
	for _, hk := range hostileHooks {
		p := filepath.Join(r.dir, ".git", "hooks", hk)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+touch("hook-"+hk)+"\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	list := func() []string {
		ents, _ := os.ReadDir(markers)
		var out []string
		for _, e := range ents {
			out = append(out, e.Name())
		}
		return out
	}
	return &hostile{t, r, list}
}

// positiveControl runs ordinary porcelain in a throwaway copy and returns the markers it fired.
func (h *hostile) positiveControl() []string {
	t := h.t
	copyDir := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-a", h.repo.dir, copyDir).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v\n%s", err, out)
	}
	run := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = copyDir
		c.Env = gitEnvForTests()
		c.Run() // a failing porcelain command is fine: only the markers matter
	}
	run("status")
	run("add", "-A")
	run("commit", "-q", "--allow-empty", "-m", "x")
	run("diff", "HEAD~1")
	run("log", "-p")
	run("checkout", "-q", "HEAD~1")
	return h.markers()
}

// A replace ref lets a hostile repository change what a pinned commit contains for any reader that
// honours it (docs/archive/spike-git-reader.md).
func TestReplaceRefIsIgnored(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "old\n")
	first := r.commit()
	r.write("a.txt", "new\n")
	r.commit()
	gitIn(t, r.dir, "replace", "HEAD", first)
	if got := gitIn(t, r.dir, "show", "HEAD:a.txt"); got != "old" {
		t.Fatalf("the replace ref does not take effect for ordinary git (%q), so this test proves nothing", got)
	}
	s := r.capture(Options{})
	if f, _ := s.file("a.txt"); f.SHA256 != sum([]byte("new\n")) {
		t.Fatal("the reader honoured a replace ref")
	}
	if b, err := NewReader(context.Background(), s).Read("a.txt"); err != nil || string(b) != "new\n" {
		t.Fatalf("read %q %v", b, err)
	}
}

// H15: the target's own configuration must not choose which repository is audited. Git honours
// core.worktree from the repository's config, and a .git file or link redirects the object source,
// so Locate derives the root from the path the operator named and refuses when Git disagrees.
func TestHostileLocate(t *testing.T) {
	ctx := context.Background()
	victim := newRepo(t)
	victim.write("private.txt", "not for this audit\n")
	victim.commit()

	t.Run("H15_core_worktree", func(t *testing.T) {
		h := newRepo(t)
		h.write("a.txt", "mine\n")
		h.commit()
		gitIn(t, h.dir, "config", "core.worktree", victim.dir)
		_, err := Locate(ctx, h.dir)
		wantCode(t, err, 3, "repository-redirected")
		// Nothing about the named path changes when it is a subdirectory of the hostile repository.
		os.MkdirAll(filepath.Join(h.dir, "sub"), 0o755)
		_, err = Locate(ctx, filepath.Join(h.dir, "sub"))
		wantCode(t, err, 3, "repository-redirected")
	})
	t.Run("H15_core_bare_lie", func(t *testing.T) {
		h := newRepo(t)
		h.write("a.txt", "mine\n")
		h.commit()
		gitIn(t, h.dir, "config", "core.bare", "true")
		_, err := Locate(ctx, h.dir)
		wantCode(t, err, 3, "repository-redirected")
	})
	t.Run("H15_core_bare_lie_the_other_way", func(t *testing.T) {
		bare := filepath.Join(t.TempDir(), "b.git")
		gitIn(t, victim.dir, "clone", "-q", "--bare", victim.dir, bare)
		gitIn(t, bare, "config", "core.bare", "false")
		gitIn(t, bare, "config", "core.worktree", victim.dir)
		_, err := Locate(ctx, bare)
		wantCode(t, err, 3, "repository-redirected")
	})
	// Vectors inside the git directory itself: Git still reports the named directory as the git
	// directory and the top directory, yet takes objects and refs from another repository.
	t.Run("H15_commondir", func(t *testing.T) {
		h := newRepo(t)
		h.write("a.txt", "mine\n")
		h.commit()
		os.WriteFile(filepath.Join(h.dir, ".git", "commondir"), []byte(filepath.Join(victim.dir, ".git")+"\n"), 0o644)
		_, err := Locate(ctx, h.dir)
		wantCode(t, err, 3, "repository-redirected")
	})
	for _, name := range []string{"objects", "refs"} {
		t.Run("H15_"+name+"_link", func(t *testing.T) {
			h := newRepo(t)
			h.write("a.txt", "mine\n")
			h.commit()
			os.RemoveAll(filepath.Join(h.dir, ".git", name))
			os.Symlink(filepath.Join(victim.dir, ".git", name), filepath.Join(h.dir, ".git", name))
			_, err := Locate(ctx, h.dir)
			wantCode(t, err, 3, "repository-redirected")
		})
	}
	// Git follows a link anywhere below the first level too, so any symlink inside the git
	// directory is refused, however deep.
	for _, c := range []struct{ name, sub string }{
		{"H15_objects_pack_link", "objects/pack"},
		{"H15_refs_heads_link", "refs/heads"},
		{"H15_objects_info_link", "objects/info"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newRepo(t)
			h.write("a.txt", "mine\n")
			h.commit()
			victim := newRepo(t)
			victim.write("private.txt", "not for this audit\n")
			victim.commit()
			gitIn(t, victim.dir, "gc", "-q")
			p := filepath.Join(h.dir, ".git", filepath.FromSlash(c.sub))
			os.RemoveAll(p)
			if err := os.Symlink(filepath.Join(victim.dir, ".git", filepath.FromSlash(c.sub)), p); err != nil {
				t.Fatal(err)
			}
			_, err := Locate(ctx, h.dir)
			wantCode(t, err, 3, "repository-redirected")
		})
	}
	t.Run("H15_loose_object_dir_and_ref_file_links", func(t *testing.T) {
		for _, c := range []string{"loose-dir", "ref-file"} {
			h := newRepo(t)
			h.write("a.txt", "mine\n")
			h.commit()
			gitIn(t, h.dir, "branch", "other")
			if c == "loose-dir" {
				objs := filepath.Join(h.dir, ".git", "objects")
				ents, _ := os.ReadDir(objs)
				for _, e := range ents {
					if len(e.Name()) == 2 {
						os.Rename(filepath.Join(objs, e.Name()), filepath.Join(t.TempDir(), "moved"))
						os.Symlink(t.TempDir(), filepath.Join(objs, e.Name()))
						break
					}
				}
			} else {
				p := filepath.Join(h.dir, ".git", "refs", "heads", "other")
				os.Remove(p)
				os.Symlink(filepath.Join(h.dir, ".git", "refs", "heads", "main"), p)
			}
			_, err := Locate(ctx, h.dir)
			wantCode(t, err, 3, "repository-redirected")
		}
	})
	t.Run("walk_honours_the_time_limit", func(t *testing.T) {
		h := newRepo(t)
		h.write("a.txt", "mine\n")
		h.commit()
		extra := filepath.Join(h.dir, ".git", "extra")
		os.MkdirAll(extra, 0o755)
		for i := 0; i < 1100; i++ {
			os.WriteFile(filepath.Join(extra, fmt.Sprintf("f%04d", i)), nil, 0o644)
		}
		expired, cancel := context.WithDeadline(ctx, time.Unix(1, 0))
		defer cancel()
		// The walk itself stops on the time limit, before any Git call could.
		_, err := gitDirIsPlain(expired, filepath.Join(h.dir, ".git"))
		wantCode(t, err, 6, "time-limit")
		_, err = Locate(expired, h.dir)
		wantCode(t, err, 6, "time-limit")
		if _, err := Locate(ctx, h.dir); err != nil {
			t.Fatalf("a large git directory with no link was refused: %v", err)
		}
	})
	t.Run("H15_head_and_packed_refs_link", func(t *testing.T) {
		for _, name := range []string{"HEAD", "packed-refs"} {
			h := newRepo(t)
			h.write("a.txt", "mine\n")
			h.commit()
			p := filepath.Join(h.dir, ".git", name)
			os.Remove(p)
			os.Symlink(filepath.Join(victim.dir, ".git", "HEAD"), p)
			_, err := Locate(ctx, h.dir)
			wantCode(t, err, 3, "repository-redirected")
		}
	})
	t.Run("H15_alternates", func(t *testing.T) {
		h := newRepo(t)
		h.write("a.txt", "mine\n")
		h.commit()
		os.MkdirAll(filepath.Join(h.dir, ".git", "objects", "info"), 0o755)
		os.WriteFile(filepath.Join(h.dir, ".git", "objects", "info", "alternates"), []byte(filepath.Join(victim.dir, ".git", "objects")+"\n"), 0o644)
		_, err := Locate(ctx, h.dir)
		wantCode(t, err, 3, "repository-redirected")
	})
	t.Run("H15_gitdir_file", func(t *testing.T) {
		d, _ := filepath.EvalSymlinks(t.TempDir())
		os.WriteFile(filepath.Join(d, ".git"), []byte("gitdir: "+filepath.Join(victim.dir, ".git")+"\n"), 0o644)
		_, err := Locate(ctx, d)
		wantCode(t, err, 3, "gitdir-file")
	})
	t.Run("H15_gitdir_link", func(t *testing.T) {
		d, _ := filepath.EvalSymlinks(t.TempDir())
		os.Symlink(filepath.Join(victim.dir, ".git"), filepath.Join(d, ".git"))
		_, err := Locate(ctx, d)
		wantCode(t, err, 3, "gitdir-file")
	})
	t.Run("ordinary_repositories_are_accepted", func(t *testing.T) {
		os.MkdirAll(filepath.Join(victim.dir, "sub", "deeper"), 0o755)
		loc, err := Locate(ctx, filepath.Join(victim.dir, "sub", "deeper"))
		if err != nil || loc.Root != victim.dir || loc.GitDir != filepath.Join(victim.dir, ".git") || loc.Bare {
			t.Fatalf("a subdirectory of an ordinary repository: %+v %v", loc, err)
		}
		bare := filepath.Join(t.TempDir(), "bare.git")
		gitIn(t, victim.dir, "clone", "-q", "--bare", victim.dir, bare)
		bare, _ = filepath.EvalSymlinks(bare)
		loc, err = Locate(ctx, bare)
		if err != nil || loc.Root != bare || loc.GitDir != bare || !loc.Bare {
			t.Fatalf("a bare repository: %+v %v", loc, err)
		}
		// A packed repository (packed-refs present) and a repository with its own info directory.
		gitIn(t, victim.dir, "pack-refs", "--all")
		if _, err := Locate(ctx, victim.dir); err != nil {
			t.Fatalf("a repository with packed refs was refused: %v", err)
		}
		link := filepath.Join(t.TempDir(), "link")
		os.Symlink(victim.dir, link)
		if loc, err = Locate(ctx, link); err != nil || loc.Root != victim.dir {
			t.Fatalf("a symlink to the repository: %+v %v", loc, err)
		}
	})
}
