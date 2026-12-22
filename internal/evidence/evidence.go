// Package evidence serves what a critique may look at and records that it did (spec 8.2, 8.4 and
// 10.2): windows of source and executed searches, each with a receipt, and the binding rule that
// ties a receipt to one run, one snapshot and one finding.
//
// A receipt records what the tool did and nothing else. It holds digests and locations, never
// source text. Served text is redacted by the one redaction step, after every inventory file was
// learned, so a secret seen with its shape in one file is also cut out where it is repeated bare.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
)

// MaxWindowLines is the longest window one call serves, the same cap as a cited span.
const MaxWindowLines = pass.MaxSpanLines

// Source serves the raw bytes of one file. snapshot.Reader is one, and it is the only one the
// commands use: it refuses a secret path, an alias of one, a symlink and any path that leaves the
// root, each with code 9.
type Source interface {
	Read(path string) ([]byte, error)
}

// Error is a refusal with its place in the exit-code table and a stable code.
type Error struct {
	Exit int
	Code string
	Msg  string
}

func (e *Error) Error() string   { return e.Msg }
func (e *Error) ExitCode() int   { return e.Exit }
func (e *Error) ErrCode() string { return e.Code }

func refuse(code, format string, a ...any) *Error {
	return &Error{Exit: 3, Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Server serves windows and searches over one snapshot.
type Server struct {
	src       Source
	inventory []string
	run, snap string
	now       time.Time
	scrub     redact.Scrubber
	raw       map[string][]byte
	lines     map[string][][]byte
	regions   map[string][]redact.Region
	shown     map[string][][]byte // the lines of each file as redacted whole, so a window of it cannot cut a secret
}

// New reads every inventory file and learns its secrets. An error is a fault of the environment
// (an object that can no longer be read).
func New(src Source, inventory []string, run, snapshot string, now time.Time) (*Server, error) {
	s := &Server{src: src, inventory: inventory, run: run, snap: snapshot, now: now,
		raw: map[string][]byte{}, lines: map[string][][]byte{}, regions: map[string][]redact.Region{}, shown: map[string][][]byte{}}
	for _, p := range inventory {
		b, err := src.Read(p)
		if err != nil {
			return nil, err
		}
		s.raw[p] = b
		s.lines[p] = pass.Lines(b)
		s.scrub.Learn(string(b))
	}
	for p, b := range s.raw {
		s.regions[p] = s.scrub.Regions(string(b))
		// A secret is cut out of the whole file and the file is then cut into lines: redacting a
		// slice alone would not see a private key whose BEGIN line lies outside it. A region keeps
		// its line count, so line n of the redacted text is line n of the file.
		red, _ := s.scrub.String(string(b))
		s.shown[p] = pass.Lines([]byte(red))
		if len(s.shown[p]) != len(s.lines[p]) {
			return nil, fmt.Errorf("evidence: redaction changed the line count of a file")
		}
	}
	return s, nil
}

// Scrubber is the redaction step that has learned this snapshot, for output built from it.
func (s *Server) Scrubber() *redact.Scrubber { return &s.scrub }

func (s *Server) receipt(id, finding, kind string) pass.Receipt {
	return pass.Receipt{Schema: "crosslens.receipt/1", ID: id, Run: s.run, Snapshot: s.snap, IssuedTo: "critique",
		Finding: finding, Kind: kind, ServedSpans: []pass.ServedSpan{}, CreatedAt: s.now.UTC().Format("2006-01-02T15:04:05Z")}
}

// Window is the redacted text of lines start to end of one inventory file, and its receipt.
type Window struct {
	Path       string `json:"path"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	Text       string `json:"text"`
	Redactions int    `json:"redactions"`
}

// Window serves lines start to end of path for finding and issues receipt id. A path outside the
// inventory is put to the reader, which answers with the right refusal: code 9 for a secret path,
// an alias or a symlink, code 3 for anything else.
func (s *Server) Window(id, finding, path string, start, end int) (Window, pass.Receipt, error) {
	ls, ok := s.lines[path]
	if !ok {
		if _, err := s.src.Read(path); err != nil {
			return Window{}, pass.Receipt{}, err
		}
		return Window{}, pass.Receipt{}, refuse("not-in-inventory", "the path is not in the inventory")
	}
	switch {
	case start < 1 || end < start || end > len(ls):
		return Window{}, pass.Receipt{}, refuse("lines-out-of-range", "the file has %d lines, asked for %d to %d", len(ls), start, end)
	case end-start+1 > MaxWindowLines:
		return Window{}, pass.Receipt{}, refuse("window-too-large", "a window is at most %d lines", MaxWindowLines)
	}
	var off, n int
	for _, l := range ls[:start-1] {
		off += len(l)
	}
	var raw []byte
	for _, l := range ls[start-1 : end] {
		raw = append(raw, l...)
	}
	n = len(raw)
	red := 0
	for _, r := range s.regions[path] {
		if off < r.End && r.Start < off+n {
			red++
		}
	}
	text := string(slices.Concat(s.shown[path][start-1 : end]...))
	sum := sha256.Sum256(raw)
	rc := s.receipt(id, finding, "window")
	rc.ServedSpans = []pass.ServedSpan{{Path: path, StartLine: start, EndLine: end, SHA256: hex.EncodeToString(sum[:]), Redactions: red}}
	return Window{path, start, end, text, red}, rc, nil
}

// Search runs a fixed-string search over the scope for finding and issues receipt id. Between one
// and eight patterns of at least three characters. The scope is "inventory" or a path prefix.
func (s *Server) Search(id, finding string, patterns []string, scope string) (pass.Receipt, error) {
	if len(patterns) < 1 || len(patterns) > 8 {
		return pass.Receipt{}, refuse("invalid-pattern", "give between 1 and 8 patterns")
	}
	for _, p := range patterns {
		if len([]rune(p)) < 3 || len([]rune(p)) > 200 {
			return pass.Receipt{}, refuse("invalid-pattern", "a pattern has 3 to 200 characters")
		}
		// The search reads one line at a time, so a pattern with a newline could never match.
		if strings.Contains(p, "\n") {
			return pass.Receipt{}, refuse("invalid-pattern", "a pattern is one line: it must not contain a newline")
		}
	}
	// A pattern that shares eight or more characters with a learned secret could confirm a guess
	// at it, so it is refused before anything is counted: no count, no matches, no receipt.
	for _, p := range patterns {
		if s.scrub.OverlapsSecret(p) {
			return pass.Receipt{}, refuse("pattern-overlaps-secret", "a pattern shares eight or more characters with a secret in the snapshot")
		}
	}
	if scope == "" || len(scope) > 1024 {
		return pass.Receipt{}, refuse("invalid-scope", "the scope is \"inventory\" or a path prefix")
	}
	// The scope is operator text too: the receipt keeps it as given and the answer echoes it, so it
	// gets the pattern rule, and a secret's shape is refused rather than stored.
	if s.scrub.OverlapsSecret(scope) || s.scrub.Leaks(scope) {
		return pass.Receipt{}, refuse("scope-overlaps-secret", "the scope shares eight or more characters with a secret in the snapshot, or has the shape of one")
	}
	count, matches, err := pass.Search(s.inventory, patterns, scope, func(p string) ([][]byte, []redact.Region, error) {
		return s.lines[p], s.regions[p], nil
	})
	if err != nil {
		return pass.Receipt{}, err
	}
	rc := s.receipt(id, finding, "search")
	// The receipt keeps the patterns redacted, whether or not the secret they look like is in the
	// snapshot: it holds digests and locations, never source text.
	clean := make([]string, len(patterns))
	for i, p := range patterns {
		clean[i], _ = s.scrub.Operator(p)
	}
	rc.Query, rc.ResultCount, rc.Matches = &pass.Query{Patterns: clean, Scope: scope}, &count, &matches
	return rc, nil
}

// Bind sorts the receipt ids an assessment lists into the receipts that are valid for it and the
// ids that are not. A receipt is valid only for the run, the snapshot digest and the finding it was
// issued for (spec 8.2). An id the store does not hold is unbound too: ids come only from the
// tool's own store, so a receipt of another run or one a reviewer made up is not in it.
func Bind(all []pass.Receipt, run, snapshot, finding string, ids []string) (bound []pass.Receipt, unbound []string) {
	for _, id := range ids {
		i := slices.IndexFunc(all, func(r pass.Receipt) bool { return r.ID == id })
		if i < 0 || all[i].Run != run || all[i].Snapshot != snapshot || all[i].Finding != finding {
			unbound = append(unbound, id)
			continue
		}
		bound = append(bound, all[i])
	}
	return bound, unbound
}

// Observed reports whether a bound receipt is the kind that counts as a wider read: a window or a
// search the tool served to the critique. A span receipt is the citation check made at submit.
func Observed(r pass.Receipt) bool {
	return r.IssuedTo == "critique" && (r.Kind == "window" || r.Kind == "search")
}

// ReceiptNumber is the number the next receipt takes, from the receipts already issued.
func ReceiptNumber(all []pass.Receipt) string { return fmt.Sprintf("R-%04d", len(all)+1) }
