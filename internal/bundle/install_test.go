package bundle

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// clearConfigDirs unsets every variable that moves a harness's configuration directory.
func clearConfigDirs(t *testing.T) {
	for _, h := range Mapping {
		t.Setenv(h.EnvDir, "")
	}
}

func fixed(out string) Detector { return func(Harness) (string, error) { return out, nil } }

func TestInstallLayout(t *testing.T) {
	paths, data, err := Files()
	if err != nil || len(paths) < 10 {
		t.Fatalf("bundle has %d files: %v", len(paths), err)
	}
	for _, want := range []string{"SKILL.md", "core-contract.md", "lens-contract.md", "lens-control-flow.md", "lens-chain.md", "lens-security.md", "harness/kimi.md"} {
		if _, ok := data[want]; !ok {
			t.Errorf("bundle lacks %s", want)
		}
	}
	clearConfigDirs(t)
	layout := func(t *testing.T, harness, version, wantRoot string) {
		home := t.TempDir()
		res, err := Install(Options{Harness: harness, Home: home, Detect: fixed(version)})
		if err != nil {
			t.Fatal(err)
		}
		if res.InstallRoot != wantRoot || res.Path != filepath.Join(home, filepath.FromSlash(wantRoot)) {
			t.Fatalf("placed at %q (%s), want %s", res.InstallRoot, res.Path, wantRoot)
		}
		for _, p := range paths {
			got, err := os.ReadFile(filepath.Join(res.Path, filepath.FromSlash(p)))
			if err != nil || string(got) != string(data[p]) {
				t.Errorf("%s is missing or differs from the embedded bundle: %v", p, err)
			}
		}
		if _, err := os.Stat(filepath.Join(res.Path, MarkerFile)); err != nil {
			t.Errorf("no marker: %v", err)
		}
		if res.BundleDigest != Digest(data) {
			t.Errorf("digest %s", res.BundleDigest)
		}
		// Installing again over its own directory is allowed and leaves the same bytes.
		if _, err := Install(Options{Harness: harness, Home: home, Detect: fixed(version)}); err != nil {
			t.Errorf("reinstall: %v", err)
		}
		if d := Doctor(Options{Harness: harness, Home: home, Detect: fixed(version)}, nil); d.Bundle != "present" || d.BundleDigest != res.BundleDigest || !d.MatchesBinary {
			t.Errorf("doctor after install: %+v", d)
		}
	}
	t.Run("claude_code", func(t *testing.T) { layout(t, "claude-code", "2.1.4 (Claude Code)\n", ".claude/skills/crosslens") })
	t.Run("codex_cli", func(t *testing.T) { layout(t, "codex-cli", "codex-cli 0.77.0\n", ".codex/skills/crosslens") })

	t.Run("hermes", func(t *testing.T) {
		layout(t, "hermes", "Hermes Agent v0.21.5+5809.g5c975b9 (2026.9.24) · upstream 5c975b9e\n", ".hermes/skills/crosslens")
	})
	t.Run("pi", func(t *testing.T) { layout(t, "pi", "0.99.1\n", ".pi/agent/skills/crosslens") })
	t.Run("kimi", func(t *testing.T) { layout(t, "kimi", "2.1.1\n", ".kimi-code/skills/crosslens") })

	t.Run("refuse_unknown_version", func(t *testing.T) {
		for _, tc := range []struct{ harness, out string }{
			{"claude-code", "1.0.3"}, {"claude-code", "3.0.0"}, {"codex-cli", "0.5.0"}, {"claude-code", "no digits"},
			{"hermes", "0.0.9"}, {"hermes", "1.0.0"}, {"pi", "0.49.9"}, {"pi", "1.0.0"}, {"kimi", "1.9.9"}, {"kimi", "3.0.0"},
		} {
			home := t.TempDir()
			_, err := Install(Options{Harness: tc.harness, Home: home, Detect: fixed(tc.out)})
			var e *Error
			if !errors.As(err, &e) || e.Code != "unknown-harness-version" || e.Exit != 3 {
				t.Errorf("%s %q: %v", tc.harness, tc.out, err)
			}
			if ents, _ := os.ReadDir(home); len(ents) != 0 {
				t.Errorf("%s %q wrote %d entries", tc.harness, tc.out, len(ents))
			}
		}
		// A harness with no mapping yet, and one that cannot be run.
		if _, err := Install(Options{Harness: "plain-api", Home: t.TempDir(), Detect: fixed("1.0.0")}); err == nil || !strings.Contains(err.Error(), "no install mapping") {
			t.Errorf("plain-api: %v", err)
		}
		missing := func(Harness) (string, error) { return "", os.ErrNotExist }
		var e *Error
		if _, err := Install(Options{Harness: "claude-code", Home: t.TempDir(), Detect: missing}); !errors.As(err, &e) || e.Code != "harness-not-found" {
			t.Errorf("not found: %v", err)
		}
	})

	t.Run("refuse_foreign_directory", func(t *testing.T) {
		home := t.TempDir()
		dir := filepath.Join(home, ".claude", "skills", "crosslens")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		mine := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(mine, []byte("someone else's skill\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		o := Options{Harness: "claude-code", Home: home, Detect: fixed("2.1.4")}
		var e *Error
		if _, err := Install(o); !errors.As(err, &e) || e.Code != "foreign-directory" {
			t.Fatalf("foreign directory not refused: %v", err)
		}
		if b, _ := os.ReadFile(mine); string(b) != "someone else's skill\n" {
			t.Fatal("the foreign file was changed")
		}
		// A symlink in its place is foreign too, and its target is left alone.
		other := t.TempDir()
		os.RemoveAll(dir)
		if err := os.Symlink(other, dir); err != nil {
			t.Fatal(err)
		}
		if _, err := Install(o); !errors.As(err, &e) || e.Code != "foreign-directory" {
			t.Fatalf("symlink not refused: %v", err)
		}
		if ents, _ := os.ReadDir(other); len(ents) != 0 {
			t.Fatal("wrote through the symlink")
		}
		// --force replaces it, removing the link and not what it points at.
		o.Force = true
		if _, err := Install(o); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
			t.Fatalf("not replaced by a directory: %v", err)
		}
		if ents, _ := os.ReadDir(other); len(ents) != 0 {
			t.Fatal("force wrote through the symlink")
		}
	})
}

// The two products that answer to "kimi" are never confused: kimi-cli's form is refused, and
// nothing is written.
func TestKimiRefusesKimiCLI(t *testing.T) {
	clearConfigDirs(t)
	home := t.TempDir()
	o := Options{Harness: "kimi", Home: home, Detect: fixed("kimi, version 1.49.0\n")}
	var e *Error
	if _, err := Install(o); !errors.As(err, &e) || e.Code != "wrong-product" || e.Exit != 3 {
		t.Fatalf("install: %v", err)
	}
	if d := Doctor(o, nil); d.Error != "wrong-product" || d.Bundle != "absent" || d.Status != StatusUnverified {
		t.Fatalf("doctor: %+v", d)
	}
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Fatal("a refused install wrote files")
	}
}

