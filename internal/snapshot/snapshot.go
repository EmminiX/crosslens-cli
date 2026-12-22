package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits are set only by the operator (spec section 10). A file inside the target can change none.
type Limits struct {
	MaxFileBytes int64         `json:"max_file_bytes"`
	MaxFiles     int           `json:"max_files"`
	MaxBytes     int64         `json:"max_bytes"`
	MaxDepth     int           `json:"max_depth"`
	Timeout      time.Duration `json:"timeout_ns"`
}

// DefaultLimits are the values spec section 10 proposes.
func DefaultLimits() Limits {
	return Limits{MaxFileBytes: 1 << 20, MaxFiles: 5000, MaxBytes: 64 << 20, MaxDepth: 32, Timeout: 2 * time.Minute}
}

// Options are the operator's inputs to a capture.
type Options struct {
	Excludes    []string // --exclude globs
	SecretGlobs []string // additions to the built-in secret paths
	Limits      Limits
}

// File is one selected file. OID is the Git object id the bytes are read by.
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	OID    string `json:"oid"`
}

// Excluded is a file left out of the review, with the reason. Class is "operator" or "policy".
type Excluded struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Class  string `json:"class"`
	Size   int64  `json:"size"`
	Detail string `json:"detail,omitempty"`
}

// NotCaptured is a file inside the selected scope that capture could not take. It forces partial.
type NotCaptured struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Size   int64  `json:"size"`
}

// Snapshot is the pinned state. Repo is the repository root the objects are read from.
type Snapshot struct {
	Repo        string        `json:"repo"`
	GitDir      string        `json:"git_dir"`
	Worktree    bool          `json:"worktree"`
	Ref         string        `json:"ref"`
	Commit      string        `json:"commit"`
	Digest      string        `json:"snapshot"`
	Limits      Limits        `json:"limits"`
	Excludes    []string      `json:"exclude_globs"`
	SecretGlobs []string      `json:"secret_globs"`
	Selected    []File        `json:"inventory"`
	Excluded    []Excluded    `json:"excluded"`
	NotCaptured []NotCaptured `json:"not_captured"`
}

// Count is a number of files and their bytes.
type Count struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Scope is the four classes of spec section 7.6, as the denominators a report prints.
type Scope struct {
	Selected           Count `json:"selected"`
	ExcludedByOperator Count `json:"excluded_by_operator"`
	ExcludedByPolicy   Count `json:"excluded_by_policy"`
	NotCaptured        Count `json:"not_captured"`
}

func (s *Snapshot) Scope() Scope {
	var sc Scope
	for _, f := range s.Selected {
		sc.Selected.Files, sc.Selected.Bytes = sc.Selected.Files+1, sc.Selected.Bytes+f.Size
	}
	for _, x := range s.Excluded {
		c := &sc.ExcludedByPolicy
		if x.Class == "operator" {
			c = &sc.ExcludedByOperator
		}
		c.Files, c.Bytes = c.Files+1, c.Bytes+x.Size
	}
	for _, n := range s.NotCaptured {
		sc.NotCaptured.Files, sc.NotCaptured.Bytes = sc.NotCaptured.Files+1, sc.NotCaptured.Bytes+n.Size
	}
	return sc
}

func (s *Snapshot) file(p string) (File, bool) {
	i := sort.Search(len(s.Selected), func(i int) bool { return s.Selected[i].Path >= p })
	if i < len(s.Selected) && s.Selected[i].Path == p {
		return s.Selected[i], true
	}
	return File{}, false
}

// PolicyDigest identifies everything that decided what was selected: the built-in rules, the
// operator's globs and the limits.
func (o Options) PolicyDigest() string {
	b, _ := json.Marshal([]any{"fold/1", secretDirs, secretPairs, secretNames, secretSuffixes, o.Excludes, o.SecretGlobs, o.Limits})
	return "sha256:" + sum(b)
}

const maxLinkBytes = 4096

