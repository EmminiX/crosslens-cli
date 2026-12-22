package main

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type classResult struct {
	Class  string `json:"class"`
	Caught bool   `json:"caught"`
}

// The summary fields come first so a truncated view of the JSON still shows the verdict.
type selftestReport struct {
	Scope         string        `json:"scope"`
	Denylist      int           `json:"denylist_entries"`
	AllCaught     bool          `json:"all_caught"`
	Missed        []string      `json:"missed"`
	CleanSamples  int           `json:"clean_samples"`
	CleanHits     int           `json:"clean_hits"`
	AttributionOK bool          `json:"attribution_exempts_email_only"`
	Classes       []classResult `json:"classes"`
}

func (r selftestReport) ok() bool {
	return r.CleanHits == 0 && r.AttributionOK && r.AllCaught
}

type recorder struct{ res []classResult }

func (r *recorder) record(class string, caught bool) {
	for i := range r.res {
		if r.res[i].Class == class {
			r.res[i].Caught = r.res[i].Caught && caught
			return
		}
	}
	r.res = append(r.res, classResult{class, caught})
}

// runSelftest builds every violation sample in memory, so nothing private touches the disk,
// and checks that each is caught and that the look-alike clean samples are not.
func runSelftest(s *Scanner, publicOnly bool) (selftestReport, error) {
	var rec recorder
	for _, sm := range genericSamples() {
		hits := s.ScanText("sample", sm.text, scanOpts{strict: sm.strict})
		rec.record(sm.class, hasClass(hits, sm.class))
	}
	clean := cleanSamples()
	if !publicOnly {
		priv, err := privateSamples(s.deny)
		if err != nil {
			return selftestReport{}, err
		}
		for _, p := range priv {
			rec.record(p.class, hasClass(s.ScanText("sample", p.text, scanOpts{}), "denylist"))
		}
		for _, e := range s.deny { // every entry must match its own text, not only the first
			probe := e.text
			if e.word {
				probe = "the " + e.text + " token"
			}
			found := false
			for _, h := range s.ScanText("sample", probe, scanOpts{}) {
				found = found || (h.Class == "denylist" && h.Entry == e.line)
			}
			rec.record("denylist-every-entry", found)
		}
		synth, err := adversarial()
		if err != nil {
			return selftestReport{}, err
		}
		for _, a := range adversarialSamples() {
			rec.record(a.class, hasClass(synth.ScanItem(a.name, a.data, a.o), a.want))
		}
		for _, c := range adversarialClean() {
			if len(synth.ScanText("sample", c, scanOpts{})) != 0 {
				return selftestReport{}, fmt.Errorf("adversarial clean sample was flagged: %q", c)
			}
		}
	}
	rep := selftestReport{Scope: "selftest", Denylist: len(s.deny), AllCaught: true, Missed: []string{}, Classes: rec.res, CleanSamples: len(clean)}
	for _, c := range rec.res {
		if !c.Caught {
			rep.AllCaught = false
			rep.Missed = append(rep.Missed, c.Class)
		}
	}
	for _, c := range clean {
		rep.CleanHits += len(s.ScanText("sample", c, scanOpts{strict: true}))
	}
	// An attribution path is exempt from the email class and from nothing else.
	mail := genericSamples()[5].text
	rep.AttributionOK = len(s.ScanText("sample", mail, scanOpts{attribution: true})) == 0 &&
		len(s.ScanText("sample", mail, scanOpts{})) > 0
	for _, sm := range genericSamples() {
		if sm.class != "email" {
			rep.AttributionOK = rep.AttributionOK &&
				hasClass(s.ScanText("sample", sm.text, scanOpts{attribution: true, strict: sm.strict}), sm.class)
		}
	}
	return rep, nil
}

func hasClass(hits []Hit, class string) bool {
	for _, h := range hits {
		if h.Class == class {
			return true
		}
	}
	return false
}

// privateSamples derive one violation per view from the first plain entry of the real list that
// starts with an ASCII letter. The squashed view applies to entries of minSquash or more, so its
// sample comes from the first such entry and is absent when the list has none.
func privateSamples(deny []entry) ([]sample, error) {
	var out []sample
	for _, e := range deny {
		r, size := utf8.DecodeRuneInString(e.text)
		if e.word || r > unicode.MaxASCII || !unicode.IsLetter(r) {
			continue
		}
		rest := e.text[size:]
		out = []sample{
			{"denylist-raw", "see " + e.text, false},
			{"denylist-zero-width", "see " + string(r) + string(rune(0x200b)) + rest, false},
			{"denylist-full-width", "see " + string(r-'a'+0xff41) + rest, false},
			{"denylist-json-escape", fmt.Sprintf("see \\u%04x%s", r, rest), false},
			{"denylist-percent", fmt.Sprintf("see %%%02x%s", r, rest), false},
		}
		break
	}
	if out == nil {
		return nil, fmt.Errorf("deny list has no plain entry starting with an ASCII letter, so the self-test cannot build its samples")
	}
	for _, e := range deny {
		if !e.word && !e.short() {
			out = append(out, sample{"denylist-squashed", "see " + strings.Join(strings.Split(e.squashed, ""), " "), false})
			break
		}
	}
	return out, nil
}

