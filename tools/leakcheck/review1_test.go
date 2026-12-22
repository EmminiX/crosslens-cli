package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Review round 1 regression tests. Every term is the made-up one from scan_test.go.

// repoRoot is the repository root seen from this package. Built, not written, so this file holds
// no relative path that climbs out of the repository.
var repoRoot = filepath.Join("..", "..")

func hasDenylist(h []Hit) bool { return hasClass(h, "denylist") }

func TestReview1_F1(t *testing.T) {
	s := testScanner(t, term+"\n"+synthFold+"\n")
	esc := `\u` + fmt.Sprintf("%04x", term[0])
	for name, text := range map[string]string{
		"escape-then-newline":    esc + term[1:7] + "\n" + term[7:],
		"extra-letter-each-side": "x" + term[:6] + "\n" + term[6:] + "y",
		"json-newline-escape":    term[:6] + `\n` + term[6:],
		"full-case-fold":         "see STRASSE here",
	} {
		if h := s.ScanText("f.md", text, scanOpts{}); !hasDenylist(h) {
			t.Errorf("%s not caught: %v", name, h)
		}
	}
	for _, text := range []string{term[:6] + "\n" + "other words", "plumber and trout", "strasse"[:5]} {
		if h := s.ScanText("f.md", text, scanOpts{}); len(h) != 0 {
			t.Errorf("clean control %q flagged: %v", text, h)
		}
	}
	rep, err := runSelftest(s, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range []string{"adv-escape-newline", "adv-affix-gap", "adv-case-fold"} {
		if !classCaught(rep, class) {
			t.Errorf("selftest does not catch %s", class)
		}
	}
}

// The authorised limit (plan 6.2 views 4 and 5, as decided in round 2): a plain entry of fewer than
// eight letters or digits is matched as written, with its own separators varied, and when it has
// five to seven also as two or three whole adjacent tokens. It is not matched when split and glued
// to other letters, or spelled one letter at a time.
func TestReview1_F1_ShortTermLimit(t *testing.T) {
	s := testScanner(t, "veld-ax\ncarpet\n"+term+"\n")
	for name, text := range map[string]string{
		"whole":        "see carpet here",
		"hyphen":       "the veld-ax file",
		"underscore":   "the veld_ax file",
		"dot":          "the veld.ax file",
		"space":        "the veld ax file",
		"none":         "the veldax file",
		"escaped-dash": `the veld\u002dax file`,
		"upper":        "the VELD_AX file",
		"two-words":    "my car pet is calm",
		"line-break":   "the car\npet is calm",
	} {
		if h := s.ScanText("f.md", text, scanOpts{}); !hasDenylist(h) {
			t.Errorf("short term, variant %s, not caught: %v", name, h)
		}
	}
	for name, text := range map[string]string{
		"glued-and-split":  "xcar\npety",
		"letter-by-letter": "c a r p e t",
		"other-words":      "a car and a pet",
	} {
		if h := s.ScanText("f.md", text, scanOpts{}); len(h) != 0 {
			t.Errorf("declared limit %s: must not be a hit: %v", name, h)
		}
	}
	// The same shapes are caught for a term of eight or more.
	for _, text := range []string{"plumber trout", "plumber\ntrout", "plumber_trout", "plumber\n\n  trout"} {
		if h := s.ScanText("f.md", text, scanOpts{}); !hasDenylist(h) {
			t.Errorf("long term %q must be caught across whitespace: %v", text, h)
		}
	}
	if adj, tiny := shortCounts(s.deny); adj != 2 || tiny != 0 {
		t.Errorf("shortCounts = %d, %d, want 2, 0", adj, tiny)
	}
}

func classCaught(rep selftestReport, class string) bool {
	for _, c := range rep.Classes {
		if c.Class == class {
			return c.Caught
		}
	}
	return false
}

func TestReview1_F2(t *testing.T) {
	s := testScanner(t, term+"\nword:Zq\n")
	fullWidthP := "\uff50"
	for name, data := range map[string][]byte{
		"short-alias":  {0xff, 0x00, 'Z', 'q', 0x00},
		"unicode":      append([]byte{0xff}, []byte(fullWidthP+term[1:])...),
		"split-runs":   append(append([]byte(term[:7]), 0xff), []byte(term[7:])...),
		"after-nul-nl": append([]byte{0xfe, 0x00, '\n'}, []byte("see "+term)...),
	} {
		if h := s.ScanItem("b.bin", data, scanOpts{binary: true}); !hasDenylist(h) {
			t.Errorf("%s not caught: %v", name, h)
		}
	}
	for _, o := range []scanOpts{{binary: true}, {}} {
		if h := s.ScanItem("b.bin", []byte{0xff, 0xfe, 0x80}, o); !hasClass(h, "undecodable") {
			t.Errorf("undecodable content (binary=%v) must be refused: %v", o.binary, h)
		}
	}
	// A real executable is full of invalid bytes and readable strings. It must not be refused.
	exe := append([]byte{0x7f, 'E', 'L', 'F', 0xff, 0x00}, []byte("usage: crosslens validate")...)
	if h := s.ScanItem("crosslens", exe, scanOpts{binary: true}); len(h) != 0 {
		t.Errorf("a clean binary with readable strings was flagged: %v", h)
	}
	rep, err := runSelftest(s, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range []string{"adv-file-name", "adv-archive-short-alias", "adv-archive-unicode",
		"adv-archive-undecodable", "adv-tree-undecodable"} {
		if !classCaught(rep, class) {
			t.Errorf("selftest does not exercise %s", class)
		}
	}
}

func TestReview1_F3(t *testing.T) {
	dir := repo(t)
	name := "docs/" + term[:7] + "-" + term[7:] + ".md" // the squashed view is what catches this path
	writeFile(t, filepath.Join(dir, name), "a "+string(rune(0x2014))+" b\n"+term+"\n")
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n")
	gitIn(t, "add", ".")
	for _, args := range [][]string{{"--tree"}, {"--json", "--tree"},
		{"--allowlist", "release/allowlist.txt", "--tree"}, {"--allowlist", "release/allowlist.txt", "--json", "--tree"}} {
		rc, out, errs := do(args...)
		if rc != 1 {
			t.Fatalf("%v: want exit 1, got %d", args, rc)
		}
		for _, w := range []string{term[:7], term[7:]} {
			if strings.Contains(out+errs, w) {
				t.Errorf("%v: output contains part of the denied term %q:\n%s%s", args, w, out, errs)
			}
		}
	}
	// The other hits on the same path are still reported, under an opaque label.
	_, out, _ := do("--tree")
	if !strings.Contains(out, "em-dash") || !strings.Contains(out, "denylist entry 2") {
		t.Errorf("hits on the redacted path are missing:\n%s", out)
	}
}

func TestReview1_F4(t *testing.T) {
	dir := repo(t)
	mail := "who" + "@" + "corp.io"
	writeFile(t, filepath.Join(dir, "third_party/m/LICENSE"), "a "+mail+"\n")
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| THIRD_PARTY.md | record |\n| third_party/m/LICENSE | probe |\n")
	allow := filepath.Join(dir, "release/allowlist.txt")
	writeFile(t, allow, "[tree]\n**\n[attribution]\nTHIRD_PARTY.md\n")
	gitIn(t, "add", ".")
	writeFile(t, allow, "[tree]\n**\n[attribution]\nTHIRD_PARTY.md\nthird_party/m/LICENSE\n") // not staged
	if rc, out, _ := do("--tree"); rc != 1 || !strings.Contains(out, "third_party/m/LICENSE:1: email") {
		t.Fatalf("an unstaged exemption must not apply: rc %d %q", rc, out)
	}
	gitIn(t, "add", "release/allowlist.txt")
	if rc, out, _ := do("--tree"); rc != 0 {
		t.Fatalf("the staged exemption applies: rc %d %q", rc, out)
	}
	// The path check reads the staged policy as well: shrinking it on disk changes nothing.
	writeFile(t, allow, "[tree]\nTHIRD_PARTY.md\n")
	if rc, out, _ := do("--allowlist", "release/allowlist.txt", "--tree"); rc != 0 {
		t.Fatalf("the staged allowlist decides: rc %d %q", rc, out)
	}
}

// tent is one tar entry: a header and, for a regular file, its body.
type tent struct {
	h    tar.Header
	body string
}

func tarOf(t *testing.T, entries ...tent) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := e.h
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	return buf.Bytes()
}

func reg(name, body string) tent {
	return tent{h: tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644}, body: body}
}

