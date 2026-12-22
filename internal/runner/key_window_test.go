package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	keyBegin = "-----BEGIN " + "PRIVATE KEY-----"
	keyEnd   = "-----END " + "PRIVATE KEY-----"
)

// keySpans finds each fake private key, BEGIN line to END line, in the whole text.
func keySpans(b []byte) [][2]int {
	var out [][2]int
	s := string(b)
	for off := 0; ; {
		i := strings.Index(s[off:], keyBegin)
		if i < 0 {
			return out
		}
		j := strings.Index(s[off+i:], keyEnd)
		if j < 0 {
			return out
		}
		out = append(out, [2]int{off + i, off + i + j + len(keyEnd)})
		off += i + j + len(keyEnd)
	}
}

// maskKeys is a Redactor that, like the real one, sees a key only when BEGIN and END are both in
// the text it is given, and keeps every newline of the key.
func maskKeys(b []byte) ([]byte, int) {
	var out strings.Builder
	last, spans := 0, keySpans(b)
	for _, r := range spans {
		out.Write(b[last:r[0]])
		out.WriteString("[redacted:key]" + strings.Repeat("\n", strings.Count(string(b[r[0]:r[1]]), "\n")))
		last = r[1]
	}
	out.Write(b[last:])
	return []byte(out.String()), len(spans)
}

// TestBrokerWindowInsideAKey reads interior, boundary and public windows of a key, with LF and
// CRLF line ends, and checks the body is never served, the digest is of the raw window and the
// receipt counts the key once for every window that overlaps it.
func TestBrokerWindowInsideAKey(t *testing.T) {
	file := func(eol, tail string) string {
		return strings.Join([]string{"before", keyBegin, "bodyAAAAAAAA", "bodyBBBBBBBB", keyEnd}, eol) + tail
	}
	b, _ := newBroker(t, maskKeys)
	b.WithSpans(keySpans)
	b.snap.(*fakeSnap).files["k/lf.txt"] = file("\n", "\nafter\n")
	b.snap.(*fakeSnap).files["k/crlf.txt"] = file("\r\n", "\r\nafter\r\n")
	for _, c := range []struct {
		path       string
		start, end int
		want       int // regions the window overlaps
	}{
		{"k/lf.txt", 1, 1, 0}, {"k/lf.txt", 2, 2, 1}, {"k/lf.txt", 3, 3, 1}, {"k/lf.txt", 3, 4, 1}, {"k/lf.txt", 4, 4, 1},
		{"k/lf.txt", 5, 5, 1}, {"k/lf.txt", 1, 5, 1}, {"k/lf.txt", 6, 6, 0}, {"k/lf.txt", 4, 9, 1},
		{"k/crlf.txt", 3, 3, 1}, {"k/crlf.txt", 4, 4, 1}, {"k/crlf.txt", 4, 6, 1}, {"k/crlf.txt", 6, 6, 0},
	} {
		out, err := read(b, c.path, c.start, c.end)
		if err != nil || strings.Contains(out, "body") {
			t.Errorf("%s %d-%d: served %q, %v", c.path, c.start, c.end, out, err)
		}
		if c.want == 0 && strings.Contains(out, "[redacted") {
			t.Errorf("%s %d-%d: public lines were marked: %q", c.path, c.start, c.end, out)
		}
	}
	if out, err := read(b, "k/lf.txt", 6, 6); err != nil || !strings.Contains(out, "6\tafter") {
		t.Errorf("the public line after the key: %q %v", out, err)
	}

	rs := &fakeReceipts{}
	st, _ := OpenStore(t.TempDir(), "critique")
	cb := NewBroker(b.snap, maskKeys, st, Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("a", 64), IssuedTo: "critique"}, rs).WithSpans(keySpans)
	for _, c := range []struct {
		start, end, want int
	}{{3, 3, 1}, {4, 5, 1}, {1, 1, 0}, {6, 6, 0}, {1, 6, 1}} {
		args := fmt.Sprintf(`{"path":"k/lf.txt","start_line":%d,"end_line":%d,"finding":"A-0001"}`, c.start, c.end)
		if _, err := cb.Call("read_span", []byte(args)); err != nil {
			t.Fatal(err)
		}
		got := rs.m[fmt.Sprintf("R-%04d", len(rs.m))].Spans[0]
		raw := strings.Join(strings.SplitAfter(b.snap.(*fakeSnap).files["k/lf.txt"], "\n")[c.start-1:c.end], "")
		sum := sha256.Sum256([]byte(raw))
		if got.Redactions != c.want || got.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("window %d-%d: %d regions and digest %.8s, want %d and the raw window's %.8x", c.start, c.end, got.Redactions, got.SHA256, c.want, sum[:])
		}
	}
}

// TestBrokerFailsClosedOnALineMismatch: a key that ends the file with no final newline leaves the
// redacted file one line short, so line n of it is no longer line n of the file. It is refused.
func TestBrokerFailsClosedOnALineMismatch(t *testing.T) {
	b, _ := newBroker(t, maskKeys)
	b.snap.(*fakeSnap).files["k/eof.txt"] = "before\n" + keyBegin + "\nbodyAAAAAAAA\n" + keyEnd
	for _, w := range [][2]int{{1, 1}, {2, 2}, {3, 3}, {4, 4}, {1, 4}} {
		if out, err := read(b, "k/eof.txt", w[0], w[1]); !errors.Is(err, ErrServeRedact) || out != "" {
			t.Errorf("window %d-%d: served %q, %v, want %v", w[0], w[1], out, err, ErrServeRedact)
		}
	}
}
