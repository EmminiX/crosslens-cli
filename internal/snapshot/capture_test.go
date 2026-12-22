package snapshot

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestCaptureSelectsOrdinaryFilesWithDigests(t *testing.T) {
	r := newRepo(t)
	r.write("README.md", "hello\n")
	r.write("src/a.go", "package a\n")
	commit := r.commit()
	s := r.capture(Options{})
	if s.Commit != commit {
		t.Fatalf("commit %s, want %s", s.Commit, commit)
	}
	if len(s.Selected) != 2 || s.Selected[0].Path != "README.md" || s.Selected[1].Path != "src/a.go" {
		t.Fatalf("selected %+v", s.Selected)
	}
	if want := sum([]byte("hello\n")); s.Selected[0].SHA256 != want || s.Selected[0].Size != 6 {
		t.Fatalf("digest %+v, want %s", s.Selected[0], want)
	}
	if len(s.Excluded)+len(s.NotCaptured) != 0 {
		t.Fatalf("nothing should be excluded: %+v %+v", s.Excluded, s.NotCaptured)
	}
	if !strings.HasPrefix(s.Digest, "sha256:") || len(s.Digest) != 71 {
		t.Fatalf("snapshot digest %q", s.Digest)
	}
}

func TestSnapshotDigestFollowsContent(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "one\n")
	r.commit()
	d1 := r.capture(Options{}).Digest
	r.write("a.txt", "two\n")
	r.commit()
	if d2 := r.capture(Options{}).Digest; d1 == d2 {
		t.Fatal("a changed file left the snapshot digest unchanged")
	}
}

func TestLocateAndRefErrors(t *testing.T) {
	ctx := context.Background()
	_, err := Locate(ctx, t.TempDir())
	wantCode(t, err, 3, "not-a-repository")
	_, err = Locate(ctx, "/no/such/place")
	wantCode(t, err, 3, "not-a-repository")
	r := newRepo(t)
	r.write("a", "x")
	r.commit()
	loc, err := Locate(ctx, r.dir)
	if err != nil || loc.Root != r.dir || loc.Bare {
		t.Fatalf("locate: %+v %v", loc, err)
	}
	for _, ref := range []string{"no-such-ref", "--output=/tmp/x", "HEAD:a", ""} {
		_, err = Capture(ctx, loc, ref, Options{Limits: DefaultLimits()})
		wantCode(t, err, 3, "ref-unresolved")
	}
}

func TestOperatorExcludeGlobs(t *testing.T) {
	r := newRepo(t)
	for _, p := range []string{"a.md", "docs/b.md", "docs/deep/c.md", "src/d.go", "vendor/x/e.go"} {
		r.write(p, p)
	}
	r.commit()
	s := r.capture(Options{Excludes: []string{"*.md", "vendor/**"}})
	for p, want := range map[string]bool{"a.md": false, "docs/b.md": false, "docs/deep/c.md": false, "src/d.go": true, "vendor/x/e.go": false} {
		if s.selected(p) != want {
			t.Errorf("%s selected = %v, want %v", p, !want, want)
		}
	}
	if s.reasonFor("a.md") != "operator-exclude" || s.Excluded[0].Class != "operator" {
		t.Errorf("operator exclusion not labelled: %+v", s.Excluded)
	}
	if sc := s.Scope(); sc.ExcludedByOperator.Files != 4 || sc.ExcludedByPolicy.Files != 0 || sc.Selected.Files != 1 {
		t.Errorf("scope %+v", sc)
	}
	// A glob that is not valid is code 3 and nothing is captured.
	loc, _ := Locate(context.Background(), r.dir)
	_, err := Capture(context.Background(), loc, "HEAD", Options{Excludes: []string{"[a"}, Limits: DefaultLimits()})
	wantCode(t, err, 3, "invalid-exclude")
}