// The strings the three real harnesses print on the licence holder's Mac give the versions the
// mapping was checked against.
func TestParseVersionRealOutput(t *testing.T) {
	for out, want := range map[string]Version{
		"Hermes Agent v0.21.5+5809.g5c975b9 (2026.9.24) · upstream 5c975b9e": {0, 21, 5},
		"0.99.1": {0, 99, 1},
		"2.1.1":  {2, 1, 1},
	} {
		if got, ok := ParseVersion(out); !ok || got != want {
			t.Errorf("%q: %v %v, want %v", out, got, ok, want)
		}
	}
}

func TestInstallIsAtomic(t *testing.T) {
	clearConfigDirs(t)
	home := t.TempDir()
	o := Options{Harness: "claude-code", Home: home, Detect: fixed("2.1.4")}
	first, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	// Fail the second rename, the one that moves the new copy in, after the old one is set aside.
	calls := 0
	rename = func(a, b string) error {
		calls++
		if calls == 2 {
			return errors.New("injected failure")
		}
		return os.Rename(a, b)
	}
	defer func() { rename = os.Rename }()
	if _, err := Install(o); err == nil {
		t.Fatal("the injected failure was not reported")
	}
	rename = os.Rename
	if _, err := os.Stat(filepath.Join(first.Path, MarkerFile)); err != nil {
		t.Fatalf("the old install lost its marker: %v", err)
	}
	if d := Doctor(o, nil); d.Bundle != "present" || !d.MatchesBinary {
		t.Fatalf("doctor after the failed replace: %+v", d)
	}
	if ents, _ := os.ReadDir(filepath.Dir(first.Path)); len(ents) != 1 {
		t.Fatalf("stage or aside copies left behind: %d entries", len(ents))
	}
}

