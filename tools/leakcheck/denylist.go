package main

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// entry is one deny-list line. A plain entry is a substring of four or more characters,
// a "word:" entry is a whole case-sensitive token of two or more.
type entry struct {
	line     int
	word     bool
	owner    bool
	text     string         // plain: folded. word: as written
	squashed string         // plain only: its letters and digits, nothing else
	loose    *regexp.Regexp // plain only: the entry with its own separators varied, nil if it has none
}

// parseDenylist reads a list. A list in the wrong shape is an error that names a line number and
// nothing else: an entry that silently matches less than its author meant is worse than none.
// One leading byte order mark is stripped. Text must be UTF-8 without control characters, which
// also refuses UTF-16 and UTF-32 lists, and a tab or carriage return only pads a line. The word:
// prefix is lower case and takes no space, an alias is one token, and a comment is a line of its own.
func parseDenylist(b []byte) ([]entry, error) {
	var out []entry
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	for i, raw := range strings.Split(string(b), "\n") {
		if !utf8.ValidString(raw) {
			return nil, fmt.Errorf("deny list line %d: not valid UTF-8 text", i+1)
		}
		ln := strings.TrimSpace(raw) // a tab or a carriage return is padding or a line ending, nothing else
		if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) && r != '\t' && r != '\r' }) ||
			strings.ContainsFunc(ln, unicode.IsControl) {
			return nil, fmt.Errorf("deny list line %d: holds a control character", i+1)
		}
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if len(ln) >= 5 && strings.EqualFold(ln[:5], "word:") && (ln[:5] != "word:" || strings.TrimSpace(ln[5:]) != ln[5:]) {
			return nil, fmt.Errorf("deny list line %d: an alias is written as word: in lower case with no space after the colon", i+1)
		}
		if strings.Contains(ln, " #") || strings.Contains(ln, "\t#") {
			return nil, fmt.Errorf("deny list line %d: a comment goes on a line of its own", i+1)
		}
		owner := false
		if v, ok := strings.CutPrefix(ln, "owner:"); ok {
			owner, ln = true, v
		}
		if w, ok := strings.CutPrefix(ln, "word:"); ok {
			if owner {
				return nil, fmt.Errorf("deny list line %d: an owner entry is plain text, not word:", i+1)
			}
			if utf8.RuneCountInString(w) < 2 {
				return nil, fmt.Errorf("deny list line %d: a word: entry needs two or more characters", i+1)
			}
			// An alias is one token, so it can match itself: anything else would silently match less.
			if t := tokens(normCS(w)); len(t) != 1 || t[0] != normCS(w) {
				return nil, fmt.Errorf("deny list line %d: an alias is one word of letters and digits", i+1)
			}
			out = append(out, entry{line: i + 1, word: true, text: normCS(w)})
			continue
		}
		if utf8.RuneCountInString(ln) < 4 {
			return nil, fmt.Errorf("deny list line %d: a plain entry needs four or more characters", i+1)
		}
		f := fold(ln)
		out = append(out, entry{line: i + 1, owner: owner, text: f, squashed: squash(f), loose: looseRe(f)})
	}
	return out, nil
}

// loadDenylist exits-3 material: an unset, missing, unreadable or empty list is never a pass.
func loadDenylist(path string) ([]entry, error) {
	if path == "" {
		return nil, fmt.Errorf("CROSSLENS_DENYLIST is not set: the deny list is required")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("deny list unreadable: %w", err)
	}
	deny, err := parseDenylist(b)
	if err != nil {
		return nil, err
	}
	if len(deny) == 0 {
		return nil, fmt.Errorf("deny list has no entries")
	}
	return deny, nil
}

// minSquash is the shortest squashed term that is matched against the whole item with everything
// between its letters removed. A shorter one would match by chance across ordinary words.
// minAdjacent is the shortest one that is matched as two or three whole adjacent tokens instead.
const (
	minSquash   = 8
	minAdjacent = 5
)

func (e entry) short() bool { return !e.word && utf8.RuneCountInString(e.squashed) < minSquash }

// adjacent is a plain entry of minAdjacent to minSquash-1 letters or digits.
func (e entry) adjacent() bool { return e.short() && utf8.RuneCountInString(e.squashed) >= minAdjacent }

// shortCounts counts the plain entries below the threshold, those that are matched as adjacent
// tokens and those matched only as written. The counts are all a scan reports of them.
func shortCounts(deny []entry) (adjacent, asWritten int) {
	for _, e := range deny {
		switch {
		case e.adjacent():
			adjacent++
		case e.short():
			asWritten++
		}
	}
	return adjacent, asWritten
}

// looseRe matches a plain entry that has separators of its own with each of them varied: hyphen,
// underscore, dot, space or nothing. It is nil for an entry without a separator.
func looseRe(text string) *regexp.Regexp {
	parts := tokens(text)
	if len(parts) < 2 {
		return nil
	}
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(strings.Join(parts, `[\s_.-]*`))
}
