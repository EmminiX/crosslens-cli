// Package pass checks a submitted pass envelope against the snapshot and turns an accepted one into
// the stored pass and its receipts (spec sections 8.1, 8.2, 8.4, 8.6 and 8.7).
//
// Every evidence rule runs on raw snapshot bytes. Digests are written by the tool and never taken
// from the reviewer. Nothing from a rejected file is returned for storage.
package pass

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/EmminiX/crosslens-cli/internal/redact"
	"github.com/EmminiX/crosslens-cli/internal/schema"
	"golang.org/x/text/unicode/norm"
)

// MaxSpanLines is the longest span a finding may cite.
const MaxSpanLines = 400

// Source serves the raw bytes of one inventory file. snapshot.Reader is one.
type Source interface {
	Read(path string) ([]byte, error)
}

// Other is what the sealed pass on the other side of the run holds, for the contamination check.
type Other struct {
	Canary      string
	FindingIDs  []string
	ReceiptIDs  []string
	CoverageIDs []string
}

// Input is everything Check needs. Run, Pass and Lens are what the run declares, Snapshot is the
// manifest's snapshot digest and NextReceipt the number of the first receipt to issue.
type Input struct {
	Doc         []byte
	Run, Pass   string
	Lens        string
	Snapshot    string
	Inventory   []string
	Src         Source
	Other       *Other
	NextReceipt int
	Now         time.Time
	// Beyond is true when the part of the file past Doc holds the other pass's canary or ids. The
	// command streams the whole file for it, because Doc stops at the size cap plus one byte.
	Beyond bool
	// Runner is the record of a pass sent through the runner (M8). Nil for a harness submission.
	Runner *RunnerRecord
	// DiscoveryServed is tool-owned coverage for a harness pass. Nil preserves legacy stores.
	DiscoveryServed *[]string
}

// Result is the verdict. Errors empty means the pass is accepted and Stored and Receipts are set.
type Result struct {
	Errors       []schema.Error
	Contaminated bool
	Stored       []byte
	Receipts     []Receipt
	FindingIDs   []string
}

type span struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Anchor    string `json:"anchor"`
	Role      string `json:"role"`
}

type absence struct {
	Patterns    []string `json:"patterns"`
	Scope       string   `json:"scope"`
	ScopeReason *string  `json:"scope_reason"`
}

// Finding is a finding as submitted (spec 8.1).
type Finding struct {
	ID                string            `json:"id"`
	Title             string            `json:"title"`
	Claim             string            `json:"claim"`
	Bucket            string            `json:"bucket"`
	Severity          string            `json:"severity,omitempty"`
	SecurityEvidence  *SecurityEvidence `json:"security_evidence,omitempty"`
	ControlFamily     string            `json:"control_family"`
	SourceSpans       []span            `json:"source_spans"`
	Preconditions     []string          `json:"preconditions"`
	AbsenceQuery      *absence          `json:"absence_query"`
	CoverageAssertion struct {
		FilesRead []string `json:"files_read"`
		Window    string   `json:"window"`
	} `json:"coverage_assertion"`
	Standard string `json:"standard,omitempty"`
}

// StoredFinding is a finding with the fields only the tool writes (spec 8.2).
type StoredFinding struct {
	Finding
	EvidenceDigest string   `json:"evidence_digest"`
	Fingerprint    string   `json:"fingerprint"`
	Group          *string  `json:"group"`
	PolicySeverity string   `json:"policy_severity,omitempty"`
	ProofReceipts  []string `json:"proof_receipts"`
	Status         string   `json:"status"`
	Adjustments    any      `json:"adjustments"`
}

type coverageRow struct {
	Path   string  `json:"path"`
	State  string  `json:"state"`
	Reason *string `json:"reason"`
}

