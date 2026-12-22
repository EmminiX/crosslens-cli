package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func cmdGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Test Author", "GIT_AUTHOR_EMAIL=author@example.com",
		"GIT_COMMITTER_NAME=Test Author", "GIT_COMMITTER_EMAIL=author@example.com")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// mkrepo makes a committed repository and a state directory beside it, and points the command at it.
func mkrepo(t *testing.T, files map[string]string) (repo, state string) {
	t.Helper()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	repo, state = filepath.Join(base, "repo"), filepath.Join(base, "state")
	os.Mkdir(repo, 0o755)
	cmdGit(t, repo, "init", "-q", "-b", "main")
	for p, c := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(repo, p)), 0o755)
		if err := os.WriteFile(filepath.Join(repo, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmdGit(t, repo, "add", "-A")
	cmdGit(t, repo, "commit", "-q", "-m", "one")
	t.Setenv("CROSSLENS_STATE_DIR", state)
	return
}

var ordinary = map[string]string{"README.md": "hello\n", "src/a.go": "package a\n", "docs/notes.txt": "notes\n"}

func prep(t *testing.T, repo string, extra ...string) string {
	t.Helper()
	rc, out, errs := do(append([]string{"prepare", repo, "--ref", "HEAD", "--tier", "T2"}, extra...)...)
	if rc != 0 {
		t.Fatalf("prepare: exit %d, stdout %q, stderr %q", rc, out, errs)
	}
	return strings.TrimSpace(out)
}

func jsonOf(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("not JSON: %q", s)
	}
	return m
}

func wantRefusal(t *testing.T, rc int, out string, exit int, code string) {
	t.Helper()
	if rc != exit || jsonOf(t, out)["error"] != code {
		t.Fatalf("exit %d stdout %q, want exit %d error %s", rc, out, exit, code)
	}
}