// maxTreeEntries bounds how many tree entries one capture will hold, whatever the inventory cap
// is, so a hostile repository with a huge tree cannot exhaust memory. A variable so a test can
// lower it.
var maxTreeEntries = 200000

// Capture reads the tree of the commit the ref resolves to and decides, for every entry, whether
// it is selected, excluded with a reason, or not captured. The working tree is never read.
func Capture(ctx context.Context, loc Location, ref string, o Options) (*Snapshot, error) {
	if o.Limits.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Limits.Timeout)
		defer cancel()
	}
	for _, g := range o.Excludes {
		if _, err := MatchGlob(g, ""); err != nil {
			return nil, fail(exitInput, "invalid-exclude", "the exclude glob %q is not valid", g)
		}
	}
	for _, g := range o.SecretGlobs {
		if _, err := MatchGlob(g, ""); err != nil {
			return nil, fail(exitInput, "invalid-secret-glob", "the secret-path glob %q (CROSSLENS_SECRET_GLOBS) is not valid, so it would protect nothing", g)
		}
	}
	g, err := newGit(ctx, loc.Root)
	if err != nil {
		return nil, err
	}
	commit, err := g.resolve(ref)
	if err != nil {
		return nil, err
	}
	ents, err := g.list(commit, max(maxTreeEntries, 20*o.Limits.MaxFiles))
	if err != nil {
		return nil, err
	}
	b, err := g.batch()
	if err != nil {
		return nil, fail(exitState, "object-unreadable", "the object reader did not start")
	}
	defer b.close()
	c := &capture{o: o, b: b, byPath: map[string]entry{}, links: map[string]string{}, secretSums: map[string]bool{}}
	for _, e := range ents {
		c.byPath[e.path] = e
	}
	s := &Snapshot{Repo: loc.Root, GitDir: loc.GitDir, Worktree: !loc.Bare, Ref: ref, Commit: commit, Limits: o.Limits,
		Excludes: nonNil(o.Excludes), SecretGlobs: nonNil(o.SecretGlobs),
		Selected: []File{}, Excluded: []Excluded{}, NotCaptured: []NotCaptured{}}
	// Secrets first, so a copy of one under an ordinary name is found whatever its path order.
	for _, e := range ents {
		if e.mode != "160000" && e.mode != "120000" && e.size <= o.Limits.MaxFileBytes && IsSecretPath(e.path, o.SecretGlobs) {
			if data, ok, err := b.get(e.oid); err != nil {
				return nil, err
			} else if ok && len(data) > 0 {
				// The hash of an empty file is shared by every empty file.
				c.secretSums[sum(data)] = true
			}
		}
	}
	var used int64
	full := false
	for _, e := range ents {
		d, err := c.decide(e, full)
		if err != nil {
			return nil, err
		}
		switch {
		case d.excl != nil:
			s.Excluded = append(s.Excluded, *d.excl)
		case d.not != nil:
			s.NotCaptured = append(s.NotCaptured, *d.not)
		default:
			if len(s.Selected)+1 > o.Limits.MaxFiles || used+d.file.Size > o.Limits.MaxBytes {
				full = true
				s.NotCaptured = append(s.NotCaptured, NotCaptured{e.path, "inventory-cap", e.size})
				continue
			}
			used += d.file.Size
			s.Selected = append(s.Selected, *d.file)
		}
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", commit)
	for _, f := range s.Selected {
		fmt.Fprintf(h, "%s\x00%s\n", f.Path, f.SHA256)
	}
	s.Digest = "sha256:" + hex.EncodeToString(h.Sum(nil))
	return s, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

type capture struct {
	o          Options
	b          *batch
	byPath     map[string]entry
	links      map[string]string // symlink path to its target text
	secretSums map[string]bool
}

type decision struct {
	file *File
	excl *Excluded
	not  *NotCaptured
}

func (c *capture) policy(e entry, reason, detail string) decision {
	size := max(e.size, 0)
	return decision{excl: &Excluded{Path: e.path, Reason: reason, Class: "policy", Size: size, Detail: detail}}
}

// decide applies the rules in a fixed order, so one file always gets one reason: unsafe name,
// submodule, secret name, symlink, operator glob, size, depth, a full inventory, then the content
// rules (secret alias, large-file pointer, binary).
func (c *capture) decide(e entry, full bool) (decision, error) {
	switch {
	case !safeName(e.path):
		return c.policy(e, "unsafe-path", ""), nil
	case e.mode == "160000":
		return c.policy(e, "submodule", e.oid), nil
	case IsSecretPath(e.path, c.o.SecretGlobs):
		return c.policy(e, "secret-path", ""), nil
	case e.mode == "120000":
		r, err := c.symlink(e)
		return c.policy(e, r, ""), err
	}
	for _, g := range c.o.Excludes {
		if m, _ := MatchGlob(g, e.path); m {
			return decision{excl: &Excluded{Path: e.path, Reason: "operator-exclude", Class: "operator", Size: e.size, Detail: g}}, nil
		}
	}
	switch {
	case e.size > c.o.Limits.MaxFileBytes:
		return c.policy(e, "oversize", ""), nil
	case strings.Count(e.path, "/") > c.o.Limits.MaxDepth:
		return decision{not: &NotCaptured{e.path, "depth-cap", e.size}}, nil
	case full:
		return decision{not: &NotCaptured{e.path, "inventory-cap", e.size}}, nil
	}
	data, ok, err := c.b.get(e.oid)
	if err != nil {
		return decision{}, err
	}
	switch {
	case !ok:
		return decision{not: &NotCaptured{e.path, "unreadable", e.size}}, nil
	case c.secretSums[sum(data)]:
		return c.policy(e, "secret-alias", ""), nil
	case isLFSPointer(data):
		return c.policy(e, "lfs-pointer", ""), nil
	case bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0:
		return c.policy(e, "binary", ""), nil
	}
	return decision{file: &File{Path: e.path, Size: e.size, SHA256: sum(data), OID: e.oid}}, nil
}

// safeName refuses a name that is not valid UTF-8 or has an empty, . or .. segment. Git cannot
// normally store one, but a crafted object can, and no output can carry it without changing it.
func safeName(p string) bool {
	if !utf8.ValidString(p) {
		return false
	}
	for _, s := range strings.Split(p, "/") {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	return true
}

func isLFSPointer(b []byte) bool {
	return len(b) < 1024 && bytes.HasPrefix(b, []byte("version https://git-lfs.github.com/spec/v1\n")) && bytes.Contains(b, []byte("\noid sha256:"))
}

// symlink classifies a symlink without following it outside the tree: its target is resolved
// lexically inside the committed tree, through other symlinks, up to eight levels.
func (c *capture) symlink(e entry) (string, error) {
	cur := e
	for range 8 {
		t, err := c.target(cur)
		if err != nil {
			return "", err
		}
		if t == "" {
			return "symlink", nil
		}
		if strings.HasPrefix(t, "/") {
			return "symlink-escape", nil
		}
		r := path.Join(path.Dir(cur.path), t)
		if first, _, _ := strings.Cut(r, "/"); first == ".." {
			return "symlink-escape", nil
		}
		if IsSecretPath(r, c.o.SecretGlobs) {
			return "symlink-to-secret", nil
		}
		next, ok := c.byPath[r]
		if !ok || next.mode != "120000" {
			return "symlink", nil
		}
		cur = next
	}
	return "symlink", nil
}

func (c *capture) target(e entry) (string, error) {
	if t, ok := c.links[e.path]; ok {
		return t, nil
	}
	if e.size > maxLinkBytes {
		return "", nil
	}
	data, _, err := c.b.get(e.oid)
	if err != nil {
		return "", err
	}
	c.links[e.path] = string(data)
	return string(data), nil
}
