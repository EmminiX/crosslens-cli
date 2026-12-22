// Package redact is the one sanitisation step for every output path (spec 10.2): packets, served
// windows, search results, runner requests, diagnostics, error messages and all three report
// formats.
//
// It recognises a fixed list of high-confidence token shapes and replaces each with a marker that
// names its class. It is partial by design: a secret in a shape not listed here, or split by
// invisible characters, passes. Secret-path exclusion is the primary control.
//
// Order of operations for any caller that also escapes, caps or encodes text:
//
//  1. Learn every string of the document (Scrubber.Learn or Scrubber.JSON does it).
//  2. Redact (Scrubber.String, or Scrubber.JSON, which also checks every string it redacts).
//  3. Cap length.
//  4. Escape or encode for the output format.
//  5. Check the result with the same Scrubber (Scrubber.KnownLeaks). No marker holds a value
//     learned before it was written, so after step 1 the check trusts no span, however encoded.
//
// Redaction must come before capping, so a cut cannot leave a prefix that no longer matches a
// shape, and before escaping, so an escape cannot break a token into pieces that no longer match.
package redact

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Region is a byte range [Start, End) of the scanned text that holds a secret.
type Region struct {
	Start, End int
	Class      string
}

// A pattern with one capture group redacts only that group. Otherwise the whole match goes.
type credentialPattern struct {
	class string
	re    *regexp.Regexp
}