// The adversarial samples use a made-up term and alias, never the real list. synthFold is an
// entry whose full case fold differs from its lower case.
const (
	synthTerm  = "plumber" + "trout"
	synthFold  = "stra\u00dfe"
	synthShort = "veld-" + "ax" // below minSquash, with a separator of its own
	synthJoin  = "car" + "pet"  // below minSquash, two ordinary words once joined
	synthTiny  = "zo" + "rb"    // four letters: matched only as written
)

func adversarial() (*Scanner, error) {
	deny, err := parseDenylist([]byte(synthTerm + "\nword:Zq\n" + synthFold + "\n" + synthShort + "\n" + synthJoin + "\n" + synthTiny + "\n"))
	if err != nil {
		return nil, err
	}
	return newScanner(deny)
}

// itemSample is scanned like a tree or archive item: its name and its content. want is the hit
// class that proves it was caught, so a sample cannot pass through a check it does not exercise.
type itemSample struct {
	class string
	name  string
	data  []byte
	o     scanOpts
	want  string
}

func adversarialSamples() []itemSample {
	t := synthTerm
	text := func(class, s string) itemSample {
		return itemSample{class, "sample", []byte(s), scanOpts{}, "denylist"}
	}
	bin := func(class string, b []byte, want string) itemSample {
		return itemSample{class, "sample", b, scanOpts{binary: true}, want}
	}
	return []itemSample{
		text("adv-zero-width", t[:7]+string(rune(0x200b))+t[7:]),
		text("adv-full-width", string(rune(0xff50))+t[1:]),
		text("adv-json-escape", "\\u0070"+t[1:]),
		text("adv-brace-escape", "\\u{70}"+t[1:]),
		text("adv-octal-escape", "\\160"+t[1:]),
		text("adv-pctu-escape", "%u0070"+t[1:]),
		text("adv-double-percent", "%2570"+t[1:]),
		text("adv-amp-entity", "&amp;#112;"+t[1:]),
		text("adv-hangul-filler", t[:6]+string(rune(0x3164))+t[6:]),
		text("adv-variation-selector", t[:6]+string(rune(0xFE0F))+t[6:]),
		text("adv-cgj", t[:6]+string(rune(0x034F))+t[6:]),
		text("adv-braille-blank", t[:6]+string(rune(0x2800))+t[6:]),
		text("adv-spaced", strings.Join(strings.Split(t, ""), " ")),
		text("adv-word-alias", "the Zq token"),
		text("adv-escape-newline", "\\u0070"+t[1:7]+"\n"+t[7:]),
		text("adv-affix-gap", "x"+t[:6]+"\n"+t[6:]+"y"),
		text("adv-case-fold", "STRASSE"),
		text("adv-short-whole", "see "+synthJoin),
		text("adv-short-separator", "see VELD_ax"),
		text("adv-short-adjacent", "see car\npet"),
		text("adv-short-zero-width", "see zo"+string(rune(0x200b))+"rb"),
		{"adv-file-name", "docs/" + t + ".md", []byte("clean"), scanOpts{}, "denylist"},
		bin("adv-archive-short-alias", []byte{0xff, 0x00, 'Z', 'q', 0x00}, "denylist"),
		bin("adv-archive-unicode", append([]byte{0xff}, []byte(string(rune(0xff50))+t[1:])...), "denylist"),
		bin("adv-archive-undecodable", []byte{0xff, 0xfe, 0x80}, "undecodable"),
		{"adv-tree-undecodable", "sample", []byte{0xff, 0xfe, 0x80}, scanOpts{}, "undecodable"},
		{"adv-tree-nul-text", "sample", utf16le("see " + synthJoin), scanOpts{}, "undecodable"},
		bin("adv-archive-utf16", append(append([]byte("\x7fELF\xff\x00usage: crosslens validate\x00\x00"), utf16le(t)...),
			[]byte("\x00\x00done\n")...), "denylist"),
	}
}

// utf16le is s in UTF-16, little endian, no byte order mark: the encoding of a Windows string.
func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func adversarialClean() []string {
	// The last three are the declared limit: a four-letter entry is matched only as written, and a
	// five to seven letter one is not matched when split and glued to other letters.
	return []string{synthTerm[:9], "Zqueue and zq", "plumber and trout", synthTerm[:6] + "\nrest of a line",
		"a car and a pet", "zo rb", "xcar\npety"}
}
