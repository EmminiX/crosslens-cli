package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	maxWindowLines = 400 // the span cap of spec section 8.1
	maxMatches     = 50  // receipts list at most 50 locations
	maxPatterns    = 8
	minPattern     = 3
	maxPattern     = 200
	maxScope       = 1024 // as the CLI path: the scope is kept in the receipt
)

var findingID = regexp.MustCompile(`^[AB]-[0-9]{4}$`)

// Broker is the only way a runner pass or critique reaches the snapshot: two tools, bounded
// reads and fixed-string searches over the inventory. It has no shell, no network tool and no
// file-system access of its own, and each pass gets its own broker and its own store.
type Broker struct {
	snap     Snapshot
	redact   Redactor
	spans    Spans // nil: receipts count the regions of the whole file
	store    *Store
	bind     Binding
	rs       ReceiptStore // nil for a discovery pass: no receipts are issued
	served   map[string][][2]int
	size     map[string]int // line count per served path
	overlaps func(string) bool
}

func NewBroker(snap Snapshot, redact Redactor, store *Store, bind Binding, rs ReceiptStore) *Broker {
	return &Broker{snap: snap, redact: redact, store: store, bind: bind, rs: rs,
		served: map[string][][2]int{}, size: map[string]int{}}
}

// Spans lists the byte range [start, end) of each secret region of text, the regions Redactor
// replaces. A broker given it counts the regions a window overlaps.
type Spans func(text []byte) [][2]int

// WithSpans gives the broker the region source its receipts count from, and returns it.
func (b *Broker) WithSpans(s Spans) *Broker {
	b.spans = s
	return b
}

// WithOverlaps refuses a search pattern when overlaps reports a shared run with a learned
// secret (redact.Scrubber.OverlapsSecret). A nil func does not add that check.
func (b *Broker) WithOverlaps(overlaps func(string) bool) *Broker {
	b.overlaps = overlaps
	return b
}

// overlapping is the number of secret regions that overlap window, which starts at line start of
// raw. Without a region source it is the number of regions the redactor found in the whole file.
func (b *Broker) overlapping(raw []byte, start int, window []byte, wholeRed int) int {
	if b.spans == nil {
		return wholeRed
	}
	off := 0
	for _, l := range splitLines(raw)[:start-1] {
		off += len(l)
	}
	n := 0
	for _, r := range b.spans(raw) {
		if off < r[1] && r[0] < off+len(window) {
			n++
		}
	}
	return n
}

type readArgs struct {
	Path    string `json:"path"`
	Start   int    `json:"start_line"`
	End     int    `json:"end_line"`
	Finding string `json:"finding"`
}

type searchArgs struct {
	Patterns []string `json:"patterns"`
	Scope    string   `json:"scope"`
	Finding  string   `json:"finding"`
}

// Tools lists what the model may call. A critique broker also takes the finding a receipt is for.
func (b *Broker) Tools() []ToolDef {
	finding, req := "", ""
	if b.rs != nil {
		finding = `,"finding":{"type":"string","pattern":"^[AB]-[0-9]{4}$"}`
		req = `,"finding"`
	}
	return []ToolDef{
		{Name: "read_span", Description: "Read lines of one inventory file. At most 400 lines per call.",
			Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1}` + finding + `},"required":["path","start_line","end_line"` + req + `]}`)},
		{Name: "search", Description: "Search the inventory for fixed strings. Scope is inventory or a path prefix.",
			Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"patterns":{"type":"array","minItems":1,"maxItems":8,"items":{"type":"string","minLength":3,"maxLength":200}},"scope":{"type":"string"}` + finding + `},"required":["patterns","scope"` + req + `]}`)},
	}
}

// Call runs one tool request. A refusal is an *Error and is written to the pass store's log.
func (b *Broker) Call(name string, args json.RawMessage) (string, error) {
	var out string
	var e logEntry
	var err error
	switch name {
	case "read_span":
		out, e, err = b.readSpan(args)
	case "search":
		out, e, err = b.search(args)
	default:
		err = ErrUnknownTool
		e = logEntry{Tool: truncate(name, 40)}
	}
	if e.Tool == "" {
		e.Tool = name
	}
	e.Outcome = "served"
	if err != nil {
		e.Outcome, out = "internal-error", ""
		var refusal *Error
		if errors.As(err, &refusal) {
			e.Outcome = refusal.Kind
		}
	}
	logged := e
	logged.Path = truncate(logged.Path, 200)
	if lerr := b.store.log(logged); lerr != nil {
		return "", fmt.Errorf("broker log: %w", lerr)
	}
	if err == nil {
		b.commit(e)
	}
	return out, err
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// commit records a served window for observed coverage, after the log line is safe.
func (b *Broker) commit(e logEntry) {
	if e.Tool == "read_span" {
		b.served[e.Path] = append(b.served[e.Path], [2]int{e.Start, e.End})
	}
}

func decode(args json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(args))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil || d.More() {
		return ErrBadArguments
	}
	return nil
}

