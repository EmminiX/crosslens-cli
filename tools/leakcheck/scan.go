package main

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/EmminiX/crosslens-cli/internal/redact"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

//go:embed patterns.txt
var patternsFile string

// Hit locates a violation. A deny-list hit carries the entry's line number in the list, never the term.
type Hit struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Class  string `json:"class"`
	Entry  int    `json:"entry,omitempty"`
	Binary bool   `json:"binary"`
}

func formatHit(h Hit) string {
	if h.Entry > 0 {
		return fmt.Sprintf("%s:%d: %s entry %d", h.File, h.Line, h.Class, h.Entry)
	}
	return fmt.Sprintf("%s:%d: %s", h.File, h.Line, h.Class)
}

type scanOpts struct {
	strict       bool // also apply the strict lesson patterns
	attribution  bool // the path is a declared attribution location: no generic email check
	owner        bool // the path may hold a deny-list entry explicitly marked owner:
	binary       bool // content that is not text is a binary: scan its readable runs, refuse it if it has none
	archive      bool // scan is over shipped archive members, so binary-member policy applies
	binaryMember bool // a binary archive member: deny list, home paths and absolute paths
	container    bool // raw container bytes: deny-list only, with entry-level owner exceptions left to parsed entries
	exec         bool // set by ScanItem only for executable magic: the two executable-specific rules apply
	raw          bool // with binary: an archive's own bytes, never refused for having no readable run

	outer string // with archive: the shipped file that the member came out of
}

type pattern struct {
	class string
	re    *regexp.Regexp
}

type Scanner struct {
	deny       []entry
	generic    []pattern
	strict     []pattern
	emailAllow []string
	redacted   map[string]int // names replaced by label, in the order they were first seen
}

func newScanner(deny []entry) (*Scanner, error) {
	s := &Scanner{deny: deny, redacted: map[string]int{}}
	section := ""
	for n, line := range strings.Split(patternsFile, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		if section == "email-allow" {
			s.emailAllow = append(s.emailAllow, line)
			continue
		}
		class, expr, ok := strings.Cut(line, " ")
		if !ok {
			return nil, fmt.Errorf("patterns.txt line %d: want '<class> <regex>'", n+1)
		}
		re, err := regexp.Compile(strings.TrimSpace(expr))
		if err != nil {
			return nil, fmt.Errorf("patterns.txt line %d: %w", n+1, err)
		}
		p := pattern{class, re}
		switch section {
		case "generic":
			s.generic = append(s.generic, p)
		case "strict":
			s.strict = append(s.strict, p)
		default:
			return nil, fmt.Errorf("patterns.txt line %d: pattern outside [generic] or [strict]", n+1)
		}
	}
	return s, nil
}

// Views of one line of text. Format characters are removed in every normalised view.
func normCS(s string) string { return norm.NFKC.String(stripFormat(s)) }

// fold is the full Unicode case fold of the normalised text, normalised again because folding can denormalise.
func fold(s string) string { return norm.NFKC.String(cases.Fold().String(normCS(s))) }

func stripFormat(s string) string {
	return strings.Map(func(r rune) rune {
		// Default-ignorable code points (Unicode 15.1). Category Cf plus specific
		// variation selectors, the combining grapheme joiner, Hangul filler and
		// Braille blank (plan section 6.2 view 3).
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		// Variation selectors U+FE00-U+FE0F and U+E0100-U+E01EF.
		if (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF) {
			return -1
		}
		// U+034F COMBINING GRAPHEME JOINER: default-ignorable Mn.
		// U+3164 HANGUL FILLER: designed to be invisible.
		// U+2800 BRAILLE PATTERN BLANK: zero-dot pattern, invisible.
		if r == 0x034F || r == 0x3164 || r == 0x2800 {
			return -1
		}
		return r
	}, s)
}

var (
	escRe   = regexp.MustCompile(`\\u[0-9a-fA-F]{4}|\\x[0-9a-fA-F]{2}|\\U[0-9a-fA-F]{8}`)
	braceRe = regexp.MustCompile(`\\u\{[0-9a-fA-F]{1,6}\}`)
	octalRe = regexp.MustCompile(`\\[0-7]{3}`)
	pctRe   = regexp.MustCompile(`(%[0-9a-fA-F]{2})+`)
	pctURe  = regexp.MustCompile(`%u[0-9a-fA-F]{4}`)
	wsRe    = regexp.MustCompile(`\\[nrtbf]`)
)