func TestPrepare(t *testing.T) {
	t.Run("usage_errors", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		for _, args := range [][]string{
			{"prepare", repo, "--tier", "T1"},                                       // no --ref
			{"prepare", repo, "--ref", "HEAD"},                                      // no --tier
			{"prepare", repo, "--ref", "HEAD", "--tier", "T9"},                      // bad tier
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--lens", "B=chain"}, // B is not declared at T1
			{"prepare", repo, "--ref", "HEAD", "--tier", "T2", "--lens", "A=nonsense"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T2", "--lens", "A=chain", "--lens", "A=contract"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-tokens", "lots"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-usd", "-3"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-usd", "NaN"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-minutes", "nan"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T0", "--worktree"}, // worktree mode is out (Q3)
			{"prepare", repo, "--ref", "HEAD", "--tier", "T0", "--whole-repo=yes"},
			{"prepare", "--ref", "HEAD", "--tier", "T0"},
		} {
			if rc, _, _ := do(args...); rc != 2 {
				t.Errorf("%v: exit %d, want 2", args, rc)
			}
		}
		if _, err := os.Stat(os.Getenv("CROSSLENS_STATE_DIR")); !os.IsNotExist(err) {
			t.Error("a usage error created the state directory")
		}
	})

	t.Run("repeated_budget_flag", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		for _, args := range [][]string{
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-tokens", "1", "--max-tokens", "9"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-usd", "1", "--max-usd", "9"},
			{"prepare", repo, "--ref", "HEAD", "--tier", "T1", "--max-minutes", "1", "--max-minutes", "9"},
		} {
			rc, out, errs := do(args...)
			if rc != 2 {
				t.Errorf("%v: exit %d, want 2; stdout %q stderr %q", args, rc, out, errs)
			}
		}
		if _, err := os.Stat(state); !os.IsNotExist(err) {
			t.Error("a repeated budget flag created the state directory")
		}
	})

	t.Run("refusals_create_nothing", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		rc, out, _ := do("prepare", t.TempDir(), "--ref", "HEAD", "--tier", "T0")
		wantRefusal(t, rc, out, 3, "not-a-repository")
		rc, out, _ = do("prepare", repo, "--ref", "no-such-ref", "--tier", "T0")
		wantRefusal(t, rc, out, 3, "ref-unresolved")
		rc, out, _ = do("prepare", repo, "--ref", "HEAD", "--tier", "T0", "--exclude", "*")
		wantRefusal(t, rc, out, 3, "empty-selection")
		rc, out, _ = do("prepare", repo, "--ref", "HEAD", "--tier", "T0", "--exclude", "[a")
		wantRefusal(t, rc, out, 3, "invalid-exclude")
		if _, err := os.Stat(state); !os.IsNotExist(err) {
			t.Error("a refused prepare created the state directory")
		}
	})

	t.Run("state_inside_target", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		alias := filepath.Join(filepath.Dir(repo), "alias")
		os.Symlink(repo, alias)
		for _, dir := range []string{filepath.Join(repo, "state"), filepath.Join(alias, "state"), filepath.Join(repo, ".git", "state")} {
			t.Setenv("CROSSLENS_STATE_DIR", dir)
			rc, out, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
			wantRefusal(t, rc, out, 3, "inside-target")
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("%s was created", dir)
			}
		}
		if got := cmdGit(t, repo, "status", "--porcelain", "--ignored"); got != "" {
			t.Errorf("the repository was changed: %q", got)
		}
	})

	t.Run("declares_the_run", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		id := prep(t, repo, "--lens", "B=chain", "--max-tokens", "5000", "--max-usd", "1.5", "--exclude", "docs/**")
		rc, out, errs := do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
		if rc != 0 || errs != "" {
			t.Fatal(rc, errs)
		}
		if id2 := strings.TrimSpace(out); id2 == id || strings.Count(out, "\n") != 1 {
			t.Fatalf("second run id %q", out)
		}
		_, sout, _ := do("status", "--run", id, "--json")
		m := jsonOf(t, sout)["manifest"].(map[string]any)
		if m["commit"] != cmdGit(t, repo, "rev-parse", "HEAD") || m["requested_tier"] != "T2" || m["run"] != id {
			t.Fatalf("manifest %v", m)
		}
		if got, _ := json.Marshal(m["passes"]); string(got) != `["A","B"]` {
			t.Fatalf("passes %s", got)
		}
		if got, _ := json.Marshal(m["lenses"]); string(got) != `{"A":"contract","B":"chain"}` {
			t.Fatalf("lenses %s", got)
		}
		if got, _ := json.Marshal(m["budget"]); string(got) != `{"max_tokens":5000,"max_usd":1.5}` {
			t.Fatalf("budget %s", got)
		}
		if got, _ := json.Marshal(m["exclude_globs"]); string(got) != `["docs/**"]` {
			t.Fatalf("exclude_globs %s", got)
		}
		for _, k := range []string{"policy_digest", "snapshot", "tool_version", "created_at", "inventory", "excluded"} {
			if m[k] == nil {
				t.Errorf("manifest has no %s", k)
			}
		}
		fi, _ := os.Stat(filepath.Join(state, "runs", id))
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("run directory mode %v", fi.Mode().Perm())
		}
		// T0 declares pass A only, with its default lens.
		_, sout, _ = do("status", "--run", strings.TrimSpace(out), "--json")
		if p := jsonOf(t, sout)["passes"].(map[string]any); len(p) != 1 || p["A"] == nil {
			t.Fatalf("T0 passes %v", p)
		}
	})

	t.Run("requires_whole_repo_when_the_path_is_not_a_repository_root", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		sub := filepath.Join(repo, "src")

		// Naming a path inside a repository prepares the whole enclosing repository, so
		// prepare refuses until the operator accepts that scope explicitly. The refusal
		// names the path given and the repository root it would prepare.
		rc, out, _ := do("prepare", sub, "--ref", "HEAD", "--tier", "T0")
		wantRefusal(t, rc, out, 3, "not-repository-root")
		if !strings.Contains(out, sub) || !strings.Contains(out, repo) {
			t.Errorf("the refusal must name the path given and the enclosing repository: %q", out)
		}
		if _, err := os.Stat(state); !os.IsNotExist(err) {
			t.Error("a refused prepare created the state directory")
		}

		// --whole-repo accepts that scope: the run is prepared and stderr names the root.
		rc, out, errs := do("prepare", sub, "--ref", "HEAD", "--tier", "T0", "--whole-repo")
		if rc != 0 || strings.TrimSpace(out) == "" {
			t.Fatalf("prepare of a subdirectory with --whole-repo: exit %d stdout %q", rc, out)
		}
		if !strings.Contains(errs, repo) || strings.Count(strings.TrimSpace(errs), "\n") != 0 {
			t.Errorf("stderr must be one line naming the repository root %s: %q", repo, errs)
		}

		// Naming the repository root itself is no walk-up: no flag, stderr stays silent.
		if rc, _, errs := do("prepare", repo, "--ref", "HEAD", "--tier", "T0"); rc != 0 || errs != "" {
			t.Errorf("prepare of the root: exit %d, stderr %q", rc, errs)
		}
	})

	t.Run("holds_no_secret_value", func(t *testing.T) {
		secret := "TOKEN=tok_9f8e7d6c5b4a3210\n"
		repo, state := mkrepo(t, map[string]string{"README.md": "x", ".env": secret, "copy/settings": secret})
		id := prep(t, repo)
		filepath.WalkDir(state, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), "tok_9f8e7d6c5b4a3210") {
					t.Errorf("%s holds the secret value", p)
				}
			}
			return nil
		})
		_, out, _ := do("preview", "--run", id, "--json")
		if strings.Contains(out, "tok_9f8e7d6c5b4a3210") || !strings.Contains(out, `"secret-alias"`) {
			t.Errorf("preview: %s", out)
		}
	})

	t.Run("limits_come_from_the_environment", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		t.Setenv("CROSSLENS_SECRET_GLOBS", "[a")
		rc, out, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
		wantRefusal(t, rc, out, 3, "invalid-secret-glob")
		t.Setenv("CROSSLENS_SECRET_GLOBS", "")
		t.Setenv("CROSSLENS_MAX_FILES", "1")
		id := prep(t, repo)
		_, out, _ = do("preview", "--run", id, "--json")
		sc := jsonOf(t, out)["scope"].(map[string]any)
		if sc["not_captured"].(map[string]any)["files"] != float64(2) || sc["selected"].(map[string]any)["files"] != float64(1) {
			t.Fatalf("scope %v", sc)
		}
	})

	t.Run("a_bad_environment_value_is_exit_3_and_names_the_variable", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		for _, name := range []string{"CROSSLENS_MAX_FILE_BYTES", "CROSSLENS_MAX_FILES", "CROSSLENS_MAX_BYTES", "CROSSLENS_MAX_DEPTH", "CROSSLENS_TIMEOUT_SECONDS"} {
			for _, bad := range []string{"many", "0", "-4", "1.5"} {
				t.Setenv(name, bad)
				rc, out, errs := do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
				wantRefusal(t, rc, out, 3, "invalid-environment")
				if !strings.Contains(out, name) || !strings.Contains(errs, name) {
					t.Errorf("%s=%s: the message does not name the variable: %q %q", name, bad, out, errs)
				}
			}
			t.Setenv(name, "")
		}
		// A time limit that would overflow and wrap to no limit at all, or exceed one day, is refused.
		for _, big := range []string{"86401", "10000000000", "9223372036"} {
			t.Setenv("CROSSLENS_TIMEOUT_SECONDS", big)
			rc, out, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
			wantRefusal(t, rc, out, 3, "invalid-environment")
			if !strings.Contains(out, "CROSSLENS_TIMEOUT_SECONDS") {
				t.Errorf("%s: %s", big, out)
			}
		}
		t.Setenv("CROSSLENS_TIMEOUT_SECONDS", "86400")
		if rc, out, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T0"); rc != 0 {
			t.Fatalf("the largest allowed time limit was refused: %d %s", rc, out)
		}
		t.Setenv("CROSSLENS_TIMEOUT_SECONDS", "")
		os.RemoveAll(state)
		t.Setenv("CROSSLENS_SECRET_GLOBS", "[a")
		rc, out, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T0")
		wantRefusal(t, rc, out, 3, "invalid-secret-glob")
		if !strings.Contains(out, "CROSSLENS_SECRET_GLOBS") {
			t.Errorf("the message does not name CROSSLENS_SECRET_GLOBS: %s", out)
		}
		if _, err := os.Stat(state); !os.IsNotExist(err) {
			t.Error("a refused prepare created the state directory")
		}
	})
}

