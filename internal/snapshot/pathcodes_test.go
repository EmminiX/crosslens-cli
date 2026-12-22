package snapshot

// Every row goes to both the broker over a runSnapshot-shaped
// adapter and this package's Reader, and both must give the one code of the row.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/runner"
)

// tableSnap adapts a Reader the way cmd/crosslens runSnapshot does: the broker sees
// the selected paths and the manifest's exclusion reasons, and a path outside the
// inventory is refused before the reader is asked for anything.
type tableSnap struct {
	src     *Reader
	paths   []string
	reasons map[string]string
}

func newTableSnap(s *Snapshot) *tableSnap {
	t := &tableSnap{src: NewReader(context.Background(), s), reasons: map[string]string{}}
	for _, f := range s.Selected {
		t.paths = append(t.paths, f.Path)
	}
	slices.Sort(t.paths)
	for _, x := range s.Excluded {
		t.reasons[x.Path] = x.Reason
	}
	return t
}

func (t *tableSnap) Paths() []string { return slices.Clone(t.paths) }

func (t *tableSnap) Read(p string) ([]byte, error) {
	if _, ok := slices.BinarySearch(t.paths, p); !ok {
		return nil, runner.ErrNotInventory
	}
	return t.src.Read(p)
}

func (t *tableSnap) Excluded(p string) string {
	if IsSecretPath(p, nil) {
		return "secret-path"
	}
	return t.reasons[p]
}

func TestPathCodesMatchBrokerAndReader(t *testing.T) {
	r := newRepo(t)
	r.write(`\nope.txt`, "backslash name\n")
	r.write("a.txt", "alpha\n")
	r.commit()
	withSlash := r.capture(Options{})
	if err := os.Remove(filepath.Join(r.dir, `\nope.txt`)); err != nil {
		t.Fatal(err)
	}
	r.commit()
	withoutSlash := r.capture(Options{})

	st, err := runner.OpenStore(t.TempDir(), "A")
	if err != nil {
		t.Fatal(err)
	}
	bind := runner.Binding{Run: "r1", Snapshot: "sha256:snap", IssuedTo: "A"}
	passPath := filepath.Join(st.Root(), "pass-A", "broker.jsonl")

	rows := []struct {
		name string
		path string
		snap *Snapshot
		want int
	}{
		{"empty", "", withSlash, 3},
		{"backslash not in inventory", `\nope.txt`, withoutSlash, 3},
		{"backslash in inventory", `\nope.txt`, withSlash, 0},
		{"backslash secret name", `\.env`, withSlash, 9},
		{"absolute", "/etc/passwd", withSlash, 9},
		{"parent segment", dd + "/x", withSlash, 9},
		{"nul byte", "a\x00b", withSlash, 9},
		{"pass store path", passPath, withSlash, 9},
	}

	for _, row := range rows {
		rd := NewReader(context.Background(), row.snap)
		_, rerr := rd.Read(row.path)
		rc := 0
		if rerr != nil {
			e, ok := rerr.(*Error)
			if !ok {
				t.Fatalf("%s: reader error %v", row.name, rerr)
			}
			rc = e.Exit
		}

		b := runner.NewBroker(newTableSnap(row.snap), func(b []byte) ([]byte, int) { return b, 0 }, st, bind, nil)
		args, _ := json.Marshal(map[string]any{"path": row.path, "start_line": 1, "end_line": 1})
		_, berr := b.Call("read_span", args)
		bc := 0
		if berr != nil {
			bc = runner.Code(berr)
		}

		if rc != row.want || bc != row.want {
			t.Errorf("%s %q: reader %d broker %d, want %d", row.name, row.path, rc, bc, row.want)
		}
	}
}