func TestInstallHonoursConfigDirectory(t *testing.T) {
	for _, tc := range []struct{ harness, env, version string }{
		{"codex-cli", "CODEX_HOME", "codex-cli 0.77.0"},
		{"claude-code", "CLAUDE_CONFIG_DIR", "2.1.4"},
		{"hermes", "HERMES_HOME", "0.21.5"},
		{"pi", "PI_CODING_AGENT_DIR", "0.99.1"},
		{"kimi", "KIMI_CODE_HOME", "2.1.1"},
	} {
		t.Run(tc.env, func(t *testing.T) {
			clearConfigDirs(t)
			home, cfg := t.TempDir(), t.TempDir()
			t.Setenv(tc.env, cfg)
			o := Options{Harness: tc.harness, Home: home, Detect: fixed(tc.version)}
			res, err := Install(o)
			if err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(cfg, "skills", SkillName)
			if res.Path != want || res.InstallRoot != filepath.ToSlash(want) {
				t.Fatalf("placed at %s (%s), want %s", res.Path, res.InstallRoot, want)
			}
			if _, err := os.Stat(filepath.Join(want, "SKILL.md")); err != nil {
				t.Fatal(err)
			}
			if ents, _ := os.ReadDir(home); len(ents) != 0 {
				t.Fatalf("wrote %d entries under home although %s is set", len(ents), tc.env)
			}
			if d := Doctor(o, nil); d.Bundle != "present" || d.InstallRoot != res.InstallRoot {
				t.Fatalf("doctor: %+v", d)
			}
			// A relative value is refused, and an unknown version still is.
			t.Setenv(tc.env, "relative/dir")
			var e *Error
			if _, err := Install(o); !errors.As(err, &e) || e.Code != "invalid-environment" {
				t.Fatalf("relative %s: %v", tc.env, err)
			}
			t.Setenv(tc.env, cfg)
			o.Detect = fixed("0.0.1")
			if _, err := Install(o); !errors.As(err, &e) || e.Code != "unknown-harness-version" {
				t.Fatalf("unknown version: %v", err)
			}
		})
	}
}

func TestDoctorRefusesEmptyHome(t *testing.T) {
	clearConfigDirs(t)
	dir := t.TempDir()
	t.Chdir(dir)
	// Without a home, the mapped root is relative. A directory there must not be read.
	if err := os.MkdirAll(".claude/skills/crosslens", 0o755); err != nil {
		t.Fatal(err)
	}
	d := Doctor(Options{Harness: "claude-code", Home: "", Detect: fixed("2.1.4 (Claude Code)\n")}, nil)
	if d.Error != "no-home" || d.Message != "no home directory to install under" || d.Bundle != "absent" {
		t.Fatalf("doctor: %+v", d)
	}
}

