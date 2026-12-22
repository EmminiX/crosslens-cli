package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Store is one pass's private directory under the run state: a pass writes only to its own, and
// the broker serves nothing from any of them.
type Store struct {
	root string
	dir  string
	seq  int
}

// OpenStore creates the store of one pass ("A", "B" or "critique") under root.
func OpenStore(root, pass string) (*Store, error) {
	switch pass {
	case "A", "B", "critique":
	default:
		return nil, fmt.Errorf("unknown pass %q", pass)
	}
	dir := filepath.Join(root, "pass-"+pass)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{root: root, dir: dir}, nil
}

func (s *Store) Dir() string  { return s.dir }
func (s *Store) Root() string { return s.root }

// logEntry is one broker decision. It holds paths and counts, never file text.
type logEntry struct {
	Seq        int      `json:"seq"`
	Tool       string   `json:"tool"`
	Path       string   `json:"path,omitempty"`
	Start      int      `json:"start,omitempty"`
	End        int      `json:"end,omitempty"`
	Patterns   int      `json:"patterns,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	Outcome    string   `json:"outcome"`
	Redactions int      `json:"redactions,omitempty"`
	Matches    int      `json:"matches,omitempty"`
	Receipts   []string `json:"receipts,omitempty"`
}

func (s *Store) log(e logEntry) error {
	s.seq++
	e.Seq = s.seq
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "broker.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}