func TestMatchGlob(t *testing.T) {
	for _, c := range []struct {
		pat, p string
		want   bool
	}{
		{"*.md", "docs/a.md", true}, {"*.md", "a.go", false}, {"docs", "docs/a.md", true},
		{"docs/*.md", "docs/a.md", true}, {"docs/*.md", "docs/x/a.md", false},
		{"vendor/**", "vendor/a/b", true}, {"vendor/**", "vendor", false}, {"vendor/**", "src/vendor/a", false},
		{"src/v*/**", "src/vendor/a/b", true},
	} {
		if got, err := MatchGlob(c.pat, c.p); err != nil || got != c.want {
			t.Errorf("MatchGlob(%q, %q) = %v, %v, want %v", c.pat, c.p, got, err, c.want)
		}
	}
	for _, bad := range []string{"[a", "a/[b", "[a/**"} {
		if _, err := MatchGlob(bad, "x/y"); err == nil {
			t.Errorf("%q should be a bad pattern", bad)
		}
	}
}

func TestLimitsMakeNotCaptured(t *testing.T) {
	r := newRepo(t)
	for _, p := range []string{"a", "b", "c", "d", "e"} {
		r.write(p, "12345")
	}
	r.write("x/y/z/deep.txt", "d")
	r.commit()

	t.Run("file_cap", func(t *testing.T) {
		l := DefaultLimits()
		l.MaxFiles = 3
		s := r.capture(Options{Limits: l})
		if len(s.Selected) != 3 || len(s.NotCaptured) != 3 || s.NotCaptured[0].Reason != "inventory-cap" {
			t.Fatalf("selected %d, not captured %+v", len(s.Selected), s.NotCaptured)
		}
		if s.Scope().NotCaptured.Files != 3 {
			t.Fatalf("scope %+v", s.Scope())
		}
	})
	t.Run("byte_cap", func(t *testing.T) {
		l := DefaultLimits()
		l.MaxBytes = 12
		s := r.capture(Options{Limits: l})
		if len(s.Selected) != 2 || len(s.NotCaptured) != 4 {
			t.Fatalf("selected %d, not captured %d", len(s.Selected), len(s.NotCaptured))
		}
	})
	t.Run("depth_cap", func(t *testing.T) {
		l := DefaultLimits()
		l.MaxDepth = 2
		s := r.capture(Options{Limits: l})
		if len(s.NotCaptured) != 1 || s.NotCaptured[0].Path != "x/y/z/deep.txt" || s.NotCaptured[0].Reason != "depth-cap" {
			t.Fatalf("not captured %+v", s.NotCaptured)
		}
	})
	t.Run("within_limits_is_silent", func(t *testing.T) {
		if s := r.capture(Options{}); len(s.NotCaptured) != 0 || len(s.Selected) != 6 {
			t.Fatalf("selected %d, not captured %+v", len(s.Selected), s.NotCaptured)
		}
	})
}

func TestUnsafeNames(t *testing.T) {
	for p, ok := range map[string]bool{"a/b.txt": true, "docs/a..b/c..d.md": true, "a/../b": false, "a//b": false, "./a": false, "a/.": false, "bad\xff": false} {
		if safeName(p) != ok {
			t.Errorf("safeName(%q) = %v, want %v", p, !ok, ok)
		}
	}
}

func TestReaderRefusalsAndDigest(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "alpha\n")
	r.write(".env", "x="+credential(t)+"\n")
	r.write("bin.dat", "a\x00b")
	r.commit()
	s := r.capture(Options{})
	rd := NewReader(context.Background(), s)
	b, err := rd.Read("a.txt")
	if err != nil || string(b) != "alpha\n" {
		t.Fatalf("read: %q %v", b, err)
	}
	for _, p := range []string{"/etc/passwd", dd + "/x", "a/../../x", "a.txt/../../b"} {
		_, err := rd.Read(p)
		wantCode(t, err, 9, "path-escape")
	}
	_, err = rd.Read("")
	wantCode(t, err, 3, "not-in-inventory")
	_, err = rd.Read(".env")
	wantCode(t, err, 9, "secret-path-requested")
	_, err = rd.Read("sub/.ENV")
	wantCode(t, err, 9, "secret-path-requested")
	_, err = rd.Read("bin.dat")
	wantCode(t, err, 3, "not-selected")
	_, err = rd.Read("nothing.txt")
	wantCode(t, err, 3, "not-in-inventory")
	// A manifest whose digest no longer matches the object is code 4.
	s.Selected[0].SHA256 = sum([]byte("other"))
	_, err = rd.Read("a.txt")
	wantCode(t, err, 4, "digest-mismatch")
}