func TestPreview(t *testing.T) {
	t.Run("text_escapes_names", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"ok.txt": "x", "docs/ctl\x1b[31m\nname.md": "y"})
		id := prep(t, repo)
		rc, out, _ := do("preview", "--run", id)
		if rc != 0 || strings.ContainsAny(out, "\x1b") || strings.Contains(out, "ctl\x1b") || !strings.Contains(out, `docs/ctl\x1b[31m\nname.md`) {
			t.Fatalf("exit %d, output %q", rc, out)
		}
		for _, want := range []string{"selected: 2 files", "excluded:", "not captured: 0", "exposure:", "Provider not known to crosslens", "estimate"} {
			if !strings.Contains(out, want) {
				t.Errorf("preview does not say %q", want)
			}
		}
	})

	t.Run("exposure_is_three_lines", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo)
		rc, out, _ := do("preview", "--run", id)
		i := strings.Index(out, "exposure:")
		if rc != 0 || i < 0 {
			t.Fatalf("exit %d, output %q", rc, out)
		}
		tail := out[i:]
		if strings.Contains(tail, `\n`) || !strings.Contains(tail, "\n  A packet for a harness") || !strings.Contains(tail, "\n  A harness that reads") || !strings.Contains(tail, "\n  crosslens redacts") {
			t.Fatalf("exposure is not three lines: %q", tail)
		}
	})

	t.Run("a_later_commit_changes_nothing_but_the_difference", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		id := prep(t, repo)
		_, before, _ := do("preview", "--run", id, "--json")
		os.WriteFile(filepath.Join(repo, "README.md"), []byte("changed\n"), 0o644)
		cmdGit(t, repo, "commit", "-q", "-am", "two")
		os.WriteFile(filepath.Join(repo, "src/a.go"), []byte("package a // uncommitted\n"), 0o644)
		_, after, _ := do("preview", "--run", id, "--json")
		b, a := jsonOf(t, before), jsonOf(t, after)
		bs, _ := json.Marshal(b["selected"])
		as, _ := json.Marshal(a["selected"])
		if string(bs) != string(as) || a["commit"] != b["commit"] || a["snapshot"] != b["snapshot"] {
			t.Fatalf("the snapshot moved:\n%s\n%s", bs, as)
		}
		w := a["working_tree_difference"].(map[string]any)
		mod, _ := json.Marshal(w["modified"])
		if w["ref_moved"] != true || w["ref_now"] != cmdGit(t, repo, "rev-parse", "HEAD") || string(mod) != `["README.md","src/a.go"]` {
			t.Fatalf("difference %v", w)
		}
		if w0 := b["working_tree_difference"].(map[string]any); w0["ref_moved"] != false || len(w0["modified"].([]any)) != 0 {
			t.Fatalf("difference before any edit: %v", w0)
		}
	})

	t.Run("not_captured_is_visible", func(t *testing.T) {
		repo, _ := mkrepo(t, ordinary)
		t.Setenv("CROSSLENS_MAX_FILES", "2")
		id := prep(t, repo)
		_, out, _ := do("preview", "--run", id)
		if !strings.Contains(out, "not captured: 1 files") || !strings.Contains(out, "can only end partial") {
			t.Fatal(out)
		}
	})
}