type envelope struct {
	Schema   string          `json:"schema"`
	Run      string          `json:"run"`
	Pass     string          `json:"pass"`
	Lens     string          `json:"lens"`
	Reviewer json.RawMessage `json:"reviewer"`
	Findings []Finding       `json:"findings"`
	Coverage []coverageRow   `json:"coverage"`
}

// RunnerRecord is what the runner observed of one pass (M8): the provider, the model the
// operator configured, the model id the provider returned, and the paths the broker served in
// full, sorted. Windows are the inclusive line ranges actually served. They are not stored.
type RunnerRecord struct {
	Provider        string              `json:"provider"`
	ConfiguredModel string              `json:"configured_model"`
	ReturnedModel   string              `json:"returned_model"`
	Served          []string            `json:"served"`
	Windows         map[string][][2]int `json:"-"`
}

// Ledger is the coverage accounting of one sealed pass. Declared is the reviewer's own ledger,
// counted, not checked for truth. Observed is the tool's serving log: at T0 to T2 the harness reads
// files itself, so there is nothing to count (spec 8.6).
type Ledger struct {
	Declared map[string]int `json:"declared"`
	Observed string         `json:"observed"`
}

// StoredPass is the file a sealed pass is kept in.
type StoredPass struct {
	Schema          string          `json:"schema"`
	Run             string          `json:"run"`
	Pass            string          `json:"pass"`
	Lens            string          `json:"lens"`
	Reviewer        json.RawMessage `json:"reviewer"`
	Findings        []StoredFinding `json:"findings"`
	Coverage        []coverageRow   `json:"coverage"`
	Ledger          Ledger          `json:"ledger"`
	Runner          *RunnerRecord   `json:"runner,omitempty"`
	DiscoveryServed *[]string       `json:"discovery_served,omitempty"`
	Redactions      int             `json:"redactions"`
	SubmittedAt     string          `json:"submitted_at"`
}

// The id only. RE2 has no lookaround, and eating both separators hides the next id
// ("A-0001 B-0001"). contaminated checks the neighbours itself.
var idToken = regexp.MustCompile(`[AB]-[0-9]{4}|[RC]-[AB]-[0-9]{4,}|R-[0-9]{4,}`)

// Lines splits raw bytes at "\n" and keeps every other byte, so a span is the exact bytes of the
// file. A final newline does not start another line. Spans, windows and searches all use it.
func Lines(b []byte) [][]byte {
	if len(b) == 0 {
		return nil
	}
	ls := bytes.SplitAfter(b, []byte("\n"))
	if len(ls[len(ls)-1]) == 0 {
		ls = ls[:len(ls)-1]
	}
	return ls
}

type fileInfo struct {
	raw   []byte
	lines [][]byte
	// regions are the secret regions of the WHOLE raw file, found once, so a span that starts
	// inside a multi-line secret is still judged against the region that began above it.
	regions []redact.Region
	// starts[i] is the byte offset of line i+1.
	starts []int
}

// overlaps reports whether any occurrence of anchor inside the span [off, off+len(text)) touches a
// secret region, and how many regions touch the span.
func (f *fileInfo) overlaps(off int, text []byte, anchor string) bool {
	for at := 0; at < len(text); {
		j := bytes.Index(text[at:], []byte(anchor))
		if j < 0 {
			return false
		}
		a, b := off+at+j, off+at+j+len(anchor)
		for _, r := range f.regions {
			if a < r.End && r.Start < b {
				return true
			}
		}
		at += j + 1
	}
	return false
}

func (f *fileInfo) redactions(off, n int) int {
	c := 0
	for _, r := range f.regions {
		if off < r.End && r.Start < off+n {
			c++
		}
	}
	return c
}

// windowHolds reports whether every line of [start, end] was served for path.
// The broker records each read as its own window; adjacent reads merge, a gap does not.
func windowHolds(windows map[string][][2]int, path string, start, end int) bool {
	ws := append([][2]int(nil), windows[path]...)
	sort.Slice(ws, func(i, j int) bool { return ws[i][0] < ws[j][0] })
	next := start
	for _, w := range ws {
		if w[1] < next {
			continue
		}
		if w[0] > next {
			return false
		}
		next = max(next, w[1]+1)
		if next > end {
			return true
		}
	}
	return false
}