// TestBundleOutputStability asserts that building the same input twice gives byte-identical output.
// ponytail: install into two distinct homes and reinstall in-place, asserting byte-identical files.
func TestBundleOutputStability(t *testing.T) {
	clearConfigDirs(t)
	for _, tc := range []struct {
		harness string
		version string
	}{
		{"claude-code", "2.1.4\n"},
		{"kimi", "2.1.1\n"},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			home1, home2 := t.TempDir(), t.TempDir()
			o1 := Options{Harness: tc.harness, Home: home1, Detect: fixed(tc.version)}
			o2 := Options{Harness: tc.harness, Home: home2, Detect: fixed(tc.version)}

			res1, err := Install(o1)
			if err != nil {
				t.Fatalf("first install: %v", err)
			}
			res2, err := Install(o2)
			if err != nil {
				t.Fatalf("second install: %v", err)
			}
			if res1.BundleDigest != res2.BundleDigest {
				t.Fatalf("digest mismatch: %s != %s", res1.BundleDigest, res2.BundleDigest)
			}

			files1, ok1 := readInstalled(res1.Path)
			files2, ok2 := readInstalled(res2.Path)
			if !ok1 || !ok2 {
				t.Fatalf("readInstalled: ok1=%v, ok2=%v", ok1, ok2)
			}
			if len(files1) != len(files2) {
				t.Fatalf("file count mismatch: %d != %d", len(files1), len(files2))
			}
			for p, b1 := range files1 {
				b2, ok := files2[p]
				if !ok {
					t.Fatalf("file %s missing from second build", p)
				}
				if !bytes.Equal(b1, b2) {
					t.Fatalf("file %s differs between two builds", p)
				}
			}

			m1, err := os.ReadFile(filepath.Join(res1.Path, MarkerFile))
			if err != nil {
				t.Fatalf("read marker1: %v", err)
			}
			m2, err := os.ReadFile(filepath.Join(res2.Path, MarkerFile))
			if err != nil {
				t.Fatalf("read marker2: %v", err)
			}
			if !bytes.Equal(m1, m2) {
				t.Fatal("marker file differs between two builds")
			}

			// Reinstall over existing directory also leaves byte-identical output.
			res1Re, err := Install(o1)
			if err != nil {
				t.Fatalf("reinstall: %v", err)
			}
			if res1Re.BundleDigest != res1.BundleDigest {
				t.Fatalf("reinstall digest mismatch: %s != %s", res1Re.BundleDigest, res1.BundleDigest)
			}
			files1Re, ok1Re := readInstalled(res1.Path)
			if !ok1Re {
				t.Fatal("readInstalled after reinstall failed")
			}
			if len(files1) != len(files1Re) {
				t.Fatalf("file count mismatch: %d != %d", len(files1), len(files1Re))
			}
			for p, b1 := range files1 {
				bRe, ok := files1Re[p]
				if !ok || !bytes.Equal(b1, bRe) {
					t.Fatalf("file %s changed after reinstall", p)
				}
			}
			m1Re, err := os.ReadFile(filepath.Join(res1.Path, MarkerFile))
			if err != nil || !bytes.Equal(m1, m1Re) {
				t.Fatal("marker changed after reinstall")
			}
		})
	}

	t.Run("files_and_digest", func(t *testing.T) {
		paths1, data1, err1 := Files()
		if err1 != nil {
			t.Fatal(err1)
		}
		if !sort.StringsAreSorted(paths1) {
			t.Fatalf("paths not sorted")
		}
		paths2, data2, err2 := Files()
		if err2 != nil {
			t.Fatal(err2)
		}
		if len(paths1) != len(paths2) {
			t.Fatalf("paths count %d != %d", len(paths1), len(paths2))
		}
		for i, p := range paths1 {
			if paths2[i] != p {
				t.Fatalf("path mismatch at %d: %s != %s", i, p, paths2[i])
			}
			if !bytes.Equal(data1[p], data2[p]) {
				t.Fatalf("data mismatch for %s", p)
			}
		}
		d1 := Digest(data1)
		d2 := Digest(data2)
		if d1 != d2 {
			t.Fatalf("digest mismatch: %s != %s", d1, d2)
		}
	})

	t.Run("table", func(t *testing.T) {
		recs, err := LoadRecords(os.DirFS(repoFile()), "compat/records")
		if err != nil {
			t.Fatal(err)
		}
		t1 := Table(recs, Series)
		t2 := Table(recs, Series)
		if t1 != t2 {
			t.Fatal("table output differs across two builds")
		}
	})
}
