package run

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// StateDir is where run state lives: $CROSSLENS_STATE_DIR when the operator sets it, otherwise the
// platform's per-user state directory.
func StateDir() (string, error) {
	if d := os.Getenv("CROSSLENS_STATE_DIR"); d != "" {
		if !filepath.IsAbs(d) {
			return "", fail(exitInput, "state-dir-relative", "CROSSLENS_STATE_DIR must be an absolute path: %q", d)
		}
		return d, nil
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, "crosslens"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fail(exitInput, "no-state-dir", "set CROSSLENS_STATE_DIR: no per-user state directory found")
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "crosslens"), nil
	}
	return filepath.Join(home, ".local", "state", "crosslens"), nil
}

// CheckOutside refuses, with code 3 and error inside-target, a path that is inside any of the
// roots (the audited repository's root and git directory). It resolves the path to its deepest
// existing ancestor and walks that ancestor up to the filesystem root, comparing each directory
// with each root by device and inode, so symlink aliases, .. segments and case-insensitive file
// systems are covered. A root that no longer exists is skipped: it cannot contain the path, and
// status and preview must stay readable after the repository was moved or deleted. Nothing is
// created.
func CheckOutside(roots []string, p string) error {
	var rootInfo []os.FileInfo
	for _, r := range roots {
		fi, err := os.Stat(r)
		if errors.Is(err, os.ErrNotExist) {
			continue // a repository that is gone cannot contain anything
		}
		if err != nil {
			return fail(exitInput, "repository-unreadable", "cannot examine the audited repository %q: %v", r, err)
		}
		rootInfo = append(rootInfo, fi)
	}
	dir, err := deepestExisting(p)
	if err != nil {
		return err
	}
	for {
		fi, err := os.Stat(dir)
		if err != nil {
			return fail(exitInput, "inside-target", "cannot examine %q", dir)
		}
		for _, ri := range rootInfo {
			if os.SameFile(fi, ri) {
				return fail(exitInput, "inside-target", "%q is inside the audited repository", p)
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

// deepestExisting resolves p component by component, as the operating system would: a symlink is
// followed, and .. applies to the resolved directory. It stops at the first component that does
// not exist. A .. in the part that does not exist yet cannot be resolved and is refused.
func deepestExisting(p string) (string, error) {
	cur := string(filepath.Separator)
	if vol := filepath.VolumeName(p); vol != "" {
		cur = vol + cur
	} else if !filepath.IsAbs(p) {
		wd, err := os.Getwd()
		if err != nil {
			return "", fail(exitInput, "inside-target", "cannot resolve %q", p)
		}
		cur = wd
	}
	comps := strings.Split(filepath.ToSlash(strings.TrimPrefix(p, filepath.VolumeName(p))), "/")
	for i, c := range comps {
		switch c {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next, err := filepath.EvalSymlinks(filepath.Join(cur, c))
		if errors.Is(err, os.ErrNotExist) {
			for _, rest := range comps[i:] {
				if rest == ".." {
					return "", fail(exitInput, "inside-target", "%q has a .. after a part that does not exist", p)
				}
			}
			return cur, nil
		}
		if err != nil {
			return "", fail(exitInput, "inside-target", "cannot resolve %q", p)
		}
		cur = next
	}
	return cur, nil
}