// Check applies every rule to one submitted file. A returned error is a fault of the environment
// (an object that can no longer be read), never a problem in the file.
func Check(in Input) (Result, error) {
	if in.Other != nil && (in.Beyond || contaminated(in.Doc, in.Other, 0)) {
		return Result{Errors: []schema.Error{{Code: "contamination", Path: "", Rule: "other-pass"}}, Contaminated: true}, nil
	}
	errs, err := schema.ValidatePass(in.Doc)
	if err != nil {
		return Result{}, err
	}
	if errs != nil {
		return Result{Errors: absencePatterns(errs)}, nil
	}
	var env envelope
	if err := json.Unmarshal(in.Doc, &env); err != nil {
		return Result{}, fmt.Errorf("a schema-valid envelope did not decode: %w", err)
	}
	var out []schema.Error
	add := func(code, path, rule string) { out = append(out, schema.Error{Code: code, Path: path, Rule: rule}) }
	for _, h := range [][3]string{{"run", env.Run, in.Run}, {"pass", env.Pass, in.Pass}, {"lens", env.Lens, in.Lens}} {
		if h[1] != h[2] {
			add("schema", "/"+h[0], "mismatch")
		}
	}
	inv := map[string]bool{}
	for _, p := range in.Inventory {
		inv[p] = true
	}
	// Every inventory file is read and learned first, so a secret seen with its shape in one place
	// is also a region wherever it is repeated without it, in any file.
	var scrub redact.Scrubber
	files := map[string]*fileInfo{}
	for _, p := range in.Inventory {
		raw, err := in.Src.Read(p)
		if err != nil {
			return Result{}, err
		}
		scrub.Learn(string(raw))
		files[p] = &fileInfo{raw: raw, lines: Lines(raw)}
	}
	for _, f := range files {
		f.regions = scrub.Regions(string(f.raw))
		for off := 0; len(f.starts) < len(f.lines); {
			f.starts = append(f.starts, off)
			off += len(f.lines[len(f.starts)-1])
		}
	}
	load := func(p string) (*fileInfo, error) { return files[p], nil }

	seen := map[string]bool{}
	servedPath := map[string]bool{}
	var windows map[string][][2]int
	if in.Runner != nil {
		for _, p := range in.Runner.Served {
			servedPath[p] = true
		}
		windows = in.Runner.Windows
	}
	type cited struct {
		digest, fingerprint string
		served              []ServedSpan
	}
	var evid []cited
	for i, f := range env.Findings {
		at := fmt.Sprintf("/findings/%d", i)
		if seen[f.ID] {
			add("duplicate-id", at+"/id", "unique")
		}
		seen[f.ID] = true
		c := cited{}
		digest := sha256.New()
		ok := true
		hasEntry := false
		for j, s := range f.SourceSpans {
			sat := fmt.Sprintf("%s/source_spans/%d", at, j)
			if s.Role == "entry_point" {
				hasEntry = true
			}
			if !inv[s.Path] {
				add("path-not-in-inventory", sat+"/path", "inventory")
				ok = false
				continue
			}
			if in.Runner != nil && !windowHolds(windows, s.Path, s.StartLine, s.EndLine) {
				add("span-not-served", sat+"/path", "served")
				ok = false
				continue
			}
			fi, err := load(s.Path)
			if err != nil {
				return Result{}, err
			}
			switch {
			case s.EndLine < s.StartLine:
				add("span-missing", sat, "order")
				ok = false
				continue
			case s.EndLine > len(fi.lines):
				add("span-missing", sat, "lines-exist")
				ok = false
				continue
			case s.EndLine-s.StartLine+1 > MaxSpanLines:
				add("span-missing", sat, "max-lines")
				ok = false
				continue
			}
			text := bytes.Join(fi.lines[s.StartLine-1:s.EndLine], nil)
			off := fi.starts[s.StartLine-1]
			switch {
			case !bytes.Contains(text, []byte(s.Anchor)):
				add("anchor-missing", sat+"/anchor", "in-span")
				ok = false
				continue
			case fi.overlaps(off, text, s.Anchor):
				add("anchor-in-redacted-region", sat+"/anchor", "redaction")
				ok = false
				continue
			}
			digest.Write(text)
			n := fi.redactions(off, len(text))
			sum := sha256.Sum256(text)
			c.served = append(c.served, ServedSpan{s.Path, s.StartLine, s.EndLine, hex.EncodeToString(sum[:]), n})
		}
		for k, p := range f.CoverageAssertion.FilesRead {
			if !inv[p] {
				add("path-not-in-inventory", fmt.Sprintf("%s/coverage_assertion/files_read/%d", at, k), "inventory")
			}
		}
		if f.AbsenceQuery != nil && !hasEntry {
			add("absence-missing-entry-point", at+"/source_spans", "entry-point")
		}
		if ok {
			c.digest = hex.EncodeToString(digest.Sum(nil))
			c.fingerprint = Fingerprint(f.ControlFamily, f.SourceSpans[0].Path, f.SourceSpans[0].Anchor)
		}
		evid = append(evid, c)
	}
	out = append(out, coverage(env.Coverage, in.Inventory, inv)...)
	if len(out) > 0 {
		return Result{Errors: out}, nil
	}

	// Accepted. Receipts, the search, the stored pass.
	res := Result{}
	next := in.NextReceipt
	issue := func(r Receipt) string {
		r.Schema, r.ID, r.Run, r.Snapshot, r.IssuedTo = "crosslens.receipt/1", fmt.Sprintf("R-%04d", next), in.Run, in.Snapshot, in.Pass
		r.CreatedAt = in.Now.UTC().Format("2006-01-02T15:04:05Z")
		next++
		res.Receipts = append(res.Receipts, r)
		return r.ID
	}
	// A runner pass: a row the envelope declares read but the broker never served is recorded as
	// skipped with the reason not-served, and the declared ledger counts it (spec 8.6). A harness
	// submission keeps its rows exactly as declared.
	cov := env.Coverage
	if in.Runner != nil {
		cov = slices.Clone(env.Coverage)
		for i, c := range cov {
			if c.State == "read" && !servedPath[c.Path] {
				reason := "not-served"
				cov[i].State, cov[i].Reason = "skipped", &reason
			}
		}
	}
	served := in.DiscoveryServed
	if in.Runner != nil {
		v := slices.Clone(in.Runner.Served)
		served = &v
	}
	sp := StoredPass{Schema: "crosslens.stored-pass/1", Run: in.Run, Pass: in.Pass, Lens: env.Lens, Reviewer: env.Reviewer,
		Coverage: cov, Runner: in.Runner, DiscoveryServed: served, SubmittedAt: in.Now.UTC().Format("2006-01-02T15:04:05Z")}
	for i, f := range env.Findings {
		if e := f.SecurityEvidence; e != nil && e.Verdict == "confirmed" {
			f.Severity = SecurityPriority(e.Severity)
		}
		sf := StoredFinding{Finding: f, EvidenceDigest: evid[i].digest, Fingerprint: evid[i].fingerprint,
			PolicySeverity: f.Severity, Status: "candidate", ProofReceipts: []string{}}
		sf.ProofReceipts = append(sf.ProofReceipts, issue(Receipt{Finding: f.ID, Kind: "span", ServedSpans: evid[i].served}))
		if f.AbsenceQuery != nil {
			q := *f.AbsenceQuery
			count, matches, err := search(in, q, load)
			if errors.Is(err, errPatternNewline) {
				return Result{Errors: []schema.Error{{Code: "absence-patterns", Path: fmt.Sprintf("/findings/%d/absence_query/patterns", i), Rule: "one-line"}}}, nil
			}
			if err != nil {
				return Result{}, err
			}
			q.Scope = scrubAll(&scrub, []string{q.Scope})[0]
			f.AbsenceQuery.Scope = q.Scope
			sf.ProofReceipts = append(sf.ProofReceipts, issue(Receipt{Finding: f.ID, Kind: "search", ServedSpans: []ServedSpan{},
				Query: &Query{Patterns: scrubAll(&scrub, q.Patterns), Scope: q.Scope}, ResultCount: &count, Matches: &matches}))
		}
		sp.Findings = append(sp.Findings, sf)
		res.FindingIDs = append(res.FindingIDs, f.ID)
	}
	sp.Ledger = Ledger{Declared: map[string]int{"read": 0, "skipped": 0, "failed": 0}, Observed: "not observable at this tier"}
	for _, c := range cov {
		sp.Ledger.Declared[c.State]++
	}
	raw, err := json.Marshal(sp)
	if err != nil {
		return Result{}, err
	}
	// Free text of the stored pass goes through the one redaction step. The spans were already
	// checked, so no anchor can sit in a redacted region.
	cleaned, n, err := scrub.JSON(raw)
	if err != nil {
		return Result{}, err
	}
	if n > 0 {
		var back StoredPass
		if err := json.Unmarshal(cleaned, &back); err != nil {
			return Result{}, err
		}
		back.Redactions = n
		if cleaned, err = json.Marshal(back); err != nil {
			return Result{}, err
		}
	}
	res.Stored = cleaned
	return res, nil
}

