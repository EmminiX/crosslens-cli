package snapshot

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// Covers git.refuse: a missing tree is a state error, a deadline inside the
// same read is a time limit, a closed object batch is a state error, and a
// missing object on a live batch is not an error.
func TestUnreadableRefusals(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "x")
	r.commit()
	missing := strings.Repeat("0", 40)

	live, err := newGit(context.Background(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = live.list(missing, 8)
	wantCode(t, err, 4, "tree-unreadable")

	expired, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancel()
	slow, err := newGit(expired, r.dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = slow.list(missing, 8)
	wantCode(t, err, 6, "time-limit")

	b, err := live.batch()
	if err != nil {
		t.Fatal(err)
	}
	data, ok, err := b.get(missing)
	if err != nil || ok || len(data) != 0 {
		t.Fatalf("missing object: ok=%v len=%d err=%v", ok, len(data), err)
	}
	b.close()
	_, _, err = b.get(missing)
	wantCode(t, err, 4, "object-unreadable")
}

type faultyReader struct {
	data []byte
	err  error
}

func (f *faultyReader) Read(p []byte) (int, error) {
	if len(f.data) > 0 {
		n := copy(p, f.data)
		f.data = f.data[n:]
		return n, nil
	}
	return 0, f.err
}

func TestTreeReaderNonEOFErrorSurfaces(t *testing.T) {
	g := &git{ctx: context.Background()}
	readErr := errors.New("simulated non-eof read error")
	entryLine := []byte("100644 blob 0123456789abcdef0123456789abcdef01234567 10\ta.txt\x00")
	fr := &faultyReader{data: entryLine, err: readErr}

	killed := false
	kill := func() {
		killed = true
	}

	ents, err := g.readTreeEntries(fr, 8, kill)
	if ents != nil {
		t.Fatalf("expected nil entries on non-EOF error, got %v", ents)
	}
	wantCode(t, err, 4, "tree-unreadable")
	if !killed {
		t.Fatalf("expected kill to be called on non-EOF read error")
	}
}

func TestTreeReaderCleanEOF(t *testing.T) {
	g := &git{ctx: context.Background()}
	entryLine := []byte("100644 blob 0123456789abcdef0123456789abcdef01234567 10\ta.txt\x00")
	fr := &faultyReader{data: entryLine, err: io.EOF}

	killed := false
	kill := func() {
		killed = true
	}

	ents, err := g.readTreeEntries(fr, 8, kill)
	if err != nil {
		t.Fatalf("unexpected error on clean EOF: %v", err)
	}
	if len(ents) != 1 || ents[0].path != "a.txt" {
		t.Fatalf("unexpected entries: %v", ents)
	}
	if killed {
		t.Fatalf("kill should not be called on clean EOF")
	}
}