func TestStatus(t *testing.T) {
	t.Run("two_runs_from_another_directory", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		a := prep(t, repo)
		b := prep(t, repo, "--exclude", "docs/**")
		wd, _ := os.Getwd()
		defer os.Chdir(wd)
		os.Chdir(t.TempDir())
		for id, selected := range map[string]float64{a: 3, b: 2} {
			rc, out, _ := do("status", "--run", id, "--json")
			d := jsonOf(t, out)
			if rc != 0 || d["run"] != id || d["run_status"] != "prepared" || d["limit_reached"] != false || d["threshold_exceeded"] != false {
				t.Fatalf("%s: exit %d %s", id, rc, out)
			}
			if d["manifest"].(map[string]any)["run"] != id || len(d["manifest"].(map[string]any)["inventory"].([]any)) != int(selected) {
				t.Fatalf("%s returned another run's manifest", id)
			}
			if d["state_dir"] != filepath.Join(state, "runs", id) || d["revision"] != float64(1) {
				t.Fatalf("state %v revision %v", d["state_dir"], d["revision"])
			}
			if p := d["passes"].(map[string]any)["A"].(map[string]any); p["state"] != "open" {
				t.Fatal(p)
			}
		}
		rc, out, _ := do("status", "--run", a)
		if rc != 0 || !strings.Contains(out, "prepared") || !strings.Contains(out, filepath.Join(state, "runs", a)) {
			t.Fatal(out)
		}
	})

	t.Run("unknown_and_missing_run", func(t *testing.T) {
		mkrepo(t, ordinary)
		rc, out, _ := do("status", "--run", "run-000000000000")
		wantRefusal(t, rc, out, 4, "run-not-found")
		rc, out, _ = do("preview", "--run", ".."+"/"+".."+"/etc")
		wantRefusal(t, rc, out, 4, "run-not-found")
		if rc, _, _ := do("status"); rc != 2 {
			t.Errorf("status without --run: exit %d", rc)
		}
	})

	t.Run("H09_planted_state_dir_is_ignored", func(t *testing.T) {
		repo, state := mkrepo(t, map[string]string{"a.txt": "x",
			".crosslens/runs/run-forged/manifest.json": `{"run":"run-forged","repo":"/"}`, ".crosslens/runs/run-forged/events.log": "{}\n"})
		id := prep(t, repo)
		rc, out, _ := do("status", "--run", "run-forged")
		wantRefusal(t, rc, out, 4, "run-not-found")
		// Even when the operator points the state directory at the planted one, the forged run is
		// refused: its log is not a valid revision, so nothing from it is trusted.
		t.Setenv("CROSSLENS_STATE_DIR", filepath.Join(repo, ".crosslens"))
		rc, out, _ = do("status", "--run", "run-forged")
		if rc == 0 {
			t.Fatalf("a forged run was accepted: exit %d %s", rc, out)
		}
		t.Setenv("CROSSLENS_STATE_DIR", state)
		if rc, _, _ := do("status", "--run", id); rc != 0 {
			t.Fatal(rc)
		}
	})

	t.Run("state_moved_inside_the_target_is_refused", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		id := prep(t, repo)
		inside := filepath.Join(repo, "moved")
		if err := os.Rename(state, inside); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CROSSLENS_STATE_DIR", inside)
		for _, c := range []string{"status", "preview"} {
			rc, out, _ := do(c, "--run", id)
			wantRefusal(t, rc, out, 3, "inside-target")
		}
	})
}

