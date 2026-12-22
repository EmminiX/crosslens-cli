package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the failure paths of build, run and hostileConfig: every refusal the tool can
// give when the target directory, the source tree or the repository's own layout is hostile.

// writeTree writes files (slash-separated paths) under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildErrorPaths(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string // the source tree; nil means an empty source
		opts    options
		want    string
		prep    func(t *testing.T, dir string) // runs before build, on the target side
		srcPrep func(t *testing.T, src string) // runs before build, on the source side
	}{
		{
			name: "the target path is a regular file",
			want: "not a directory",
			prep: func(t *testing.T, dir string) {
				if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:  "a directory of the build is a regular file in the source",
			files: map[string]string{"config": "x"},
			want:  "not a directory",
		},
		{
			name:  "a secret path of the build is a directory in the source",
			files: map[string]string{".env/child": "x"},
			want:  "is a directory",
		},
		{
			name:  "a symlink of the build exists as a source file",
			files: map[string]string{"docs/external.txt": "x"},
			want:  "file exists",
		},
		{
			name:  "the submodule directory is a regular file in the source",
			files: map[string]string{"vendor": "x"},
			want:  "not a directory",
		},
		{
			name:  "the source tree holds a .git file",
			files: map[string]string{".git": "not a gitfile"},
			want:  "invalid gitfile format",
		},
		{
			name: "the source tree holds a symlink",
			want: "is not a regular file",
			srcPrep: func(t *testing.T, src string) {
				if err := os.Symlink("elsewhere", filepath.Join(src, "a-link")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "a source file cannot be read",
			want: "permission denied",
			srcPrep: func(t *testing.T, src string) {
				full := filepath.Join(src, "locked.txt")
				if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(full, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(full, 0o755) }) // let t.TempDir clean up
			},
		},
		{
			name: "the dirty edit is missing from the source",
			opts: options{dirty: true},
			want: "no such file or directory",
		},
		{
			name: "the markers directory cannot be created",
			opts: options{hostile: true},
			want: "not a directory",
			prep: func(t *testing.T, dir string) {
				if err := os.WriteFile(dir+".markers", []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := t.TempDir()
			writeTree(t, src, tc.files)
			if tc.srcPrep != nil {
				tc.srcPrep(t, src)
			}
			dir := filepath.Join(t.TempDir(), "fix")
			if tc.prep != nil {
				tc.prep(t, dir)
			}
			_, err := build(dir, os.DirFS(src), tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("build() error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestBuildFailsWhenASourceDirectoryCannotBeRead(t *testing.T) {
	src := t.TempDir()
	sub := filepath.Join(src, "locked")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) }) // let t.TempDir clean up
	_, err := build(filepath.Join(t.TempDir(), "fix"), os.DirFS(src), options{})
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("build() error = %v, want it to contain %q", err, "permission denied")
	}
}

func TestRunCannotWriteTheSidecar(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "fix")
	if err := os.Mkdir(dir+".sidecar.json", 0o755); err != nil { // the sidecar path is a directory
		t.Fatal(err)
	}
	var out, errb strings.Builder
	if code := run([]string{"--src", plantedDir, dir}, &out, &errb); code != 1 {
		t.Fatalf("run() exit = %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "is a directory") {
		t.Errorf("stderr = %q, want it to contain %q", errb.String(), "is a directory")
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing printed", out.String())
	}
}

func TestHostileConfigErrorPaths(t *testing.T) {
	// repoPrep builds a default repository in dir, then breaks one path under .git.
	repoPrep := func(breakRepo func(dir string) error) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			if _, err := build(dir, os.DirFS(t.TempDir()), options{}); err != nil {
				t.Fatal(err)
			}
			if err := breakRepo(dir); err != nil {
				t.Fatal(err)
			}
		}
	}
	replaceWithFile := func(pathOf func(dir string) string) func(dir string) error {
		return func(dir string) error {
			if err := os.RemoveAll(pathOf(dir)); err != nil {
				return err
			}
			return os.WriteFile(pathOf(dir), []byte("x"), 0o644)
		}
	}
	cases := []struct {
		name string
		prep func(t *testing.T, dir string)
		want string
	}{
		{
			name: "the directory is not a git repository",
			want: "can only be used inside a git repository",
			prep: func(t *testing.T, dir string) {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "the markers path is a regular file",
			want: "not a directory",
			prep: func(t *testing.T, dir string) {
				if err := os.WriteFile(dir+".markers", []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "the hooks directory is a regular file",
			want: "not a directory",
			prep: repoPrep(replaceWithFile(func(dir string) string {
				return filepath.Join(dir, ".git", "hooks")
			})),
		},
		{
			name: "a hook slot is a directory",
			want: "is a directory",
			prep: repoPrep(func(dir string) error {
				return os.MkdirAll(filepath.Join(dir, ".git", "hooks", "pre-commit"), 0o755)
			}),
		},
		{
			name: "the attributes directory is a regular file",
			want: "not a directory",
			prep: repoPrep(replaceWithFile(func(dir string) string {
				return filepath.Join(dir, ".git", "info")
			})),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "fix")
			if tc.prep != nil {
				tc.prep(t, dir)
			}
			_, _, err := hostileConfig(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("hostileConfig() error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