// jsonDecoded copies doc with JSON string escapes expanded and maps from onto that copy.
// A broken escape is left as written.
// ponytail: one pass, no JSON parser. A surrogate pair stays two runes.
// A backslash outside a string is not valid JSON, so every escape is decoded.
func jsonDecoded(doc []byte, from int) ([]byte, int) {
	if bytes.IndexByte(doc, '\\') < 0 {
		return doc, from
	}
	out := make([]byte, 0, len(doc))
	mapped, seen := 0, from <= 0
	for i := 0; i < len(doc); {
		if !seen && i >= from {
			mapped, seen = len(out), true
		}
		c := doc[i]
		if c == '\\' {
			if lit, n, ok := jsonEscape(doc[i:]); ok {
				if !seen && i+n > from {
					mapped, seen = len(out), true
				}
				out = append(out, lit...)
				i += n
				continue
			}
		}
		out = append(out, c)
		i++
	}
	if !seen {
		mapped = len(out)
	}
	return out, mapped
}

func jsonEscape(s []byte) ([]byte, int, bool) {
	if len(s) < 2 || s[0] != '\\' {
		return nil, 0, false
	}
	switch s[1] {
	case '"', '\\', '/':
		return s[1:2], 2, true
	case 'b':
		return []byte{'\b'}, 2, true
	case 'f':
		return []byte{'\f'}, 2, true
	case 'n':
		return []byte{'\n'}, 2, true
	case 'r':
		return []byte{'\r'}, 2, true
	case 't':
		return []byte{'\t'}, 2, true
	case 'u':
		if len(s) < 6 {
			return nil, 0, false
		}
		r, err := strconv.ParseUint(string(s[2:6]), 16, 16)
		if err != nil {
			return nil, 0, false
		}
		var buf [utf8.UTFMax]byte
		n := utf8.EncodeRune(buf[:], rune(r))
		return buf[:n], 6, true
	default:
		return nil, 0, false
	}
}