// classify says whether a requested path or scope prefix is refused before any lookup.
func (b *Broker) classify(p string) error {
	if p == "" {
		return ErrNotInventory
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
		root := filepath.Clean(b.store.Root())
		c := filepath.Clean(p)
		if c == root || strings.HasPrefix(c, root+string(filepath.Separator)) {
			return ErrPeerStore
		}
		return ErrEscape
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return ErrEscape
		}
	}
	if strings.ContainsRune(p, 0) {
		return ErrEscape
	}
	return nil
}

func (b *Broker) readSpan(args json.RawMessage) (string, logEntry, error) {
	var a readArgs
	e := logEntry{Tool: "read_span"}
	if err := decode(args, &a); err != nil {
		return "", e, err
	}
	e.Path = a.Path
	if err := b.classify(a.Path); err != nil {
		return "", e, err
	}
	if !b.inInventory(a.Path) {
		switch r := b.snap.Excluded(a.Path); {
		case strings.HasPrefix(r, "secret"), r == "symlink-to-secret":
			return "", e, ErrSecret
		case strings.HasPrefix(r, "symlink"):
			return "", e, ErrSymlink
		}
		return "", e, ErrNotInventory
	}
	if err := b.finding(a.Finding); err != nil {
		return "", e, err
	}
	raw, err := b.snap.Read(a.Path)
	if err != nil {
		return "", e, ErrSnapshotRead
	}
	all := splitLines(raw)
	n := len(all)
	end := a.End
	switch {
	case a.Start < 1, a.End < a.Start, a.End-a.Start+1 > maxWindowLines:
		return "", e, ErrBadArguments
	case n == 0 && a.Start == 1:
		end = 1 // a receipt span needs a line number; the window itself is empty
	case a.Start > n:
		return "", e, ErrBadArguments
	case end > n:
		end = n
	}
	// A secret is cut out of the whole file and the file is then cut into lines: redacting a slice
	// alone would not see a private key whose BEGIN line lies outside it. A region keeps its line
	// count, so line n of the redacted file is line n of the file, and a file where it does not is
	// refused.
	whole, wholeRed := b.redact(raw)
	shown := splitLines(whole)
	if len(shown) != n || bytes.Count(whole, []byte("\n")) != bytes.Count(raw, []byte("\n")) {
		return "", e, ErrServeRedact
	}
	var window, text []byte
	if n > 0 {
		window = bytes.Join(all[a.Start-1:end], nil)
		text = bytes.Join(shown[a.Start-1:end], nil)
	}
	red := b.overlapping(raw, a.Start, window, wholeRed)
	e.Start, e.End, e.Redactions = a.Start, end, red
	b.size[a.Path] = n
	sum := sha256.Sum256(window)
	span := ServedSpan{Path: a.Path, StartLine: a.Start, EndLine: end, SHA256: hex.EncodeToString(sum[:]), Redactions: red}
	id, err := b.issue(a.Finding, Receipt{Kind: "window", Spans: []ServedSpan{span}})
	if err != nil {
		return "", e, ErrProvider
	}
	if id != "" {
		e.Receipts = []string{id}
	}
	var out strings.Builder
	if n == 0 {
		fmt.Fprintf(&out, "# %s is empty", a.Path)
	} else {
		fmt.Fprintf(&out, "# %s lines %d-%d of %d", a.Path, a.Start, end, n)
	}
	if id != "" {
		fmt.Fprintf(&out, " receipt %s", id)
	}
	out.WriteString("\n")
	for i, l := range splitLines(text) {
		fmt.Fprintf(&out, "%d\t%s", a.Start+i, l)
		if !bytes.HasSuffix(l, []byte("\n")) {
			out.WriteString("\n")
		}
	}
	return out.String(), e, nil
}

type searchResult struct {
	Receipt     string  `json:"receipt,omitempty"`
	ResultCount int     `json:"result_count"`
	Matches     []Match `json:"matches"`
}