// decode resolves JSON and Unicode escapes (including brace and octal), percent encoding
// (including %u forms) and HTML references. A JSON whitespace escape becomes a line break,
// so a term split by an escaped newline is still split in the view. Decode runs twice:
// a percent-decoded byte can spell another escape, e.g. %2570 decodes to %70 then to p.
func decode(s string) string {
	s = strings.ReplaceAll(s, `\/`, "/")
	s = wsRe.ReplaceAllString(s, "\n")
	s = escRe.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseUint(m[2:], 16, 32)
		return string(rune(n))
	})
	s = braceRe.ReplaceAllStringFunc(s, func(m string) string {
		// \u{70} .. \u{10FFFF} brace form.
		n, _ := strconv.ParseUint(m[3:len(m)-1], 16, 32)
		return string(rune(n))
	})
	s = octalRe.ReplaceAllStringFunc(s, func(m string) string {
		n, err := strconv.ParseUint(m[1:], 8, 8)
		if err != nil {
			// \400..\777 is not a byte: leave the match as written.
			return m
		}
		return string(byte(n))
	})
	s = pctURe.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseUint(m[2:], 16, 32)
		return string(rune(n))
	})
	s = pctRe.ReplaceAllStringFunc(s, func(m string) string {
		if b, err := url.PathUnescape(m); err == nil {
			return b
		}
		return m
	})
	// Run twice: percent encoding can carry another escape.
	return decodeOnce(html.UnescapeString(s))
}

// decodeOnce runs percent and HTML decoding once more on the result of decode.
func decodeOnce(s string) string {
	s = pctRe.ReplaceAllStringFunc(s, func(m string) string {
		if b, err := url.PathUnescape(m); err == nil {
			return b
		}
		return m
	})
	return html.UnescapeString(s)
}

func tokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}

// token is a maximal run of letters and digits and the line it is on.
type token struct {
	s    string
	line int
}

func appendTokens(dst []token, line int, v string) []token {
	for _, t := range tokens(v) {
		dst = append(dst, token{t, line})
	}
	return dst
}

// adjacentTokens returns the line of every run of two or three adjacent whole tokens whose
// concatenation is want.
func adjacentTokens(toks []token, want string) []int {
	var lines []int
	for i, t := range toks {
		if len(t.s) >= len(want) || !strings.HasPrefix(want, t.s) {
			continue
		}
		acc := t.s
		for j := i + 1; j < len(toks) && j < i+3 && strings.HasPrefix(want, acc+toks[j].s); j++ {
			if acc += toks[j].s; acc == want {
				lines = append(lines, t.line)
				break
			}
		}
	}
	return lines
}

// squashView is the letters and digits of an item with everything between them removed, each tagged with its line.
type squashView struct {
	letters strings.Builder
	lines   []int
}

func (q *squashView) add(line int, s string) {
	for _, r := range squash(s) {
		q.letters.WriteRune(r)
		q.lines = append(q.lines, line)
	}
}

