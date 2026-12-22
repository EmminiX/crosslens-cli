package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/runner"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

const boundaryToken = "TOKEN=tok_9f8e7d6c5b4a3210\n"

// manifestOf reads the manifest of a prepared run.
func manifestOf(t *testing.T, run string) *state.Manifest {
	t.Helper()
	dir, err := state.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	r, err := state.Open(dir, run)
	if err != nil {
		t.Fatal(err)
	}
	l, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	return &l.Manifest
}

// spyReader counts reads and fails the first one when fail is set.
type spyReader struct {
	reads int
	fail  bool
}

func (s *spyReader) Read(string) ([]byte, error) {
	s.reads++
	if s.fail && s.reads == 1 {
		return nil, errors.New("object gone")
	}
	return []byte("x"), nil
}

func readSpanErr(t *testing.T, b *runner.Broker, path string) error {
	t.Helper()
	args, _ := json.Marshal(map[string]any{"path": path, "start_line": 1, "end_line": 1})
	_, err := b.Call("read_span", args)
	return err
}

// scribble changes every nested field a receipt holds, the way a careless caller would.
func scribble(rs []pass.Receipt) {
	for i := range rs {
		r := &rs[i]
		for j := range r.ServedSpans {
			r.ServedSpans[j].SHA256 = "x"
		}
		if r.Query != nil {
			r.Query.Patterns[0], r.Query.Scope = "x", "x"
		}
		if r.ResultCount != nil {
			*r.ResultCount = 99
		}
		if r.Matches != nil {
			for j := range *r.Matches {
				(*r.Matches)[j].Path = "x"
			}
		}
	}
}