// contaminated is true when the document holds the other pass's canary or one of its finding or
// receipt ids as a whole token. Only a match that ends at or after byte from counts: the bytes
// before it were already judged with their own context.
func contaminated(doc []byte, o *Other, from int) bool {
	doc, from = jsonDecoded(doc, from)
	if o.Canary != "" && bytes.Contains(doc[max(0, from-len(o.Canary)+1):], []byte(o.Canary)) {
		return true
	}
	// ponytail: FindAll resumes after a raw match, so a real id inside a boundary miss is
	// skipped. Rescan one byte later. O(n^2) on a run of misses.
	for pos := 0; pos < len(doc); {
		m := idToken.FindIndex(doc[pos:])
		if m == nil {
			break
		}
		start, end := pos+m[0], pos+m[1]
		if !idBoundary(doc, start-1) || !idBoundary(doc, end) {
			pos = start + 1
			continue
		}
		id := string(doc[start:end])
		if end > from && (slices.Contains(o.FindingIDs, id) || slices.Contains(o.ReceiptIDs, id) || slices.Contains(o.CoverageIDs, id)) {
			return true
		}
		pos = end
	}
	return false
}

// idBoundary reports a separator: start, end, or a byte that is not an ASCII letter or digit.
func idBoundary(doc []byte, i int) bool {
	if i < 0 || i >= len(doc) {
		return true
	}
	b := doc[i]
	return (b < '0' || b > '9') && (b < 'A' || b > 'Z') && (b < 'a' || b > 'z')
}