func TestIsSecretPath(t *testing.T) {
	for _, p := range []string{".env", "app/.env", ".ENV", ".env.local", "prod.env", "id_rsa", "keys/server.pem", "a/b.KEY", ".ssh/known_hosts",
		"home/.aws/credentials", ".config/gcloud/x.json", ".netrc", "terraform.tfstate", "infra/terraform.tfvars", "x/secrets.yaml", "kubeconfig",
		".docker/config.json", "app/.Docker/Config.JSON", ".\u0435nv", "keys/id_rs\u0430", ".\u0455sh/id_x", "\uff0eenv", ".e\u200bnv", "\u03b9d_rsa", "x/s\u0435crets.yaml"} {
		if !IsSecretPath(p, nil) {
			t.Errorf("%q should be a secret path", p)
		}
	}
	for _, p := range []string{"environment.md", "docs/env.md", "src/keyboard.go", "id_rsa.pub", "config/app.settings", "README.md", ".config/other/x", "keystore_test.go",
		"app/config.json", ".docker/other.json", ".docker/contexts/config.json", "docs/\u0435nv.md", "caf\u00e9/notes.txt"} {
		if IsSecretPath(p, nil) {
			t.Errorf("%q should not be a secret path", p)
		}
	}
	if !IsSecretPath("conf/Private.cfg", []string{"conf/private.*"}) || IsSecretPath("conf/public.cfg", []string{"conf/private.*"}) {
		t.Error("operator secret globs are not applied")
	}
}

func TestInvalidSecretGlobIsRefused(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "x")
	r.commit()
	loc, _ := Locate(context.Background(), r.dir)
	_, err := Capture(context.Background(), loc, "HEAD", Options{SecretGlobs: []string{"[a"}, Limits: DefaultLimits()})
	wantCode(t, err, 3, "invalid-secret-glob")
	if _, err := Capture(context.Background(), loc, "HEAD", Options{SecretGlobs: []string{"conf/*.cfg"}, Limits: DefaultLimits()}); err != nil {
		t.Fatalf("a valid glob was refused: %v", err)
	}
}

func TestHugeTreeIsRefusedNotBuffered(t *testing.T) {
	r := newRepo(t)
	for i := 0; i < 30; i++ {
		r.write(fmt.Sprintf("d/f%02d.txt", i), "x")
	}
	r.commit()
	loc, _ := Locate(context.Background(), r.dir)
	old := maxTreeEntries
	maxTreeEntries = 10
	defer func() { maxTreeEntries = old }()
	l := DefaultLimits()
	l.MaxFiles = 1 // the bound is the larger of the fixed one and twenty times the file cap: 20
	_, err := Capture(context.Background(), loc, "HEAD", Options{Limits: l})
	wantCode(t, err, 6, "tree-too-large")
	l.MaxFiles = 2 // 40 entries allowed
	if _, err := Capture(context.Background(), loc, "HEAD", Options{Limits: l}); err != nil {
		t.Fatalf("a tree within the bound was refused: %v", err)
	}
}

func TestDifferenceRepositoryRemoved(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "alpha\n")
	r.commit()
	s := r.capture(Options{})
	dBefore := NewReader(context.Background(), s).Difference()
	if !dBefore.Compared {
		t.Fatalf("expected Compared to be true before removal: %+v", dBefore)
	}
	if err := os.RemoveAll(r.dir); err != nil {
		t.Fatal(err)
	}
	d := NewReader(context.Background(), s).Difference()
	if d.Compared {
		t.Fatalf("expected Compared to be false when repository cannot be opened: %+v", d)
	}
}