func TestPreviewNeverReadsAGoneRefAsUnchanged(t *testing.T) {
	repo, _ := mkrepo(t, ordinary)
	cmdGit(t, repo, "branch", "audited")
	rc, out, _ := do("prepare", repo, "--ref", "audited", "--tier", "T0")
	if rc != 0 {
		t.Fatal(rc, out)
	}
	id := strings.TrimSpace(out)
	_, out, _ = do("preview", "--run", id, "--json")
	if w := jsonOf(t, out)["working_tree_difference"].(map[string]any); w["ref_moved"] != false || w["ref_gone"] != false {
		t.Fatalf("before: %v", w)
	}
	cmdGit(t, repo, "branch", "-D", "audited")
	_, out, _ = do("preview", "--run", id, "--json")
	if w := jsonOf(t, out)["working_tree_difference"].(map[string]any); w["ref_moved"] != true || w["ref_gone"] != true || w["ref_now"] != "" {
		t.Fatalf("after the ref was deleted: %v", w)
	}
	_, text, _ := do("preview", "--run", id)
	if !strings.Contains(text, "ref moved true (ref no longer resolves: true)") {
		t.Fatalf("text: %s", text)
	}
}

// A run directory that sits inside the audited repository, directly or through a link, is refused
// before the lock or recovery can write anything there.
func TestStatusWritesNothingInsideTheTarget(t *testing.T) {
	snapshotDir := func(dir string) string {
		var b strings.Builder
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if fi, e := os.Lstat(p); err == nil && e == nil {
				b.WriteString(p + " " + fi.ModTime().String() + " " + fi.Mode().String() + "\n")
			}
			return nil
		})
		return b.String()
	}
	t.Run("state_dir_moved_inside", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		id := prep(t, repo)
		inside := filepath.Join(repo, "moved")
		os.Rename(state, inside)
		stray := filepath.Join(inside, "runs", id, "stray.tmp")
		os.WriteFile(stray, []byte("x"), 0o600)
		before := snapshotDir(inside)
		t.Setenv("CROSSLENS_STATE_DIR", inside)
		rc, out, _ := do("status", "--run", id)
		wantRefusal(t, rc, out, 3, "inside-target")
		if after := snapshotDir(inside); after != before {
			t.Fatalf("the refused command wrote inside the target:\n%s\n%s", before, after)
		}
	})
	t.Run("run_directory_is_a_link_into_the_repository", func(t *testing.T) {
		repo, state := mkrepo(t, ordinary)
		id := prep(t, repo)
		hidden := filepath.Join(repo, "hidden")
		os.Rename(filepath.Join(state, "runs", id), hidden)
		os.Symlink(hidden, filepath.Join(state, "runs", id))
		stray := filepath.Join(hidden, "stray.tmp")
		os.WriteFile(stray, []byte("x"), 0o600)
		before := snapshotDir(hidden)
		rc, out, _ := do("status", "--run", id)
		wantRefusal(t, rc, out, 3, "inside-target")
		if snapshotDir(hidden) != before {
			t.Fatal("the refused command wrote inside the target")
		}
		if _, err := os.Stat(stray); err != nil {
			t.Fatal("recovery ran inside the target and deleted a file")
		}
	})
}