// ContaminatedReader streams r in chunks and reports whether it holds the other pass's canary or
// one of its ids. Chunks overlap, so a token cut at a boundary is still found. The kept tail only
// gives context: a token that starts at its first byte has lost the character before it, so a
// match must reach into the new chunk to count.
func ContaminatedReader(r io.Reader, o *Other) (bool, error) {
	keep := max(len(o.Canary), 64)
	buf := make([]byte, 0, 1<<20+keep)
	chunk := make([]byte, 1<<20)
	for {
		n, err := r.Read(chunk)
		from := len(buf)
		buf = append(buf, chunk[:n]...)
		if n > 0 && contaminated(buf, o, from) {
			return true, nil
		}
		if len(buf) > keep {
			buf = append(buf[:0], buf[len(buf)-keep:]...)
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// absencePatterns gives the pattern-count rule of spec 8.4 its own code. validate keeps calling it
// a schema problem, as before.
func absencePatterns(errs []schema.Error) []schema.Error {
	hit := map[string]bool{}
	for _, e := range errs {
		if p, ok := strings.CutSuffix(e.Path, "/absence_query/patterns"); ok || strings.Contains(e.Path, "/absence_query/patterns/") {
			if !ok {
				p, _, _ = strings.Cut(e.Path, "/absence_query/patterns/")
			}
			hit[p] = true
		}
	}
	if len(hit) == 0 {
		return errs
	}
	var out []schema.Error
	for _, e := range errs {
		p, _, found := strings.Cut(e.Path, "/absence_query")
		switch {
		case !found || !hit[p]:
			out = append(out, e)
		case strings.HasSuffix(e.Path, "/absence_query"):
			// the collateral "not an object" error of the anyOf; the pattern error says more
		default:
			e.Code = "absence-patterns"
			out = append(out, e)
		}
	}
	return out
}

// coverage checks the ledger: every inventory file exactly once, nothing else.
func coverage(rows []coverageRow, inventory []string, inv map[string]bool) []schema.Error {
	var out []schema.Error
	have := map[string]int{}
	for i, r := range rows {
		have[r.Path]++
		switch {
		case !inv[r.Path]:
			out = append(out, schema.Error{Code: "path-not-in-inventory", Path: fmt.Sprintf("/coverage/%d/path", i), Rule: "inventory"})
		case have[r.Path] == 2:
			out = append(out, schema.Error{Code: "coverage-incomplete", Path: fmt.Sprintf("/coverage/%d/path", i), Rule: "once"})
		}
	}
	shown := 0
	for _, p := range inventory {
		if have[p] == 0 && shown < 20 {
			out = append(out, schema.Error{Code: "coverage-incomplete", Path: "/coverage/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(p), Rule: "missing"})
			shown++
		}
	}
	return out
}

// search runs the search of an absence claim over the inventory of one submission.
func search(in Input, q absence, load func(string) (*fileInfo, error)) (int, []Match, error) {
	return Search(in.Inventory, q.Patterns, q.Scope, func(p string) ([][]byte, []redact.Region, error) {
		fi, err := load(p)
		if err != nil {
			return nil, nil, err
		}
		return fi.lines, fi.regions, nil
	})
}

// errPatternNewline is a bad pattern, not a fault of the snapshot.
var errPatternNewline = errors.New("a pattern is one line: it must not contain a newline")

// Search runs the fixed-string search of spec 8.4 over the raw bytes of the scope, which is
// "inventory" or a path prefix. The count is the number of lines holding at least one pattern.
// Matches are locations only, at most 50, in path order.
//
// A match that touches a secret region of the file is not counted. Otherwise a count would answer
// "does the secret start with these characters?", and a search could recover a secret one guess at a
// time (spec 10.2). A pattern containing a newline is refused: the scan is one line at a time, so
// that pattern would otherwise count as zero.
func Search(inventory, patterns []string, scope string, file func(string) ([][]byte, []redact.Region, error)) (int, []Match, error) {
	for _, pat := range patterns {
		if strings.Contains(pat, "\n") {
			return 0, nil, errPatternNewline
		}
	}
	matches := []Match{}
	count := 0
	paths := slices.Clone(inventory)
	sort.Strings(paths)
	for _, p := range paths {
		// A scope is a whole path or a directory, never half a name.
		if d := strings.TrimSuffix(scope, "/"); scope != "inventory" && p != d && !strings.HasPrefix(p, d+"/") {
			continue
		}
		ls, regions, err := file(p)
		if err != nil {
			return 0, nil, err
		}
		off := 0
		for n, l := range ls {
			if hit(l, off, patterns, regions) {
				count++
				if len(matches) < 50 {
					matches = append(matches, Match{p, n + 1})
				}
			}
			off += len(l)
		}
	}
	return count, matches, nil
}

// hit reports whether line l, which starts at byte off of its file, holds a pattern outside every
// secret region.
func hit(l []byte, off int, patterns []string, regions []redact.Region) bool {
	for _, pat := range patterns {
		for at := 0; at < len(l); {
			j := bytes.Index(l[at:], []byte(pat))
			if j < 0 {
				break
			}
			a, b := off+at+j, off+at+j+len(pat)
			if !slices.ContainsFunc(regions, func(r redact.Region) bool { return a < r.End && r.Start < b }) {
				return true
			}
			at += j + 1
		}
	}
	return false
}

// Fingerprint is SHA-256 over control family, the normalised path of the first span and its
// normalised anchor (spec 8.2 and 8.5). Bucket, severity and line numbers are not inputs.
func Fingerprint(family, path, anchor string) string {
	h := sha256.New()
	for _, part := range []string{family, NormalisePath(path), NormaliseAnchor(anchor)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// NormalisePath uses forward slashes and Unicode NFC.
func NormalisePath(p string) string { return norm.NFC.String(strings.ReplaceAll(p, `\`, "/")) }

// NormaliseAnchor trims the anchor and collapses each inner run of white space to one space.
func NormaliseAnchor(a string) string {
	return norm.NFC.String(strings.Join(strings.FieldsFunc(a, unicode.IsSpace), " "))
}

// scrubAll redacts each string as an operator-supplied one, so a receipt
// never keeps a secret that a pattern quotes or a guess at one.
func scrubAll(s *redact.Scrubber, in []string) []string {
	out := make([]string, len(in))
	for i, x := range in {
		out[i], _ = s.Operator(x)
	}
	return out
}
