package run

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckOutside(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	repo := filepath.Join(base, "repo")
	os.MkdirAll(filepath.Join(repo, "sub"), 0o755)
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	os.MkdirAll(filepath.Join(base, "elsewhere"), 0o755)
	os.Symlink(repo, filepath.Join(base, "alias"))
	os.Symlink(filepath.Join(repo, "sub"), filepath.Join(base, "elsewhere", "into-sub"))
	os.Symlink(filepath.Join(base, "elsewhere"), filepath.Join(repo, "back-out"))
	roots := []string{repo, filepath.Join(repo, ".git")}

	inside := []struct{ name, path string }{
		{"direct", filepath.Join(repo, "state")},
		{"the root itself", repo},
		{"deep and missing", filepath.Join(repo, "a", "b", "c", "state")},
		{"symlink alias", filepath.Join(base, "alias", "state")},
		{"dotdot out and back in", base + "/elsewhere/../repo/state"},
		{"dotdot through a link into the repo", base + "/elsewhere/into-sub/../state"},
		{"existing subdirectory", filepath.Join(repo, "sub")},
	}
	for _, c := range inside {
		t.Run("inside/"+c.name, func(t *testing.T) {
			var e *Error
			if err := CheckOutside(roots, c.path); !errors.As(err, &e) || e.Exit != 3 || e.Code != "inside-target" {
				t.Fatalf("%s was not refused: %v", c.path, err)
			}
		})
	}
	outside := []struct{ name, path string }{
		{"sibling", filepath.Join(base, "state")},
		{"sibling missing deep", filepath.Join(base, "x", "y", "state")},
		{"inside a link that leaves the repo", filepath.Join(repo, "back-out", "state")},
		{"dotdot staying outside", base + "/elsewhere/../state"},
		{"similar name", filepath.Join(base, "repo-state")},
	}
	for _, c := range outside {
		t.Run("outside/"+c.name, func(t *testing.T) {
			if err := CheckOutside(roots, c.path); err != nil {
				t.Fatalf("%s was refused: %v", c.path, err)
			}
		})
	}
	t.Run("relative", func(t *testing.T) {
		wd, _ := os.Getwd()
		defer os.Chdir(wd)
		os.Chdir(repo)
		if err := CheckOutside(roots, "state"); err == nil {
			t.Fatal("a relative path inside the repository was accepted")
		}
		os.Chdir(base)
		if err := CheckOutside(roots, "state"); err != nil {
			t.Fatal(err)
		}
		if err := CheckOutside(roots, "repo/state"); err == nil {
			t.Fatal("a relative path into the repository was accepted")
		}
	})
	t.Run("dotdot_after_a_missing_part", func(t *testing.T) {
		if err := CheckOutside(roots, base+"/missing/../state"); err == nil {
			t.Fatal("an unresolvable path was accepted")
		}
	})
	t.Run("a_root_that_is_gone_contains_nothing", func(t *testing.T) {
		gone := []string{filepath.Join(base, "moved-away"), filepath.Join(base, "moved-away", ".git")}
		if err := CheckOutside(gone, filepath.Join(base, "state")); err != nil {
			t.Fatalf("a missing repository blocked the check: %v", err)
		}
		// The roots that still exist are still checked.
		if err := CheckOutside(append(gone, repo), filepath.Join(repo, "state")); err == nil {
			t.Fatal("a root that exists was skipped along with the missing ones")
		}
	})
	t.Run("nothing_is_created", func(t *testing.T) {
		CheckOutside(roots, filepath.Join(repo, "q", "state"))
		if _, err := os.Stat(filepath.Join(repo, "q")); !os.IsNotExist(err) {
			t.Fatal("the check created a directory")
		}
	})
}

func TestStateDir(t *testing.T) {
	t.Run("crosslens_state_dir_absolute", func(t *testing.T) {
		t.Setenv("CROSSLENS_STATE_DIR", "/ops/state")
		if d, err := StateDir(); err != nil || d != "/ops/state" {
			t.Fatalf("d=%q err=%v", d, err)
		}
	})

	t.Run("crosslens_state_dir_relative_refused", func(t *testing.T) {
		t.Setenv("CROSSLENS_STATE_DIR", "relative/state")
		_, err := StateDir()
		var e *Error
		if !errors.As(err, &e) || e.Exit != 3 || e.Code != "state-dir-relative" {
			t.Fatalf("expected state-dir-relative exit 3, got: %v", err)
		}
	})

	t.Run("xdg_state_home_absolute", func(t *testing.T) {
		t.Setenv("CROSSLENS_STATE_DIR", "")
		t.Setenv("XDG_STATE_HOME", "/xdg")
		if d, err := StateDir(); err != nil || d != "/xdg/crosslens" {
			t.Fatalf("d=%q err=%v", d, err)
		}
	})

	t.Run("xdg_state_home_relative_ignored", func(t *testing.T) {
		t.Setenv("CROSSLENS_STATE_DIR", "")
		t.Setenv("XDG_STATE_HOME", "relative/xdg")
		d, err := StateDir()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.HasPrefix(d, "relative/xdg") || !filepath.IsAbs(d) {
			t.Fatalf("relative XDG_STATE_HOME was not ignored: %s", d)
		}
	})
}