func gzipOf(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func zipOf(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(body))
	zw.Close()
	return buf.Bytes()
}

// scanArchive writes b as one archive file and scans it, returning exit code and combined output.
func scanArchive(t *testing.T, file string, b []byte) (int, string) {
	t.Helper()
	dist := t.TempDir()
	writeFile(t, filepath.Join(dist, file), string(b))
	rc, out, errs := do("--archives", dist)
	return rc, out + errs
}

func TestReview1_F5(t *testing.T) {
	repo(t)
	clean := reg("crosslens", "binary body")
	link := func(typ byte, target string) tent {
		return tent{h: tar.Header{Name: "README.md", Typeflag: typ, Linkname: target, Mode: 0o644}}
	}
	deep := gzipOf(t, tarOf(t, reg("crosslens", term)))
	for i := 0; i < 6; i++ {
		deep = gzipOf(t, deep)
	}
	for name, c := range map[string]struct {
		tarball []byte
		want    string
	}{
		"symlink-target":  {tarOf(t, clean, link(tar.TypeSymlink, term)), "denylist"},
		"hardlink-target": {tarOf(t, clean, link(tar.TypeLink, term)), "denylist"},
		"user-name":       {tarOf(t, clean, tent{h: tar.Header{Name: "LICENSE", Typeflag: tar.TypeReg, Uname: term}}), "denylist"},
		"nested-gzip":     {tarOf(t, clean, reg("crosslens.exe", string(gzipOf(t, tarOf(t, reg("x", term)))))), "denylist"},
		"nested-zip":      {tarOf(t, clean, reg("crosslens.exe", string(zipOf(t, "x", term)))), "denylist"},
		"unsupported":     {tarOf(t, clean, reg("crosslens.exe", "BZh91AY&SY")), "unsupported-archive"},
		"too-deep":        {tarOf(t, clean, reg("crosslens.exe", string(deep))), "archive-limit"},
		"device":          {tarOf(t, clean, tent{h: tar.Header{Name: "dev", Typeflag: tar.TypeChar, Mode: 0o644}}), "unsupported-entry"},
	} {
		rc, out := scanArchive(t, "x.tar", c.tarball)
		if rc != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: want exit 1 with %s, got %d:\n%s", name, c.want, rc, out)
		}
		if strings.Contains(out, term) {
			t.Errorf("%s: output leaks the term:\n%s", name, out)
		}
	}
	// Positive controls: the same shapes without the violation are clean.
	okTar := tarOf(t, clean, link(tar.TypeSymlink, "crosslens"))
	if rc, out := scanArchive(t, "ok.tar", okTar); rc != 0 {
		t.Errorf("clean symlink: rc %d %s", rc, out)
	}
	nested := tarOf(t, clean, reg("crosslens.exe", string(gzipOf(t, tarOf(t, reg("x", "fine"))))))
	if rc, out := scanArchive(t, "ok.tar", nested); rc != 0 {
		t.Errorf("clean nested archive: rc %d %s", rc, out)
	}
}

