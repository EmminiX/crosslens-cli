package main

import (
	"testing"
)

// ===== N11: Escape and invisible-character forms ========================================

func TestReview5_N11_BraceEscape(t *testing.T) {
	s := testScanner(t, term+"\n")
	// Brace escape \u{70} for 'p', which makes "plumbertrout".
	text := `\u{70}` + term[1:]
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("brace escape \\u{70} not caught: %v", hits)
	}
}

func TestReview5_N11_OctalEscape(t *testing.T) {
	s := testScanner(t, term+"\n")
	// Octal \160 for 'p' (160₈ = 112₁₀ = 'p').
	text := `\160` + term[1:]
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("octal escape \\160 not caught: %v", hits)
	}
}

func TestReview5_N11_PctUEscape(t *testing.T) {
	s := testScanner(t, term+"\n")
	// %u0070 encodes 'p'.
	text := `%u0070` + term[1:]
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("%%u escape %%u0070 not caught: %v", hits)
	}
}

func TestReview5_N11_DoublePercent(t *testing.T) {
	s := testScanner(t, term+"\n")
	// %2570: %25 encodes '%', then %70 encodes 'p'. After double decode: 'p'.
	text := `%2570` + term[1:]
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("double percent %%2570 not caught: %v", hits)
	}
}

func TestReview5_N11_HTMLAmpEntity(t *testing.T) {
	s := testScanner(t, term+"\n")
	// &amp;#112;: &amp; decodes to &, leaving &#112; (HTML decimal 112 = 'p').
	// After second HTML decode: 'p'.
	text := `&amp;#112;` + term[1:]
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("HTML amp-entity &amp;#112; not caught: %v", hits)
	}
}

func TestReview5_N11_HangulFiller(t *testing.T) {
	s := testScanner(t, term+"\n")
	// Hangul filler U+3164 is designed to be invisible.
	filler := string(rune(0x3164))
	text := term[:6] + filler + term[6:]
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("Hangul filler U+3164 not stripped: %v", hits)
	}
}

func TestReview5_N11_VariationSelector(t *testing.T) {
	s := testScanner(t, term+"\n"+synthTiny+"\n")
	// Variation selector U+FE0F inside a short term (4 chars, below minSquash).
	// Without stripFormat, "zo" + U+FE0F + "rb" tokenizes to ["zo","rb"], not caught.
	vs := string(rune(0xFE0F))
	text := "zo" + vs + "rb"
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("variation selector U+FE0F in short term not stripped: %v", hits)
	}
}

func TestReview5_N11_CombiningGraphemeJoiner(t *testing.T) {
	s := testScanner(t, term+"\n"+synthTiny+"\n")
	// Combining grapheme joiner U+034F inside a short term. Same tokenization issue.
	cgj := string(rune(0x034F))
	text := "zo" + cgj + "rb"
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("combining grapheme joiner U+034F in short term not stripped: %v", hits)
	}
}

func TestReview5_N11_BraillePatternBlank(t *testing.T) {
	s := testScanner(t, term+"\n"+synthTiny+"\n")
	// Braille pattern blank U+2800 inside a short term. Same tokenization issue.
	bpb := string(rune(0x2800))
	text := "zo" + bpb + "rb"
	hits := s.ScanText("f.md", text, scanOpts{})
	if !hasDenylist(hits) {
		t.Errorf("braille pattern blank U+2800 in short term not stripped: %v", hits)
	}
}

// N11 self-test: the selftest must exercise these new escape and invisible-character forms.
func TestReview5_N11_SelftestExercisesNewForms(t *testing.T) {
	s := testScanner(t, term+"\n")
	rep, err := runSelftest(s, false)
	if err != nil {
		t.Fatal(err)
	}
	// New self-test classes that exercise the new strip and decode behaviour.
	for _, cls := range []string{"adv-brace-escape", "adv-octal-escape", "adv-pctu-escape",
		"adv-double-percent", "adv-amp-entity", "adv-hangul-filler"} {
		if !classCaught(rep, cls) {
			t.Errorf("selftest does not exercise %s", cls)
		}
	}
}