var providerPatterns = []credentialPattern{
	{"private-key", regexp.MustCompile(`(?s)-----BEGIN [P]GP PRIVATE KEY BLOCK-----.*?(?:-----END PGP PRIVATE KEY BLOCK-----|\z)`)},
	{"payment-key", regexp.MustCompile(`\b(?:(?:sk|rk)_(?:test|live)_|whsec_)[A-Za-z0-9]{16,}`)},
	{"cloud-api-key", regexp.MustCompile(`\b(?:AIza[A-Za-z0-9_-]{35}|GOCSPX-[A-Za-z0-9_-]{22,})`)},
	{"registry-token", regexp.MustCompile(`\b(?:npm_[A-Za-z0-9]{30,}|hf_[A-Za-z0-9]{24,}|glpat-[A-Za-z0-9_-]{20,})`)},
	{"mail-token", regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{40,}`)},
	{"chat-token", regexp.MustCompile(`\bxapp-[0-9]-[A-Za-z0-9-]{25,}`)},
	{"chat-token", regexp.MustCompile(`\bhttps://hooks\.slack(?:-gov)?\.com/services/[A-Z0-9]+/[A-Z0-9]+/[A-Za-z0-9]{20,}`)},
	{"chat-token", regexp.MustCompile(`\b[0-9]{8,12}:AA[A-Za-z0-9_-]{30,}`)},
	{"search-key", regexp.MustCompile(`\btvly-[A-Za-z0-9_-]{24,}`)},
	{"cloud-account-key", regexp.MustCompile(`(?i)\b(?:AccountKey|AWS_SECRET_ACCESS_KEY)[ \t]*[:=][ \t]*['"]?([A-Za-z0-9+/=]{40,})`)},
	{"basic-auth", regexp.MustCompile(`(?i)\bauthorization[ \t]*:[ \t]*basic[ \t]+([A-Za-z0-9+/=]{8,})`)},
}

// HasProviderCredential shares the provider-specific checks with the public leak lint.
func HasProviderCredential(text string) bool {
	return slices.ContainsFunc(providerPatterns, func(p credentialPattern) bool { return p.re.MatchString(text) })
}

var patterns = append([]credentialPattern{
	{"private-key", regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`)},
	{"cloud-key-id", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"vcs-token", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}`)},
	{"chat-token", regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]{10,}`)},
	{"api-key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`)},
	{"jwt", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`)},
	{"url-credentials", regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9+.-]*://[^\s/:@]*:([^\s/]{3,})@`)},
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/=-]{20,})`)},
}, providerPatterns...)

// Find returns the secret regions of text by shape, sorted and without overlap.
func Find(text string) []Region {
	var rs []Region
	for _, p := range patterns {
		for _, m := range p.re.FindAllStringSubmatchIndex(text, -1) {
			s, e := m[0], m[1]
			if len(m) == 4 {
				s, e = m[2], m[3]
			}
			rs = append(rs, Region{s, e, p.class})
		}
	}
	return merge(rs)
}

// merge sorts regions and unites the ones that overlap. The earliest region keeps its class.
func merge(rs []Region) []Region {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Start != rs[j].Start {
			return rs[i].Start < rs[j].Start
		}
		return rs[i].End > rs[j].End
	})
	var out []Region
	for _, r := range rs {
		if n := len(out); n > 0 && r.Start < out[n-1].End {
			if r.End > out[n-1].End {
				out[n-1].End = r.End
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// Scrubber remembers every secret value it has seen, so that a value recognised in one field is
// also removed from every other field, where its surroundings may hide the shape. A zero Scrubber
// is ready. It is not safe for concurrent use.
type Scrubber struct {
	known []secret
}

type secret struct{ value, class string }

// minLearn is the shortest value remembered. A shorter one (a three letter password in a URL)
// would redact ordinary words in other fields. It is still redacted wherever its shape shows.
const minLearn = 8

// Learn records the secret values that text holds by shape.
func (s *Scrubber) Learn(text string) {
	for _, r := range Find(text) {
		v := text[r.Start:r.End]
		if utf8.RuneCountInString(v) >= minLearn && !s.has(v) {
			s.known = append(s.known, secret{v, r.Class})
		}
	}
}

func (s *Scrubber) has(v string) bool {
	for _, k := range s.known {
		if k.value == v {
			return true
		}
	}
	return false
}

// markerSpan finds text in the shape of a marker. The shape alone proves nothing: input can hold it.
var markerSpan = regexp.MustCompile(`\{REDACTED-[a-z-]+\}`)

// fallback replaces a secret whose class marker would hold a learned value: a password "REDACTED",
// "credentials" or a whole marker. No learned value fits in it: each run of it between spaces is
// shorter than minLearn, and only a private key, which begins with -----BEGIN, holds a space. A URL
// password holds no space either, so a later pass finds no shape in it and leaves it as it is.
const fallback = "{ secret removed }"

// marker is the text that replaces a region of class c: {REDACTED-c}, or fallback if a learned
// value stands inside that. So no replacement holds a value learned so far.
func (s *Scrubber) marker(c string) string {
	m := "{REDACTED-" + c + "}"
	if slices.ContainsFunc(s.known, func(k secret) bool { return strings.Contains(m, k.value) }) {
		return fallback
	}
	return m
}

func inside(spans [][]int, a, b int) bool {
	return slices.ContainsFunc(spans, func(m []int) bool { return m[0] <= a && b <= m[1] })
}

// regions is Find plus every occurrence of a learned value.
func (s *Scrubber) regions(text string) []Region {
	return merge(append(Find(text), s.learnedRegions(text)...))
}

// KnownLeaks reports whether text holds an occurrence of a learned value. Unlike Leaks it does not
// look for shapes, so text that was escaped after redaction cannot grow a shape the original lacked.
// No marker holds a value learned before it was written, so it is the check of output, however
// encoded.
func (s *Scrubber) KnownLeaks(text string) bool { return len(s.learnedRegions(text)) > 0 }

// learnedRegions finds every occurrence of every learned value.
func (s *Scrubber) learnedRegions(text string) []Region {
	var rs []Region
	for _, k := range s.known {
		for off := 0; ; {
			j := strings.Index(text[off:], k.value)
			if j < 0 {
				break
			}
			rs = append(rs, Region{off + j, off + j + len(k.value), k.class})
			off += j + 1 // one byte on, so occurrences that overlap are found too; merge joins them
		}
	}
	return rs
}

// Regions returns every secret region of text: each shape match and each occurrence of each value
// learned so far, merged, sorted by offset and without overlap. Call Learn on every document first,
// so a value seen with its shape in one place is also found where it is repeated without it.
func (s *Scrubber) Regions(text string) []Region { return s.regions(text) }

// Leaks reports whether text still holds a secret by shape or a learned value. It trusts no span of
// text, so a marker that now stands in a URL password is a shape to it. For output, use KnownLeaks.
func (s *Scrubber) Leaks(text string) bool { return len(s.regions(text)) > 0 }

// JSONLeaks is Leaks for every string and key of a JSON document, after decoding, so a secret
// written with JSON escapes is found. A document that does not decode is a leak.
func (s *Scrubber) JSONLeaks(data []byte) bool {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return true
	}
	leak := false
	_, _ = walk(v, func(t string) string { leak = leak || s.Leaks(t); return t })
	return leak
}

// String learns the secrets of text, replaces each region with its marker (see marker) and returns
// the number of regions replaced. A region that spans lines keeps its line count, so line numbers
// of the text around it stay true. It makes one pass over the original text: the output is never
// scanned again. text is input: a marker in it is text like any other.
func (s *Scrubber) String(text string) (string, int) {
	out, n, _ := s.redact(text)
	return out, n
}

// redact is String that also returns the byte spans of its output that hold the markers it wrote.
func (s *Scrubber) redact(text string) (string, int, [][]int) {
	s.Learn(text)
	return s.replace(text, s.regions(text))
}

// clean reports whether out, written by redact with its markers at marks, holds no secret: no
// learned value anywhere, and no shape but one inside such a marker (a URL password it replaced).
// Only those spans of that output are trusted, never a marker's text.
func (s *Scrubber) clean(out string, marks [][]int) bool {
	if s.KnownLeaks(out) {
		return false
	}
	for _, r := range Find(out) {
		if !inside(marks, r.Start, r.End) {
			return false
		}
	}
	return true
}

// replace builds the text once from sorted regions without overlap and returns the spans of the
// markers it wrote. A region that touches a marker-shaped span of the input takes the whole span,
// so the output never nests one marker in another.
func (s *Scrubber) replace(text string, rs []Region) (string, int, [][]int) {
	if len(rs) == 0 {
		return text, 0, nil
	}
	spans := markerSpan.FindAllStringIndex(text, -1)
	rs = slices.Clone(rs)
	for i := range rs {
		for _, m := range spans {
			if rs[i].Start < m[1] && m[0] < rs[i].End {
				rs[i].Start, rs[i].End = min(rs[i].Start, m[0]), max(rs[i].End, m[1])
			}
		}
	}
	rs = merge(rs)
	var b strings.Builder
	var marks [][]int
	last := 0
	for _, r := range rs {
		b.WriteString(text[last:r.Start])
		m := s.marker(r.Class)
		marks = append(marks, []int{b.Len(), b.Len() + len(m)})
		b.WriteString(m)
		b.WriteString(strings.Repeat("\n", strings.Count(text[r.Start:r.End], "\n")))
		last = r.End
	}
	b.WriteString(text[last:])
	return b.String(), len(rs), marks
}

// AnchorOverlaps reports whether any occurrence of anchor in span touches a region that String
// would redact, learned values included. Use the Scrubber that served the text, so what the
// reader cannot see is what the anchor may not touch. Both arguments are raw snapshot text. A true
// result is the error anchor-in-redacted-region: a secret can neither be quoted into a finding
// nor confirmed through one. An anchor that does not occur in span gives false, because that is
// a different error (anchor-missing).
func (s *Scrubber) AnchorOverlaps(span, anchor string) bool {
	if anchor == "" {
		return false
	}
	rs := s.regions(span)
	for off := 0; off < len(span); off++ {
		j := strings.Index(span[off:], anchor)
		if j < 0 {
			return false
		}
		a, b := off+j, off+j+len(anchor)
		for _, r := range rs {
			if a < r.End && r.Start < b {
				return true
			}
		}
		off += j // next search starts one byte after this occurrence, so overlapping ones count
	}
	return false
}

// JSON redacts every string value and every object key of a JSON document, after decoding, so a
// secret written with JSON escapes is found. All strings are learned first, then all are cleaned.
// Numbers are kept as written. Keys come out sorted. The returned count is the number of regions
// replaced. Each redacted string is checked against the markers written in it (see clean), and one
// that still holds a secret fails the document. Errors are fixed texts and never quote the input.
func (s *Scrubber) JSON(data []byte) ([]byte, int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, 0, errors.New("redact: input is not valid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, 0, errors.New("redact: input holds more than one JSON value")
	}
	learn := func(t string) string { s.Learn(t); return t }
	if _, err := walk(v, learn); err != nil {
		return nil, 0, err
	}
	n, held := 0, false
	out, err := walk(v, func(t string) string {
		r, c, marks := s.redact(t)
		n += c
		held = held || !s.clean(r, marks)
		return r
	})
	if err != nil {
		return nil, 0, err
	}
	if held {
		return nil, 0, errors.New("redact: a redacted string still holds a secret")
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return nil, 0, errors.New("redact: output is not encodable")
	}
	return bytes.TrimRight(b.Bytes(), "\n"), n, nil
}

// walk rebuilds a decoded JSON value with f applied to every string and every key.
func walk(v any, f func(string) string) (any, error) {
	switch x := v.(type) {
	case string:
		return f(x), nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			var err error
			if out[i], err = walk(e, f); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			nk := f(k)
			if _, dup := out[nk]; dup {
				return nil, errors.New("redact: object keys collide after redaction")
			}
			e, err := walk(x[k], f)
			if err != nil {
				return nil, err
			}
			out[nk] = e
		}
		return out, nil
	}
	return v, nil
}

// OverlapsSecret reports whether a string an operator supplied (a search pattern or a critique
// reason) shares a run of minLearn or more characters with a learned secret. Such a string could
// confirm a guess at the secret. Call it before the string is learned from.
func (s *Scrubber) OverlapsSecret(text string) bool { return len(s.guessRegions(text)) > 0 }

// Operator redacts a string an operator supplied, in one pass over the original: secret shapes and
// learned values as String does, and in addition every run of minLearn or more characters that is
// also a substring of a learned secret. Both kinds of region are found on the original text,
// merged, and the output is built once, so it never reads a marker back in. The corpus itself is
// masked by whole values only (see regions), so an ordinary word that begins a secret is not masked
// there. The bool reports whether a run shared with a learned secret was found.
func (s *Scrubber) Operator(text string) (string, bool) {
	guess := s.guessRegions(text) // before Learn, so the string is not compared with itself
	s.Learn(text)
	out, _, _ := s.replace(text, merge(append(s.regions(text), guess...)))
	return out, len(guess) > 0
}

// guessRegions finds, in text, the longest runs of minLearn or more characters that are substrings
// of a learned value. text is input, so a marker in it is not left out.
func (s *Scrubber) guessRegions(text string) []Region {
	rs := []rune(text)
	offsets := make([]int, len(rs)+1)
	for i, r := range rs {
		offsets[i+1] = offsets[i] + utf8.RuneLen(r)
	}
	var out []Region
	for _, k := range s.known {
		for i := 0; i+minLearn <= len(rs); i++ {
			if !strings.Contains(k.value, string(rs[i:i+minLearn])) {
				continue
			}
			n := minLearn
			for i+n < len(rs) && strings.Contains(k.value, string(rs[i:i+n+1])) {
				n++
			}
			out = append(out, Region{offsets[i], offsets[i+n], k.class})
		}
	}
	return out
}