func TestReview1_F6(t *testing.T) {
	fake := t.TempDir()
	writeFile(t, filepath.Join(fake, "go"), "#!/bin/sh\necho go1.0.0\n")
	if err := os.Chmod(filepath.Join(fake, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "acceptance/build.sh", "m0")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "PATH="+fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 7 || !strings.Contains(string(out), "toolchain") {
		t.Fatalf("a wrong Go version must stop the build with exit 7: %v\n%s", err, out)
	}
}

func TestReview1_F7(t *testing.T) {
	esc := `\u` + fmt.Sprintf("%04x", term[0]) + term[1:]
	if !strings.HasPrefix(esc, `\u`) || esc == term {
		t.Fatalf("the case must contain a real escape: %q", esc)
	}
	if got := decode(esc); got != term {
		t.Fatalf("decode(%q) = %q, want the term", esc, got)
	}
	if h := testScanner(t, term+"\n").ScanText("f.md", esc, scanOpts{}); !hasDenylist(h) {
		t.Fatal("an escaped term must be caught")
	}
}

// A gate prover started without a gate name used to print a usage line and exit 0 under Bash 3.2,
// because the argument was expanded after lib.sh installed its EXIT trap.
func TestReview1_ProveGatesArgs(t *testing.T) {
	for name, args := range map[string][]string{
		"no-argument":    {"acceptance/prove-gates.sh"},
		"empty-argument": {"acceptance/prove-gates.sh", ""},
		"two-arguments":  {"acceptance/prove-gates.sh", "m0", "m1"},
	} {
		cmd := exec.Command("bash", args...)
		cmd.Dir = repoRoot
		out, err := cmd.CombinedOutput()
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 2 || !strings.Contains(string(out), "usage: prove-gates.sh") {
			t.Errorf("%s: want exit 2 and a usage line, got %v\n%s", name, err, out)
		}
	}
}

// THIRD_PARTY.md says the dependency licence text is kept under third_party/. It must be, and
// every file kept there must have its row.
func TestReview1_F10(t *testing.T) {
	record, err := os.ReadFile(filepath.Join(repoRoot, "THIRD_PARTY.md"))
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	err = filepath.WalkDir(filepath.Join(repoRoot, "third_party"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(repoRoot, p)
			kept = append(kept, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil || len(kept) == 0 {
		t.Fatalf("no licence text under third_party/: %v", err)
	}
	for _, p := range kept {
		if !strings.Contains(string(record), "`"+p+"`") {
			t.Errorf("%s has no row in THIRD_PARTY.md", p)
		}
	}
}
