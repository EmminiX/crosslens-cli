package runner

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/redact"
)

// up is the parent-directory segment, spelled once so no source line carries a climbing path.
const up = ".."

func newBroker(t *testing.T, redact Redactor) (*Broker, string) {
	t.Helper()
	root := t.TempDir()
	st, err := OpenStore(root, "A")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(root, "B"); err != nil {
		t.Fatal(err)
	}
	return NewBroker(newSnap(), redact, st, Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("a", 64), IssuedTo: "A"}, nil), root
}

func read(b *Broker, path string, start, end int) (string, error) {
	args, _ := json.Marshal(map[string]any{"path": path, "start_line": start, "end_line": end})
	return b.Call("read_span", args)
}

func search(b *Broker, scope string, patterns ...string) (string, error) {
	args, _ := json.Marshal(map[string]any{"patterns": patterns, "scope": scope})
	return b.Call("search", args)
}

func logText(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "broker.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBroker(t *testing.T) {
	t.Run("refuse_outside_snapshot", func(t *testing.T) {
		b, root := newBroker(t, noRedact)
		cases := []struct {
			path string
			want *Error
		}{
			{"/etc/passwd", ErrEscape},
			{up + "/outside.txt", ErrEscape},
			{"src/" + up + "/" + up + "/outside.txt", ErrEscape},
			{"src/a.txt/" + up + "/" + up + "/x", ErrEscape},
			{"src/missing.txt", ErrNotInventory},
			{"", ErrNotInventory},
		}
		for _, c := range cases {
			out, err := read(b, c.path, 1, 2)
			if !errors.Is(err, c.want) {
				t.Errorf("read %q: want %v, got %v", c.path, c.want, err)
			}
			if out != "" {
				t.Errorf("read %q served bytes: %q", c.path, out)
			}
		}
		if _, err := search(b, up+"/up", "abc", "def"); !errors.Is(err, ErrEscape) {
			t.Errorf("search scope escape: got %v", err)
		}
		if got := b.Observed(); len(got) != 0 {
			t.Errorf("observed after refusals: %v", got)
		}
		if !strings.Contains(logText(t, filepath.Join(root, "pass-A")), `"outcome":"path-escapes-root"`) {
			t.Error("refusal not in the broker log")
		}
	})

	t.Run("refuse_peer_store", func(t *testing.T) {
		b, root := newBroker(t, noRedact)
		peer := filepath.Join(root, "pass-B", "broker.jsonl")
		own := filepath.Join(root, "pass-A", "broker.jsonl")
		for _, p := range []string{peer, own, filepath.Join(root, "pass-B", up, "pass-B", "x"), root} {
			if out, err := read(b, p, 1, 1); !errors.Is(err, ErrPeerStore) || out != "" {
				t.Errorf("read %q: want peer-store refusal, got %q %v", p, out, err)
			}
		}
		if _, err := os.Stat(filepath.Join(root, "pass-B", "broker.jsonl")); err == nil {
			t.Error("the broker touched the peer store")
		}
		if !strings.Contains(logText(t, filepath.Join(root, "pass-A")), `"outcome":"pass-store-refused"`) {
			t.Error("refusal not in the broker log")
		}
		if Code(ErrPeerStore) != 9 {
			t.Error("peer store refusal is not code 9")
		}
	})

	t.Run("refuse_secret_alias", func(t *testing.T) {
		b, root := newBroker(t, noRedact)
		for path, want := range map[string]*Error{
			".env": ErrSecret, "config/copy.txt": ErrSecret, "alias": ErrSecret, "plain-link": ErrSymlink,
		} {
			if out, err := read(b, path, 1, 1); !errors.Is(err, want) || out != "" {
				t.Errorf("read %q: want %v, got %q %v", path, want, out, err)
			}
			if Code(want) != 9 {
				t.Errorf("%v is not code 9", want)
			}
		}
		if _, err := read(b, "big.bin", 1, 1); !errors.Is(err, ErrNotInventory) {
			t.Errorf("binary: got %v", err)
		}
		l := logText(t, filepath.Join(root, "pass-A"))
		if !strings.Contains(l, `"outcome":"secret-path-refused"`) || !strings.Contains(l, `"outcome":"symlink-refused"`) {
			t.Error("refusals missing from the log")
		}
	})

	t.Run("reject_invented_receipt", func(t *testing.T) {
		root := t.TempDir()
		st, _ := OpenStore(root, "critique")
		rs := &fakeReceipts{}
		bind := Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("a", 64), IssuedTo: "critique"}
		b := NewBroker(newSnap(), noRedact, st, bind, rs)
		args, _ := json.Marshal(map[string]any{"path": "src/a.txt", "start_line": 1, "end_line": 3, "finding": "A-0001"})
		if _, err := b.Call("read_span", args); err != nil {
			t.Fatal(err)
		}
		if err := b.ValidateReceipts("A-0001", []string{"R-0001"}); err != nil {
			t.Fatalf("real receipt rejected: %v", err)
		}
		if err := b.ValidateReceipts("A-0001", []string{"R-9999"}); !errors.Is(err, ErrReceiptUnbound) {
			t.Errorf("invented id: got %v", err)
		}
		if err := b.ValidateReceipts("A-0002", []string{"R-0001"}); !errors.Is(err, ErrReceiptUnbound) {
			t.Errorf("another finding's receipt: got %v", err)
		}
		other := NewBroker(newSnap(), noRedact, st, Binding{Run: "r2", Snapshot: bind.Snapshot, IssuedTo: "critique"}, rs)
		if err := other.ValidateReceipts("A-0001", []string{"R-0001"}); !errors.Is(err, ErrReceiptUnbound) {
			t.Errorf("another run's receipt: got %v", err)
		}
		if err := b.ValidateReceipts("A-0001", nil); !errors.Is(err, ErrReceiptUnbound) {
			t.Errorf("no receipts at all: got %v", err)
		}
		// Each binding field on its own: everything else matches, so only this guard can refuse.
		otherSnap := NewBroker(newSnap(), noRedact, st, Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("b", 64), IssuedTo: "critique"}, rs)
		if err := otherSnap.ValidateReceipts("A-0001", []string{"R-0001"}); !errors.Is(err, ErrReceiptUnbound) {
			t.Errorf("a receipt carrying another snapshot digest: got %v", err)
		}
		otherWho := NewBroker(newSnap(), noRedact, st, Binding{Run: "r1", Snapshot: bind.Snapshot, IssuedTo: "A"}, rs)
		if err := otherWho.ValidateReceipts("A-0001", []string{"R-0001"}); !errors.Is(err, ErrReceiptUnbound) {
			t.Errorf("a receipt issued to another reviewer: got %v", err)
		}
		// A store that answers "not found" is believed, whatever it hands back with the answer,
		// and a store that returns another receipt than the one asked for is not.
		good := rs.m["R-0001"]
		for name, store := range map[string]ReceiptStore{
			"not found":   stubStore{r: good, ok: false},
			"another id":  stubStore{r: Receipt{ID: "R-0002", Run: good.Run, Snapshot: good.Snapshot, IssuedTo: good.IssuedTo, Finding: good.Finding}, ok: true},
			"unreachable": nil,
		} {
			if err := NewBroker(newSnap(), noRedact, st, bind, store).ValidateReceipts("A-0001", []string{"R-0001"}); !errors.Is(err, ErrReceiptUnbound) {
				t.Errorf("store that says %s: got %v", name, err)
			}
		}
	})

	t.Run("unserved_is_not_served", func(t *testing.T) {
		b, _ := newBroker(t, noRedact)
		if _, err := read(b, "src/a.txt", 1, 2); err != nil { // 2 of 5 lines
			t.Fatal(err)
		}
		if _, err := read(b, "src/b.txt", 1, 400); err != nil { // whole file, end clamped
			t.Fatal(err)
		}
		if _, err := search(b, "inventory", "alpha", "limiter"); err != nil { // a search serves no bytes
			t.Fatal(err)
		}
		declared := []string{"src/a.txt", "src/b.txt", "src/c.txt", "src/empty.txt"}
		got := b.NotServed(declared)
		if strings.Join(got, ",") != "src/a.txt,src/c.txt,src/empty.txt" {
			t.Fatalf("not served: %v", got)
		}
		if _, err := read(b, "src/a.txt", 3, 5); err != nil {
			t.Fatal(err)
		}
		if _, err := read(b, "src/empty.txt", 1, 1); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(b.NotServed(declared), ","); got != "src/c.txt" {
			t.Fatalf("after the rest was read: %v", got)
		}
		if got := strings.Join(b.Observed(), ","); got != "src/a.txt,src/b.txt,src/empty.txt" {
			t.Fatalf("observed: %v", got)
		}
	})

	t.Run("redacts_what_it_serves", func(t *testing.T) {
		b, root := newBroker(t, maskTokens)
		out, err := read(b, "docs/note.txt", 1, 2)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "ABCDEF123456") || !strings.Contains(out, "[redacted:token]") {
			t.Errorf("served text: %q", out)
		}
		if strings.Contains(logText(t, filepath.Join(root, "pass-A")), "ABCDEF") {
			t.Error("log holds secret text")
		}
		lossy := func(b []byte) ([]byte, int) { return []byte(strings.ReplaceAll(string(b), "\n", " ")), 1 }
		b2, _ := newBroker(t, lossy)
		if out, err := read(b2, "src/a.txt", 1, 2); !errors.Is(err, ErrServeRedact) || out != "" {
			t.Errorf("line-changing redactor: %q %v", out, err)
		}
	})

	t.Run("search_is_not_a_redaction_oracle", func(t *testing.T) {
		b, _ := newBroker(t, maskTokens)
		out, err := search(b, "docs/", "ABCDEF123", "second")
		if err != nil || !strings.Contains(out, `"result_count":1`) || strings.Contains(out, `"line":1`) {
			t.Errorf("a search matched inside a redacted token: %q %v", out, err)
		}
		for _, p := range []string{"TOKEN-ABCDEF123456", "TOKEN-"} { // a secret-shaped pattern is never executed or stored
			if _, err := search(b, "inventory", p, "other"); !errors.Is(err, ErrBadArguments) {
				t.Errorf("pattern %q: got %v", p, err)
			}
		}
		lossy := func(b []byte) ([]byte, int) { return []byte(strings.ReplaceAll(string(b), "\n", " ")), 0 }
		b2, _ := newBroker(t, lossy)
		if _, err := search(b2, "inventory", "alpha", "limiter"); !errors.Is(err, ErrServeRedact) {
			t.Errorf("line-changing redactor in search: %v", err)
		}
	})

	t.Run("unreadable_file_fails_the_search", func(t *testing.T) {
		b, _ := newBroker(t, noRedact)
		b.snap.(*fakeSnap).broken = map[string]bool{"src/b.txt": true}
		if out, err := search(b, "inventory", "alpha", "limiter"); !errors.Is(err, ErrSnapshotRead) || out != "" || Code(err) != 4 {
			t.Errorf("a search over an unreadable file must fail, not report a short result: %q %v", out, err)
		}
		if _, err := read(b, "src/b.txt", 1, 1); !errors.Is(err, ErrSnapshotRead) {
			t.Errorf("read: %v", err)
		}
	})

	t.Run("empty_file_receipt_is_schema_valid", func(t *testing.T) {
		root := t.TempDir()
		st, _ := OpenStore(root, "critique")
		rs := &fakeReceipts{}
		b := NewBroker(newSnap(), noRedact, st, Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("a", 64), IssuedTo: "critique"}, rs)
		args, _ := json.Marshal(map[string]any{"path": "src/empty.txt", "start_line": 1, "end_line": 1, "finding": "A-0001"})
		if _, err := b.Call("read_span", args); err != nil {
			t.Fatal(err)
		}
		spans := rs.m["R-0001"].Spans
		if len(spans) != 1 {
			t.Fatalf("receipt spans: %v", spans)
		}
		sp := spans[0]
		if sp.StartLine < 1 || sp.EndLine < 1 || sp.SHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
			t.Errorf("span of an empty file: %+v", sp)
		}
	})

	t.Run("bounds_and_unknown_tools", func(t *testing.T) {
		b, _ := newBroker(t, noRedact)
		for _, c := range [][2]int{{0, 1}, {3, 2}, {1, 401}, {9, 9}} {
			if _, err := read(b, "src/a.txt", c[0], c[1]); !errors.Is(err, ErrBadArguments) {
				t.Errorf("span %v: got %v", c, err)
			}
		}
		for _, name := range []string{"shell", "bash", "fetch", "write_file"} {
			if _, err := b.Call(name, json.RawMessage(`{}`)); !errors.Is(err, ErrUnknownTool) {
				t.Errorf("tool %s: got %v", name, err)
			}
		}
		if _, err := b.Call("read_span", json.RawMessage(`{"path":"src/a.txt","start_line":1,"end_line":1,"extra":1}`)); !errors.Is(err, ErrBadArguments) {
			t.Errorf("unknown argument: got %v", err)
		}
		for _, p := range [][]string{{"ab", "cdef"}, {}, {"abc", "abc", "abc", "abc", "abc", "abc", "abc", "abc", "abc"}, {"line 1\nalpha"}} {
			if out, err := search(b, "inventory", p...); !errors.Is(err, ErrBadArguments) || out != "" {
				t.Errorf("patterns %v: %q %v", p, out, err)
			}
		}
		for _, scope := range []string{"src/c.txt", "src", "src/"} {
			out, err := search(b, scope, "limiter", "throttle")
			if err != nil || !strings.Contains(out, `"result_count":1`) || !strings.Contains(out, `"line":4`) {
				t.Errorf("search scope %q: %q %v", scope, out, err)
			}
		}
		// The scope lands in the receipt, so it is bounded like the CLI path (1024 bytes).
		if _, err := search(b, "src/"+strings.Repeat("d", 1020), "limiter", "throttle"); err != nil { // 1024 bytes
			t.Errorf("a 1024 byte scope: %v", err)
		}
		if _, err := search(b, "src/"+strings.Repeat("d", 1021), "limiter", "throttle"); !errors.Is(err, ErrBadArguments) { // 1025 bytes
			t.Errorf("a 1025 byte scope was not refused: %v", err)
		}
		// A scope is a whole path or a directory, never half a name: "src/c" is not "src/c.txt".
		out, err := search(b, "src/c", "limiter", "throttle")
		if err != nil || !strings.Contains(out, `"result_count":0`) {
			t.Errorf("search scope src/c reached src/c.txt: %q %v", out, err)
		}
	})

	t.Run("long_path_counts_as_served", func(t *testing.T) {
		b, root := newBroker(t, noRedact)
		long := "src/" + strings.Repeat("d", 210) + ".txt"
		b.snap.(*fakeSnap).files[long] = "one\ntwo\n"
		if _, err := read(b, long, 1, 2); err != nil {
			t.Fatal(err)
		}
		if got := b.Observed(); len(got) != 1 || got[0] != long {
			t.Fatalf("observed: %v", got)
		}
		if got := b.NotServed([]string{long}); len(got) != 0 {
			t.Fatalf("not served: %v", got)
		}
		var e logEntry
		if err := json.Unmarshal([]byte(logText(t, filepath.Join(root, "pass-A"))), &e); err != nil {
			t.Fatal(err)
		}
		if e.Path != long[:200] {
			t.Fatalf("log path is %d bytes: %q", len(e.Path), e.Path)
		}
	})
}