// ScanText scans every line of text in all views and returns the hits, once per (line, class, entry).
func (s *Scanner) ScanText(file, text string, o scanOpts) []Hit {
	seen := map[Hit]bool{}
	var hits []Hit
	add := func(line int, class string, entry int) {
		h := Hit{File: file, Line: line, Class: class, Entry: entry, Binary: o.binaryMember}
		if !seen[h] {
			seen[h] = true
			hits = append(hits, h)
		}
	}
	var raw, dec squashView
	var rawToks, decToks []token
	patterns := s.patterns(o)
	for i, ln := range strings.Split(text, "\n") {
		lineNo := i + 1
		d := decode(ln)
		views := []string{cases.Fold().String(ln), fold(ln), fold(d)}
		for _, e := range s.deny {
			if e.owner && o.owner {
				continue
			}
			if e.word {
				for _, v := range []string{normCS(ln), normCS(d)} {
					for _, tok := range tokens(v) {
						if tok == e.text {
							add(lineNo, "denylist", e.line)
						}
					}
				}
				continue
			}
			for _, v := range views {
				if strings.Contains(v, e.text) || (e.loose != nil && looseMatch(e.loose, v, o.exec)) {
					add(lineNo, "denylist", e.line)
				}
			}
		}
		genericViews := []string{ln, normCS(d)}
		if !o.container && !o.binaryMember && !o.exec {
			for _, v := range genericViews {
				if redact.HasProviderCredential(v) {
					add(lineNo, "credential", 0)
					break
				}
			}
		}
		for _, p := range patterns {
			for _, v := range genericViews {
				if s.matches(p, v, o) {
					add(lineNo, p.class, 0)
				}
			}
		}
		raw.add(lineNo, views[1])
		dec.add(lineNo, views[2])
		rawToks = appendTokens(rawToks, lineNo, views[1])
		decToks = appendTokens(decToks, lineNo, views[2])
	}
	// The squashed view spans the whole item and is built from the undecoded and the decoded text, so
	// every supported transformation composes with a line break. It applies to terms of minSquash
	// or more only (plan section 6.2 view 4): shorter terms match by chance across ordinary words.
	for _, q := range []*squashView{&raw, &dec} {
		sq := q.letters.String()
		for _, e := range s.deny {
			if (e.owner && o.owner) || e.word || e.short() {
				continue
			}
			if at := strings.Index(sq, e.squashed); at >= 0 {
				add(q.lines[utf8.RuneCountInString(sq[:at])], "denylist", e.line)
			}
		}
	}
	// Rule D (plan section 6.2 view 5): an entry of 5 to 7 letters or digits is also reported when it
	// equals two or three whole adjacent tokens of the item, whatever sits between them.
	for _, toks := range [][]token{rawToks, decToks} {
		for _, e := range s.deny {
			if !(e.owner && o.owner) && e.adjacent() {
				for _, line := range adjacentTokens(toks, e.squashed) {
					add(line, "denylist", e.line)
				}
			}
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].Line != hits[b].Line {
			return hits[a].Line < hits[b].Line
		}
		return hits[a].Class < hits[b].Class
	})
	return hits
}

// looseMatch reports a loose-form match of a deny-list entry. In an executable it counts only when
// the bytes on both sides are not ASCII letters or digits: machine code holds symbol names that
// contain a short entry in the middle of a longer identifier.
func looseMatch(re *regexp.Regexp, v string, exec bool) bool {
	if !exec {
		return re.MatchString(v)
	}
	alnum := func(b byte) bool { return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }
	for _, m := range re.FindAllStringIndex(v, -1) {
		if (m[0] == 0 || !alnum(v[m[0]-1])) && (m[1] == len(v) || !alnum(v[m[1]])) {
			return true
		}
	}
	return false
}

// execEmail is the email class in an executable: the first domain label has two or more characters.
// ponytail: an address with a one-character first label inside a binary is not found; in text it is.
var execEmail = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]{2,}(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)

// A binary's readable runs can join an isolated home marker across unrelated bytes.
// Require a usable path segment there; text keeps the broader public pattern.
var binaryHomePath = regexp.MustCompile(
	`(^|[^A-Za-z0-9_.~$}/-])` + string(rune(0x7e)) + `[/\\][A-Za-z0-9._-]+[/\\][A-Za-z0-9._-]+`,
)

// execPatterns changes only the executable email rule. The executable-specific deny-list boundary
// is handled by looseMatch.
func execPatterns(generic []pattern) []pattern {
	var out []pattern
	for _, p := range generic {
		switch p.class {
		case "email":
			out = append(out, pattern{p.class, execEmail})
		default:
			out = append(out, p)
		}
	}
	return out
}

func (s *Scanner) patterns(o scanOpts) []pattern {
	if o.container {
		return []pattern{{class: "home-path", re: binaryHomePath}}
	}
	if o.binaryMember {
		paths := []pattern{{class: "home-path", re: binaryHomePath}}
		for _, p := range s.generic {
			if p.class == "abs-path" {
				paths = append(paths, p)
			}
		}
		return paths
	}
	if o.exec {
		return execPatterns(s.generic)
	}
	if o.strict {
		return append(append([]pattern{}, s.generic...), s.strict...)
	}
	return s.generic
}

