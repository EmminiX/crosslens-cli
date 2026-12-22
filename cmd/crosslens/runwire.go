package main

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/evidence"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/runner"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// The three adapters below are the trust boundary of the API runner: what the broker may read,
// what leaves the machine, and which evidence an assessment may cite.

// runSnapshot is runner.Snapshot over the manifest and the one root-confined reader. The broker
// sees the selected paths and the manifest's own exclusion reasons, and nothing else.
type runSnapshot struct {
	src     evidence.Source
	paths   []string // sorted
	reasons map[string]string
	globs   []string          // the run's own secret globs
	cache   map[string][]byte // ponytail: the whole inventory is held in memory, as evidence.New already does
}

func newRunSnapshot(m *state.Manifest) *runSnapshot {
	s := &runSnapshot{src: snapshot.NewReader(background(), &m.Snapshot), reasons: map[string]string{}, globs: m.SecretGlobs, cache: map[string][]byte{}}
	for _, f := range m.Selected {
		s.paths = append(s.paths, f.Path)
	}
	sort.Strings(s.paths)
	for _, x := range m.Excluded {
		s.reasons[x.Path] = x.Reason
	}
	return s
}

func (s *runSnapshot) Paths() []string { return slices.Clone(s.paths) }

// Read refuses a path outside the inventory before the reader is asked for anything.
func (s *runSnapshot) Read(p string) ([]byte, error) {
	if _, ok := slices.BinarySearch(s.paths, p); !ok {
		return nil, runner.ErrNotInventory
	}
	if b, ok := s.cache[p]; ok {
		return slices.Clone(b), nil
	}
	b, err := s.src.Read(p)
	if err != nil {
		return nil, err
	}
	s.cache[p] = b
	return slices.Clone(b), nil
}

// Excluded gives the reader's own order: the secret-path name check on the path as given (spec
// 10.1 rule 3), then the manifest's reason. A secret name the commit does not hold is still a secret.
func (s *runSnapshot) Excluded(p string) string {
	if snapshot.IsSecretPath(p, s.globs) {
		return "secret-path"
	}
	return s.reasons[p]
}

// learnedRedactor is the runner's Redactor. It wraps the scrubber that has read every inventory
// file, so a value learned from one file is cut out where another file repeats it bare. A fresh
// scrubber would see token shapes only.
func learnedRedactor(m *state.Manifest, now time.Time) (runner.Redactor, error) {
	s, err := learnedScrubber(m, now)
	if err != nil {
		return nil, err
	}
	return scrubberRedactor(s), nil
}

// learnedScrubber is the scrubber that has read every inventory file.
func learnedScrubber(m *state.Manifest, now time.Time) (*redact.Scrubber, error) {
	srv, err := evidenceServer(m, now)
	if err != nil {
		return nil, err
	}
	return srv.Scrubber(), nil
}

func scrubberRedactor(s *redact.Scrubber) runner.Redactor {
	return func(text []byte) ([]byte, int) {
		out, n := s.String(string(text))
		return []byte(out), n
	}
}

// scrubberSpans is runner.Spans over the scrubber, the same regions evidence.Server counts.
func scrubberSpans(s *redact.Scrubber) runner.Spans {
	return func(text []byte) [][2]int {
		var out [][2]int
		for _, r := range s.Regions(string(text)) {
			out = append(out, [2]int{r.Start, r.End})
		}
		return out
	}
}

// receiptBook is runner.ReceiptStore over the run's receipt list, read in the same transaction
// that will commit it. The caller commits Added() after the pass.
type receiptBook struct {
	all   []pass.Receipt
	first int // index of the first receipt this book issued
	now   time.Time
}

// cloneReceipts copies receipts with nothing shared: a change to the copy never reaches the source
// and the other way round. slices.Clone keeps nil as nil, and the receipt schema tells them apart.
func cloneReceipts(in []pass.Receipt) []pass.Receipt {
	out := slices.Clone(in)
	for i := range out {
		r := &out[i]
		r.ServedSpans = slices.Clone(r.ServedSpans)
		if r.Query != nil {
			q := *r.Query
			q.Patterns = slices.Clone(q.Patterns)
			r.Query = &q
		}
		if r.ResultCount != nil {
			n := *r.ResultCount
			r.ResultCount = &n
		}
		if r.Matches != nil {
			ms := slices.Clone(*r.Matches)
			r.Matches = &ms
		}
	}
	return out
}

func newReceiptBook(existing []pass.Receipt, now time.Time) *receiptBook {
	return &receiptBook{all: cloneReceipts(existing), first: len(existing), now: now}
}

// Issue stores a receipt exactly as the broker bound it. Only a window or a search is issued.
func (b *receiptBook) Issue(r runner.Receipt) (string, error) {
	pr := pass.Receipt{Schema: "crosslens.receipt/1", ID: evidence.ReceiptNumber(b.all), Run: r.Run, Snapshot: r.Snapshot,
		IssuedTo: r.IssuedTo, Finding: r.Finding, Kind: r.Kind, ServedSpans: []pass.ServedSpan{},
		CreatedAt: b.now.UTC().Format("2006-01-02T15:04:05Z")}
	for _, s := range r.Spans {
		pr.ServedSpans = append(pr.ServedSpans, pass.ServedSpan(s))
	}
	switch {
	case r.Kind == "window" && len(r.Spans) == 1:
	case r.Kind == "search" && r.Query != nil:
		n := r.ResultCount
		ms := []pass.Match{}
		for _, m := range r.Matches {
			ms = append(ms, pass.Match(m))
		}
		pr.Query = &pass.Query{Patterns: slices.Clone(r.Query.Patterns), Scope: r.Query.Scope}
		pr.ResultCount, pr.Matches = &n, &ms
	default:
		return "", fmt.Errorf("receipt of kind %q cannot be issued", r.Kind)
	}
	b.all = append(b.all, pr)
	return pr.ID, nil
}

// Lookup answers only ids in the list and maps every field back unchanged.
func (b *receiptBook) Lookup(id string) (runner.Receipt, bool) {
	i := slices.IndexFunc(b.all, func(p pass.Receipt) bool { return p.ID == id })
	if i < 0 {
		return runner.Receipt{}, false
	}
	p := b.all[i]
	r := runner.Receipt{ID: p.ID, Run: p.Run, Snapshot: p.Snapshot, IssuedTo: p.IssuedTo, Finding: p.Finding, Kind: p.Kind}
	for _, s := range p.ServedSpans {
		r.Spans = append(r.Spans, runner.ServedSpan(s))
	}
	if p.Query != nil {
		r.Query = &runner.Query{Patterns: slices.Clone(p.Query.Patterns), Scope: p.Query.Scope}
	}
	if p.ResultCount != nil {
		r.ResultCount = *p.ResultCount
	}
	if p.Matches != nil {
		r.Matches = []runner.Match{}
		for _, m := range *p.Matches {
			r.Matches = append(r.Matches, runner.Match(m))
		}
	}
	return r, true
}

// Added returns the receipts this book issued, in order, for the caller to commit.
func (b *receiptBook) Added() []pass.Receipt { return cloneReceipts(b.all[b.first:]) }