func TestRunBoundary(t *testing.T) {
	t.Run("inventory_is_the_selection", func(t *testing.T) {
		files := map[string]string{"README.md": "hello\n", "src/a.go": "package a\n", "docs/notes.txt": "notes\n", ".env": boundaryToken}
		repo, _ := mkrepo(t, files)
		s := newRunSnapshot(manifestOf(t, prep(t, repo)))
		want := []string{"README.md", "docs/notes.txt", "src/a.go"}
		got := s.Paths()
		if !slices.Equal(got, want) {
			t.Fatalf("Paths() = %v, want %v", got, want)
		}
		got[0] = "tampered"
		if again := s.Paths(); !slices.Equal(again, want) {
			t.Fatalf("a caller changed the inventory: %v", again)
		}
		for _, p := range want {
			if b, err := s.Read(p); err != nil || string(b) != files[p] {
				t.Errorf("Read(%s) = %q, %v", p, b, err)
			}
		}
	})

	t.Run("paths_are_sorted", func(t *testing.T) {
		m := &state.Manifest{}
		m.Selected = []snapshot.File{{Path: "z.go"}, {Path: "a/b.go"}, {Path: "m.go"}}
		if got, want := newRunSnapshot(m).Paths(), []string{"a/b.go", "m.go", "z.go"}; !slices.Equal(got, want) {
			t.Fatalf("Paths() = %v, want %v", got, want)
		}
	})

	t.Run("read_hits_the_reader_once", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"README.md": "hello\n"})
		s := newRunSnapshot(manifestOf(t, prep(t, repo)))
		spy := &spyReader{fail: true}
		s.src = spy
		if _, err := s.Read("README.md"); err == nil {
			t.Fatal("the first read should have failed")
		}
		for i := 0; i < 3; i++ {
			if b, err := s.Read("README.md"); err != nil || string(b) != "x" {
				t.Fatalf("read %d: %q, %v", i, b, err)
			}
		}
		if spy.reads != 2 {
			t.Errorf("%d underlying reads, want 2: an error must not be cached and a success must be", spy.reads)
		}
	})

	t.Run("read_returns_detached_bytes", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"README.md": "hello\n"})
		s := newRunSnapshot(manifestOf(t, prep(t, repo)))
		s.src = &spyReader{}
		for _, when := range []string{"first read", "cache hit"} {
			b, err := s.Read("README.md")
			if err != nil || string(b) != "x" {
				t.Fatalf("%s: %q, %v", when, b, err)
			}
			b[0] = 'Z' // a caller changes what it was given
		}
		if b, _ := s.Read("README.md"); string(b) != "x" {
			t.Errorf("a caller changed the cached bytes: %q", b)
		}
	})

	t.Run("read_refuses_outside_the_inventory", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"README.md": "hello\n", ".env": boundaryToken})
		s := newRunSnapshot(manifestOf(t, prep(t, repo)))
		for _, p := range []string{".env", ".." + "/x", "/etc/passwd", "nope.txt", ""} {
			if b, err := s.Read(p); err == nil || b != nil {
				t.Errorf("Read(%q) = %q, %v: want an error and no bytes", p, b, err)
			}
		}
		spy := &spyReader{}
		s.src = spy
		if _, err := s.Read(".env"); err == nil || spy.reads != 0 {
			t.Errorf("a path outside Paths() reached the reader (%d reads, %v)", spy.reads, err)
		}
	})

	t.Run("exclusion_reasons_pass_through", func(t *testing.T) {
		repo, _ := mkrepo(t, map[string]string{"README.md": "hello\n", ".env": boundaryToken, "copy/settings": boundaryToken})
		os.Symlink(".env", filepath.Join(repo, "envlink"))
		os.Symlink("README.md", filepath.Join(repo, "readme-link"))
		cmdGit(t, repo, "add", "envlink", "readme-link")
		cmdGit(t, repo, "commit", "-q", "-m", "links")
		s := newRunSnapshot(manifestOf(t, prep(t, repo)))
		st, err := runner.OpenStore(t.TempDir(), "A")
		if err != nil {
			t.Fatal(err)
		}
		b := runner.NewBroker(s, func(x []byte) ([]byte, int) { return x, 0 }, st, runner.Binding{Run: "r", Snapshot: "sha256:x", IssuedTo: "A"}, nil)
		for _, c := range []struct {
			path, reason string
			refusal      *runner.Error
		}{
			{".env", "secret-path", runner.ErrSecret},
			{"copy/settings", "secret-alias", runner.ErrSecret},
			{"envlink", "symlink-to-secret", runner.ErrSecret},
			{"readme-link", "symlink", runner.ErrSymlink},
			// a secret name the commit does not hold is still a secret (spec 10.1 rule 3)
			{"deploy/prod.pem", "secret-path", runner.ErrSecret},
			{"nope.txt", "", runner.ErrNotInventory},
		} {
			if got := s.Excluded(c.path); got != c.reason {
				t.Errorf("Excluded(%s) = %q, want %q", c.path, got, c.reason)
			}
			if err := readSpanErr(t, b, c.path); !errors.Is(err, c.refusal) {
				t.Errorf("broker read of %s: %v, want %s", c.path, err, c.refusal.Kind)
			}
		}
		if got := s.Excluded("README.md"); got != "" {
			t.Errorf("Excluded(README.md) = %q, want none", got)
		}
	})

	t.Run("pinned_glob_refuses_absent_path", func(t *testing.T) {
		const absent = "deploy/team.vault" // matches only the operator's glob; the commit does not hold it
		repo, _ := mkrepo(t, map[string]string{"README.md": "hello\n"})
		t.Setenv("CROSSLENS_SECRET_GLOBS", "*.vault")
		m := manifestOf(t, prep(t, repo))
		t.Setenv("CROSSLENS_SECRET_GLOBS", "") // the run's own globs are the manifest's, not the environment's
		s := newRunSnapshot(m)
		if got := s.Excluded(absent); got != "secret-path" {
			t.Errorf("Excluded(%s) = %q, want secret-path", absent, got)
		}
		st, err := runner.OpenStore(t.TempDir(), "A")
		if err != nil {
			t.Fatal(err)
		}
		b := runner.NewBroker(s, func(x []byte) ([]byte, int) { return x, 0 }, st, runner.Binding{Run: "r", Snapshot: "sha256:x", IssuedTo: "A"}, nil)
		if err := readSpanErr(t, b, absent); !errors.Is(err, runner.ErrSecret) {
			t.Errorf("broker read of %s: %v, want %s", absent, err, runner.ErrSecret.Kind)
		}
		var se *snapshot.Error
		if _, err := snapshot.NewReader(background(), &m.Snapshot).Read(absent); !errors.As(err, &se) || se.Code != "secret-path-requested" {
			t.Errorf("the reader's own answer: %v, want secret-path-requested", err)
		}
	})

	// A password seen only inside a URL is learned there; the same value bare in another place
	// must not leave the machine either.
	secretValue := "fixture" + strings.Repeat("x7q", 3)
	redactorOf := func(t *testing.T) runner.Redactor {
		t.Helper()
		repo, _ := mkrepo(t, map[string]string{"deploy.txt": "url = postgres://svc:" + secretValue + "@db.internal/app\n"})
		red, err := learnedRedactor(manifestOf(t, prep(t, repo)), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return red
	}

	t.Run("learned_value_redacted_elsewhere", func(t *testing.T) {
		red := redactorOf(t)
		bare := "the password is " + secretValue + "\n"
		if fresh, n := (&redact.Scrubber{}).String(bare); n != 0 || fresh != bare {
			t.Fatalf("control: a fresh scrubber already redacts the bare value (%q, %d)", fresh, n)
		}
		out, n := red([]byte(bare))
		if n == 0 || strings.Contains(string(out), secretValue) {
			t.Errorf("the learned value left the machine: %q (%d redactions)", out, n)
		}
	})

	t.Run("redaction_keeps_line_count", func(t *testing.T) {
		red := redactorOf(t)
		key := "-----BEGIN RSA " + "PRIVATE KEY-----\nAAAA\nBBBB\n-----END RSA " + "PRIVATE KEY-----\n"
		in := "before\n" + key + "after " + secretValue + "\n"
		out, n := red([]byte(in))
		if n == 0 || strings.Contains(string(out), "AAAA") {
			t.Fatalf("nothing was redacted: %q (%d)", out, n)
		}
		if got, want := strings.Count(string(out), "\n"), strings.Count(in, "\n"); got != want {
			t.Errorf("line count %d, want %d", got, want)
		}
	})

	now := time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC)
	prior := []pass.Receipt{{Schema: "crosslens.receipt/1", ID: "R-0001"}, {Schema: "crosslens.receipt/1", ID: "R-0002"}}
	window := runner.Receipt{Run: "run-1", Snapshot: "sha256:abc", IssuedTo: "critique", Finding: "A-0001", Kind: "window",
		Spans: []runner.ServedSpan{{Path: "src/a.go", StartLine: 1, EndLine: 4, SHA256: "d1", Redactions: 2}}}
	search := runner.Receipt{Run: "run-1", Snapshot: "sha256:abc", IssuedTo: "B", Finding: "B-0002", Kind: "search",
		Query: &runner.Query{Patterns: []string{"foo", "bar"}, Scope: "src/"}, ResultCount: 2,
		Matches: []runner.Match{{Path: "src/a.go", Line: 3}, {Path: "src/b.go", Line: 9}}}

	t.Run("receipt_ids_continue_the_run", func(t *testing.T) {
		existing := slices.Grow(slices.Clone(prior), 4)
		book := newReceiptBook(existing, now.In(time.FixedZone("UTC+1", 3600)))
		for _, want := range []string{"R-0003", "R-0004"} {
			if id, err := book.Issue(window); err != nil || id != want {
				t.Fatalf("Issue = %q, %v, want %s", id, err, want)
			}
		}
		added := book.Added()
		if len(added) != 2 || added[0].ID != "R-0003" || added[1].ID != "R-0004" {
			t.Fatalf("Added() = %+v", added)
		}
		a := added[0]
		if a.Schema != "crosslens.receipt/1" || a.CreatedAt != "2026-10-11T12:00:00Z" || a.Query != nil || a.ResultCount != nil || a.Matches != nil {
			t.Errorf("window receipt: %+v", a)
		}
		// the run's list has spare capacity: an append of its own must not reach the book
		existing = append(existing, pass.Receipt{ID: "R-other"})
		if got := book.Added(); got[0].ID != "R-0003" || len(existing) != 3 {
			t.Errorf("the book shares the run's list: %+v", got)
		}
	})

	t.Run("receipt_binding_round_trips", func(t *testing.T) {
		empty := search
		empty.Matches, empty.ResultCount = []runner.Match{}, 0
		for name, in := range map[string]runner.Receipt{"window": window, "search": search, "search_no_match": empty} {
			book := newReceiptBook(prior, now)
			id, err := book.Issue(in)
			if err != nil {
				t.Fatal(name, err)
			}
			got, ok := book.Lookup(id)
			in.ID = id
			if !ok || !reflect.DeepEqual(got, in) {
				t.Errorf("%s: Lookup = %+v, %v\nwant %+v", name, got, ok, in)
			}
		}
	})

	t.Run("unknown_receipt_not_found", func(t *testing.T) {
		book := newReceiptBook(prior, now)
		book.Issue(window)
		for _, id := range []string{"R-0099", "R-0004", "R-0005", "r-0001", ""} {
			if _, ok := book.Lookup(id); ok {
				t.Errorf("Lookup(%q) found a receipt that was never issued", id)
			}
		}
		if _, ok := book.Lookup("R-0001"); !ok {
			t.Error("a receipt of the run's list was not found")
		}
	})

	t.Run("issue_refuses_other_shapes", func(t *testing.T) {
		two := window
		two.Spans = append(slices.Clone(window.Spans), window.Spans[0])
		noSpan, noQuery, unknown := window, search, window
		noSpan.Spans, noQuery.Query, unknown.Kind = nil, nil, "other"
		book := newReceiptBook(prior, now)
		for name, in := range map[string]runner.Receipt{"window_no_span": noSpan, "window_two_spans": two, "search_no_query": noQuery, "unknown_kind": unknown} {
			if id, err := book.Issue(in); err == nil {
				t.Errorf("%s: issued %s", name, id)
			}
		}
		if got := book.Added(); len(got) != 0 {
			t.Errorf("Added() = %+v, want none", got)
		}
	})

	// issued issues a window and a search receipt and returns the book, their ids and what Lookup
	// answers for each, taken before anything is changed.
	issued := func(t *testing.T, existing []pass.Receipt) (*receiptBook, []string, []runner.Receipt) {
		t.Helper()
		book := newReceiptBook(existing, now)
		var ids []string
		var want []runner.Receipt
		for _, in := range []runner.Receipt{window, search} {
			id, err := book.Issue(in)
			if err != nil {
				t.Fatal(err)
			}
			r, _ := book.Lookup(id)
			ids, want = append(ids, id), append(want, r)
		}
		return book, ids, want
	}

	t.Run("receipt_input_is_detached", func(t *testing.T) {
		src, ids, want := issued(t, nil)
		in := src.Added() // real window and search receipts, nested fields and all
		book := newReceiptBook(in, now)
		scribble(in)
		for i, id := range ids {
			if got, ok := book.Lookup(id); !ok || !reflect.DeepEqual(got, want[i]) {
				t.Errorf("%s: a change to the caller's list reached the book: %+v\nwant %+v", id, got, want[i])
			}
		}
	})

	t.Run("added_receipts_are_detached", func(t *testing.T) {
		book, ids, want := issued(t, prior)
		before, _ := json.Marshal(book.Added())
		scribble(book.Added())
		if after, _ := json.Marshal(book.Added()); string(after) != string(before) {
			t.Errorf("a change to Added() reached the book:\n%s\nwant\n%s", after, before)
		}
		for i, id := range ids {
			if got, ok := book.Lookup(id); !ok || !reflect.DeepEqual(got, want[i]) {
				t.Errorf("%s: Lookup after a change to Added(): %+v\nwant %+v", id, got, want[i])
			}
		}
	})

	t.Run("clone_keeps_nil_and_empty", func(t *testing.T) {
		zero, one := 0, 2
		span := pass.ServedSpan{Path: "a.go", StartLine: 1, EndLine: 2, SHA256: "h"}
		nilMatches, emptyMatches := []pass.Match(nil), []pass.Match{}
		lists := map[string][]pass.Receipt{
			"nil":   nil,
			"empty": {},
			"mixed": {
				{ID: "R-0001", ServedSpans: nil, Query: nil, ResultCount: nil, Matches: nil},
				{ID: "R-0002", ServedSpans: []pass.ServedSpan{}, Query: &pass.Query{Patterns: nil}, ResultCount: &zero, Matches: &nilMatches},
				{ID: "R-0003", ServedSpans: []pass.ServedSpan{span}, Query: &pass.Query{Patterns: []string{}, Scope: "s"}, ResultCount: &one, Matches: &emptyMatches},
			},
		}
		for name, in := range lists {
			if got := cloneReceipts(in); !reflect.DeepEqual(got, in) {
				g, _ := json.Marshal(got) // JSON tells null from [] and follows the pointers
				w, _ := json.Marshal(in)
				t.Errorf("cloneReceipts(%s) = %s, want %s", name, g, w)
			}
		}
		if got := newReceiptBook(nil, now).Added(); got != nil {
			t.Errorf("Added() of an empty book = %#v, want nil", got)
		}
	})
}