func (b *Broker) search(args json.RawMessage) (string, logEntry, error) {
	var a searchArgs
	e := logEntry{Tool: "search"}
	if err := decode(args, &a); err != nil {
		return "", e, err
	}
	e.Scope, e.Patterns = truncate(a.Scope, 200), len(a.Patterns)
	if n := len(a.Patterns); n < 1 || n > maxPatterns {
		return "", e, ErrBadArguments
	}
	for _, p := range a.Patterns {
		if len(p) < minPattern || len(p) > maxPattern || strings.Contains(p, "\n") {
			// Search is one line at a time, so a newline would count as zero.
			return "", e, ErrBadArguments
		}
		// A pattern is stored in the receipt. One the redactor would change is secret-shaped,
		// and one that only overlaps a learned secret could confirm a guess at it. Neither is
		// run or kept. Overlap is checked before redact, which learns from its input.
		if b.overlaps != nil && b.overlaps(p) {
			return "", e, ErrBadArguments
		}
		if _, red := b.redact([]byte(p)); red > 0 {
			return "", e, ErrBadArguments
		}
	}
	prefix := ""
	if len(a.Scope) > maxScope {
		return "", e, ErrBadArguments
	}
	if a.Scope != "inventory" {
		if err := b.classify(a.Scope); err != nil {
			return "", e, err
		}
		prefix = strings.TrimSuffix(a.Scope, "/")
	}
	if err := b.finding(a.Finding); err != nil {
		return "", e, err
	}
	res := searchResult{Matches: []Match{}}
	for _, p := range b.snap.Paths() {
		// A scope is a whole path or a directory, never half a name.
		if prefix != "" && p != prefix && !strings.HasPrefix(p, prefix+"/") {
			continue
		}
		raw, err := b.snap.Read(p)
		if err != nil {
			return "", e, ErrSnapshotRead
		}
		// Match what the model could have been served, never the bytes behind a redaction.
		seen, _ := b.redact(raw)
		if bytes.Count(seen, []byte("\n")) != bytes.Count(raw, []byte("\n")) {
			return "", e, ErrServeRedact
		}
		for i, l := range splitLines(seen) {
			for _, pat := range a.Patterns {
				if bytes.Contains(l, []byte(pat)) {
					res.ResultCount++
					if len(res.Matches) < maxMatches {
						res.Matches = append(res.Matches, Match{Path: p, Line: i + 1})
					}
					break
				}
			}
		}
	}
	id, err := b.issue(a.Finding, Receipt{Kind: "search", Query: &Query{Patterns: a.Patterns, Scope: a.Scope},
		ResultCount: res.ResultCount, Matches: res.Matches})
	if err != nil {
		return "", e, ErrProvider
	}
	res.Receipt = id
	if id != "" {
		e.Receipts = []string{id}
	}
	e.Matches = res.ResultCount
	out, err := json.Marshal(res)
	return string(out), e, err
}

// finding enforces the one rule of the critique tools: a receipt is issued for one finding.
func (b *Broker) finding(f string) error {
	if b.rs == nil {
		if f != "" {
			return ErrBadArguments
		}
		return nil
	}
	if !findingID.MatchString(f) {
		return ErrBadArguments
	}
	return nil
}

func (b *Broker) issue(finding string, r Receipt) (string, error) {
	if b.rs == nil {
		return "", nil
	}
	r.Run, r.Snapshot, r.IssuedTo, r.Finding = b.bind.Run, b.bind.Snapshot, b.bind.IssuedTo, finding
	return b.rs.Issue(r)
}

// ValidateReceipts is the binding rule of spec section 8.2: every id must exist in the tool's
// own store and have been issued for this run, this snapshot, this finding and this reviewer.
// A reviewer cannot create a receipt, so an invented or borrowed id fails here.
func (b *Broker) ValidateReceipts(finding string, ids []string) error {
	if b.rs == nil || len(ids) == 0 {
		return ErrReceiptUnbound
	}
	for _, id := range ids {
		r, ok := b.rs.Lookup(id)
		if !ok || r.ID != id || r.Run != b.bind.Run || r.Snapshot != b.bind.Snapshot ||
			r.IssuedTo != b.bind.IssuedTo || r.Finding != finding {
			return ErrReceiptUnbound
		}
	}
	return nil
}

func (b *Broker) inInventory(p string) bool {
	paths := b.snap.Paths()
	i := sort.SearchStrings(paths, p)
	return i < len(paths) && paths[i] == p
}

// Windows lists the inclusive line ranges the broker served, per path.
func (b *Broker) Windows() map[string][][2]int {
	out := make(map[string][][2]int, len(b.served))
	for p, w := range b.served {
		out[p] = append([][2]int(nil), w...)
	}
	return out
}

// Observed lists the files whose every line the broker served, sorted.
func (b *Broker) Observed() []string {
	var out []string
	for p := range b.served {
		if b.complete(p) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// NotServed returns, in the given order, the declared-read files the broker did not serve in
// full. The caller records each as skipped with the reason "not-served" (spec section 8.6).
func (b *Broker) NotServed(declaredRead []string) []string {
	var out []string
	for _, p := range declaredRead {
		if !b.complete(p) {
			out = append(out, p)
		}
	}
	return out
}

func (b *Broker) complete(p string) bool {
	spans, ok := b.served[p]
	if !ok {
		return false
	}
	n := b.size[p]
	if n == 0 {
		return true
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	next := 1
	for _, s := range spans {
		if s[0] > next {
			return false
		}
		next = max(next, s[1]+1)
	}
	return next > n
}

// splitLines keeps each line's terminator, so the served bytes are exactly the snapshot's.
func splitLines(b []byte) [][]byte {
	var out [][]byte
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			out = append(out, b)
			break
		}
		out = append(out, b[:i+1])
		b = b[i+1:]
	}
	return out
}