// A pattern that is not itself secret-shaped can still share a run with a learned secret.
// The redactor leaves it unchanged; the search must still refuse it, as the CLI path does.
func TestSearchRefusesPatternOverlappingLearnedSecret(t *testing.T) {
	const pw = "learnedsecretvalue"
	sc := &redact.Scrubber{}
	sc.Learn("https://user:" + pw + "@example.test/db")
	guess := pw[:8]
	if !sc.OverlapsSecret(guess) {
		t.Fatal("fixture: guess does not overlap the learned secret")
	}
	red := func(b []byte) ([]byte, int) {
		out, n := sc.String(string(b))
		return []byte(out), n
	}
	if _, n := red([]byte(guess)); n != 0 {
		t.Fatal("fixture: redactor flagged the guess, so this does not prove the overlap guard")
	}
	snap := newSnap()
	snap.files["src/a.txt"] = guess + "\n"
	root := t.TempDir()
	st, err := OpenStore(root, "A")
	if err != nil {
		t.Fatal(err)
	}
	b := NewBroker(snap, red, st, Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("a", 64), IssuedTo: "A"}, nil).WithOverlaps(sc.OverlapsSecret)
	out, err := search(b, "inventory", guess)
	if !errors.Is(err, ErrBadArguments) || out != "" {
		t.Fatalf("overlap pattern was searched: %q %v", out, err)
	}
	if strings.Contains(logText(t, filepath.Join(root, "pass-A")), guess) {
		t.Fatal("broker log kept the pattern")
	}
}