// The target's own configuration must not choose what is audited or where the state check looks.
func TestPrepareRefusesARedirectedRepository(t *testing.T) {
	victim, _ := mkrepo(t, map[string]string{"private.txt": "not for this audit\n"})
	hostile, state := mkrepo(t, ordinary)
	t.Setenv("CROSSLENS_STATE_DIR", state)
	cmdGit(t, hostile, "config", "core.worktree", victim)
	rc, out, _ := do("prepare", hostile, "--ref", "HEAD", "--tier", "T0")
	wantRefusal(t, rc, out, 3, "repository-redirected")
	// The state directory inside the named target is not created either, and the target is untouched.
	inside := filepath.Join(hostile, "state8")
	t.Setenv("CROSSLENS_STATE_DIR", inside)
	rc, out, _ = do("prepare", hostile, "--ref", "HEAD", "--tier", "T0")
	if rc != 3 {
		t.Fatalf("exit %d %s", rc, out)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatal("the state directory was created inside the named target")
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("a refused prepare created a state directory")
	}
	// A .git file pointing at another repository is refused too.
	linked := t.TempDir()
	os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: "+filepath.Join(victim, ".git")+"\n"), 0o644)
	t.Setenv("CROSSLENS_STATE_DIR", state)
	rc, out, _ = do("prepare", linked, "--ref", "HEAD", "--tier", "T0")
	wantRefusal(t, rc, out, 3, "gitdir-file")
}

// A repository that was moved or deleted after prepare cannot contain the state directory, so
// status and preview stay readable.
func TestRunStaysReadableWhenTheRepositoryIsGone(t *testing.T) {
	repo, _ := mkrepo(t, ordinary)
	id := prep(t, repo)
	moved := repo + "-moved"
	if err := os.Rename(repo, moved); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status", "--run", id}, {"status", "--run", id, "--json"}, {"preview", "--run", id}, {"preview", "--run", id, "--json"}} {
		if rc, out, errs := do(args...); rc != 0 {
			t.Fatalf("%v: exit %d %s %s", args, rc, out, errs)
		}
	}
	_, out, _ := do("preview", "--run", id, "--json")
	if w := jsonOf(t, out)["working_tree_difference"].(map[string]any); w["ref_gone"] != true || w["ref_moved"] != true {
		t.Fatalf("the difference does not say the repository is gone: %v", w)
	}
	os.RemoveAll(moved)
	if rc, out, _ := do("status", "--run", id); rc != 0 {
		t.Fatalf("after deleting the repository: exit %d %s", rc, out)
	}
}
