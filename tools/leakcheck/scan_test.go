package main

import (
	"fmt"
	"strings"
	"testing"
)

// Test strings are assembled at run time so this file never matches its own patterns.
var (
	zw   = string(rune(0x200b))
	term = "plumber" + "trout" // made-up deny-list term, not a real entry
)

func testScanner(t *testing.T, list string) *Scanner {
	t.Helper()
	deny, err := parseDenylist([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	s, err := newScanner(deny)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func classes(hits []Hit) string {
	var c []string
	for _, h := range hits {
		c = append(c, h.Class)
	}
	return strings.Join(c, ",")
}

func TestGenericClassesCaughtAndCleanSilent(t *testing.T) {
	s := testScanner(t, term+"\n")
	for _, sm := range genericSamples() {
		got := classes(s.ScanText("f.md", sm.text, scanOpts{strict: sm.strict}))
		if !strings.Contains(got, sm.class) {
			t.Errorf("class %s not caught in %q: got %q", sm.class, sm.text, got)
		}
	}
	for _, c := range cleanSamples() {
		if h := s.ScanText("f.md", c, scanOpts{strict: true}); len(h) != 0 {
			t.Errorf("clean sample %q flagged: %v", c, h)
		}
	}
}

func TestDenylistViews(t *testing.T) {
	s := testScanner(t, "# comment\n\n"+term+"\nword:Zq\n")
	cases := map[string]string{
		"raw":         "see " + term + " here",
		"case":        "see " + strings.ToUpper(term),
		"zero-width":  term[:7] + zw + term[7:],
		"full-width":  "ｐ" + term[1:],
		"json-escape": `\u` + fmt.Sprintf("%04x", term[0]) + term[1:], // a real escape, built at run time
		"percent":     "%70" + term[1:],
		"spaced":      strings.Join(strings.Split(term, ""), " "),
		"word":        "the Zq token",
		"affix-gap":   "xplumbe\nrtrouty", // letters on both sides of a line break are still the term
	}
	for name, text := range cases {
		hits := s.ScanText("f.md", text, scanOpts{})
		if len(hits) == 0 || hits[0].Class != "denylist" {
			t.Errorf("view %s not caught: %v", name, hits)
		}
	}
	for _, text := range []string{term[:9], "Zqueue and zq", "plumber and trout, plumbers"} {
		if h := s.ScanText("f.md", text, scanOpts{}); len(h) != 0 {
			t.Errorf("near miss %q flagged: %v", text, h)
		}
	}
}

func TestDenylistHitNamesLineNotTerm(t *testing.T) {
	s := testScanner(t, "# header\n"+term+"\n")
	h := s.ScanText("f.md", "ok\n"+term+"\n", scanOpts{})
	if len(h) != 1 || h[0].Line != 2 || h[0].Entry != 2 {
		t.Fatalf("want one hit at line 2 from list line 2, got %+v", h)
	}
	if strings.Contains(formatHit(h[0]), term) {
		t.Fatalf("hit output leaks the term: %s", formatHit(h[0]))
	}
}

func TestDenylistRejectsShortPlainEntry(t *testing.T) {
	if _, err := parseDenylist([]byte("abc\n")); err == nil {
		t.Fatal("a plain entry under four characters must be refused")
	}
}

func TestEmailAllowAndAttribution(t *testing.T) {
	s := testScanner(t, term+"\n")
	mail := "who" + "@" + "corp.io"
	if h := s.ScanText("f.md", mail, scanOpts{}); classes(h) != "email" {
		t.Errorf("want email hit, got %v", h)
	}
	if h := s.ScanText("f.md", "x@example.com", scanOpts{}); len(h) != 0 {
		t.Errorf("allowed domain flagged: %v", h)
	}
	if h := s.ScanText("THIRD_PARTY.md", mail, scanOpts{attribution: true}); len(h) != 0 {
		t.Errorf("attribution path must skip the email class: %v", h)
	}
	if h := s.ScanText("THIRD_PARTY.md", term, scanOpts{attribution: true}); len(h) != 1 {
		t.Errorf("attribution path must still apply the deny list: %v", h)
	}
}

func TestOctalOutOfRangeStaysAsWritten(t *testing.T) {
	if got := decode(`\777`); got != `\777` {
		t.Errorf("decode(\\777) = %q, want the match left as written", got)
	}
	if got := decode(`\160`); got != "p" {
		t.Errorf("decode(\\160) = %q, want p", got)
	}
}

func TestUndecodable(t *testing.T) {
	s := testScanner(t, term+"\n")
	h := s.ScanItem("bin.dat", []byte{0xff, 0xfe, 0x00, 0x80}, scanOpts{})
	if classes(h) != "undecodable" {
		t.Errorf("want undecodable, got %v", h)
	}
	h = s.ScanItem("bin.dat", append([]byte{0xff, 0x00}, []byte("..."+term+"...")...), scanOpts{binary: true})
	if classes(h) != "denylist" {
		t.Errorf("binary strings must be scanned, got %v", h)
	}
}

func TestPathNameIsScanned(t *testing.T) {
	s := testScanner(t, term+"\n")
	h := s.ScanItem("docs/"+term+".md", []byte("clean"), scanOpts{})
	if len(h) != 1 || h[0].Line != 0 {
		t.Errorf("want one name hit, got %v", h)
	}
}