func (s *Scanner) matches(p pattern, line string, o scanOpts) bool {
	if p.class != "email" {
		return p.re.MatchString(line)
	}
	if o.attribution {
		return false
	}
	for _, m := range p.re.FindAllString(line, -1) {
		if !s.emailAllowed(m) {
			return true
		}
	}
	return false
}

func (s *Scanner) emailAllowed(addr string) bool {
	addr = strings.ToLower(addr)
	for _, a := range s.emailAllow {
		if addr == a || (strings.HasPrefix(a, "@") && strings.HasSuffix(addr, a)) {
			return true
		}
	}
	return false
}

// ScanItem scans a name and its content. Content that cannot be decoded is a hit, never skipped.
// Text is valid UTF-8 without a NUL byte, which is also git's test for a binary. Anything else is
// refused, so UTF-16, UTF-32 and NUL-interleaved text cannot pass as clean. A binary (o.binary) is
// a file in a built archive: it is expected to hold such bytes, so its readable runs (binaryText)
// are scanned and it is refused only when it has none.
func (s *Scanner) ScanItem(name string, data []byte, o scanOpts) []Hit {
	textMember := isText(data)
	if o.binary {
		textMember = !isBinaryMember(data)
	}
	binaryMember := o.archive && !o.raw && !textMember
	if !textMember && o.binary {
		o.exec = hasMagic(data, execMagic)
	}
	if binaryMember {
		o.binaryMember = true
	}
	hits := s.scanName(name, o)
	text := string(data)
	if !textMember && o.binary {
		if text = binaryText(data); text == "" && !o.raw {
			hits = append(hits, Hit{File: name, Class: "undecodable", Binary: true})
		}
	} else if !textMember {
		hits = append(hits, Hit{File: name, Class: "undecodable"})
		text = strings.ToValidUTF8(text, "�")
	}
	return append(hits, s.scanReleaseText(name, text, o)...)
}

func (s *Scanner) scanName(name string, o scanOpts) []Hit {
	hits := s.scanReleaseName(name, o)
	for i := range hits {
		hits[i].Line = 0
	}
	return hits
}

// label is the form of a name that may be printed. A name that holds a deny-list term in any view
// is replaced by a number within the run (redacted-1, redacted-2), so no output carries the term and
// no id can be confirmed by hashing a guessed name. The hits keep their entry number.
func (s *Scanner) label(name string) string {
	if !hasClass(s.ScanText(name, name, scanOpts{}), "denylist") {
		return name
	}
	n, ok := s.redacted[name]
	if !ok {
		n = len(s.redacted) + 1
		s.redacted[name] = n
	}
	return "redacted-" + strconv.Itoa(n)
}

// binaryText returns the readable text of a binary, one run per line: each run of two or more
// printable characters, read as UTF-8, and as UTF-16 in both byte orders and both alignments.
// Nothing shorter than two characters can be a deny-list entry. UTF-32 and other encodings are
// not extracted.
// ponytail: a term whose letters are separated by single invalid bytes is not extracted.
func binaryText(b []byte) string {
	var runs []string
	add := func(t string) {
		for _, l := range strings.Split(t, "\n") {
			if l = strings.TrimSpace(l); utf8.RuneCountInString(l) >= 2 {
				runs = append(runs, l)
			}
		}
	}
	add(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '\n'
		}
		return r
	}, strings.ToValidUTF8(string(b), "\n")))
	for off := 0; off < 2; off++ {
		for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			add(wideRuns(b[off:], order))
		}
	}
	return strings.Join(runs, "\n")
}

// wideRuns reads b as UTF-16 code units and returns the printable ones, runs separated by a line break.
func wideRuns(b []byte, order binary.ByteOrder) string {
	var sb strings.Builder
	for i := 0; i+1 < len(b); i += 2 {
		if r := rune(order.Uint16(b[i:])); unicode.IsPrint(r) && !utf16.IsSurrogate(r) {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}
