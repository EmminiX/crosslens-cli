package main

import (
	"strings"
	"testing"
)

// fakeELF is an executable by magic and by a NUL byte, with each part on its own run.
func fakeELF(parts ...string) []byte {
	b := []byte("\x7fELF\x02\x01\x01\x00")
	for _, p := range parts {
		b = append(b, 0)
		b = append(b, p...)
	}
	return b
}

// Built at run time so this file never matches its own patterns.
var (
	em = string(rune(0x2014))
	en = string(rune(0x2013))
	up = ".." + "/"
)

func TestExecutableViewCatchesRealLeaks(t *testing.T) {
	s := testScanner(t, term+"\n")
	for name, c := range map[string]struct{ part, class string }{
		"abs-path":    {"/Us" + "ers/someone/x", "abs-path"},
		"home-path":   {"~" + "/.config/x", "home-path"},
		"parent-path": {up + "x", "parent-path"},
		"em-dash":     {"a" + em + "b", "em-dash"},
		"en-dash":     {"a" + en + "b", "en-dash"},
		"deny-utf8":   {"built by " + term, "denylist"},
		"deny-utf16":  {string(utf16le("built by " + term)), "denylist"},
		"email":       {"me@" + "corp.io", "email"},
		"transcript":  {".claude/" + "projects/x", "transcript-path"},
	} {
		got := classes(s.ScanItem("crosslens", fakeELF(c.part), scanOpts{binary: true}))
		if !strings.Contains(got, c.class) {
			t.Errorf("%s: class %s not caught, got %q", name, c.class, got)
		}
	}
}

func TestExecutableViewIgnoresChanceProse(t *testing.T) {
	s := testScanner(t, term+"\n")
	data := fakeELF("plain machine string", "not-an-address"+at+"x.io")
	if h := s.ScanItem("crosslens", data, scanOpts{binary: true}); len(h) != 0 {
		t.Errorf("chance prose hit in an executable: %v", h)
	}
}

func TestProseClassesStillApplyOutsideExecutables(t *testing.T) {
	s := testScanner(t, term+"\n")
	got := classes(s.ScanItem("notes.txt", []byte("a"+em+"b "+up+"x ~"+"/xs"), scanOpts{binary: true}))
	for _, c := range []string{"em-dash", "parent-path", "home-path"} {
		if !strings.Contains(got, c) {
			t.Errorf("class %s lost for text: %q", c, got)
		}
	}
}

// A made-up entry with a separator of its own, so it also has a loose form. Its squashed form is
// 6 letters, like the entries that matched by chance: no whole-item squash view applies.
const looseEntry = "plum-bo\n"

func TestExecutableLooseEntryCountsOnlyWhenAlone(t *testing.T) {
	s := testScanner(t, looseEntry)
	hit := func(parts ...string) bool {
		return strings.Contains(classes(s.ScanItem("crosslens", fakeELF(parts...), scanOpts{binary: true})), "denylist")
	}
	if !hit("built with plumbo here") || !hit("a/plum_bo/b") {
		t.Error("an entry standing alone between separators must hit (UTF-8)")
	}
	if !hit(string(utf16le("built with plumbo here"))) {
		t.Error("an entry standing alone between separators must hit (UTF-16)")
	}
	if hit("t/dns/dnsmesplumbockbytes", "*dnsmesplumborser", string(utf16le("t/dns/dnsmesplumbockclass"))) {
		t.Error("a loose match inside a longer run of letters must be silent")
	}
	if !hit("xplum-boy") {
		t.Error("an exact match inside a longer run must still hit")
	}
	text := classes(s.ScanItem("notes.txt", []byte("dnsmesplumbockbytes"), scanOpts{binary: true}))
	if !strings.Contains(text, "denylist") {
		t.Error("outside an executable a loose match inside a longer run must still hit")
	}
}

var at = "@"

func TestExecutableEmailNeedsTwoCharacterDomainLabel(t *testing.T) {
	s := testScanner(t, term+"\n")
	got := func(a string) string { return classes(s.ScanItem("crosslens", fakeELF(a), scanOpts{binary: true})) }
	if !strings.Contains(got("me@"+"corp.io"), "email") {
		t.Error("an address with a real domain label must hit")
	}
	for _, chance := range []string{"ZLa" + at + "a.aL", "M" + at + "G.FY", "me" + at + "a.io"} { // the last one is the accepted gap
		if g := got(chance); strings.Contains(g, "email") {
			t.Errorf("chance bytes %q flagged: %s", chance, g)
		}
	}
	if !strings.Contains(classes(s.ScanItem("notes.txt", []byte("me"+at+"a.io"), scanOpts{binary: true})), "email") {
		t.Error("the same address in text must still hit")
	}
}

// Raw bytes of an archive remain in the normal view. Only a file carrying executable magic gets
// the two executable-specific rules.
func TestRawArchiveBytesKeepTheNormalView(t *testing.T) {
	s := testScanner(t, looseEntry)
	o := scanOpts{binary: true, raw: true}
	raw := append([]byte{0xff, 0x00}, []byte("dnsmesplumbockbytes me"+at+"a.io a"+em+"b "+up+"x")...)
	got := classes(s.ScanItem("a.tar.gz", raw, o))
	for _, class := range []string{"denylist", "email", "em-dash", "parent-path"} {
		if !strings.Contains(got, class) {
			t.Errorf("raw archive bytes lost normal %s check: %q", class, got)
		}
	}
}
