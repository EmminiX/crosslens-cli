package snapshot

// Every operating-system access of this package is in this file: the hardened git subprocess, and
// the root-confined read of the working tree that preview uses for information only. TestOnlyRootReader
// fails the build if any other file opens a file, lists a directory or starts a process.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// git is one hardened invocation context. The argument list and the replaced environment are the
// reader contract of docs/archive/spike-git-reader.md: no hook, filter, text conversion, replace ref or
// prompt can run, and only plumbing commands are issued.
type git struct {
	bin  string
	repo string
	ctx  context.Context
}

var hardArgs = []string{
	"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
	"-c", "core.attributesFile=" + os.DevNull, "-c", "core.pager=cat", "-c", "protocol.allow=never",
	"-c", "diff.external=", "-c", "gc.auto=0", "--no-replace-objects", "--no-optional-locks",
}

func hardEnv() []string {
	return []string{"PATH=/usr/bin:/bin", "HOME=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false", "LC_ALL=C"}
}

func newGit(ctx context.Context, repo string) (*git, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, fail(exitInput, "git-missing", "git was not found on PATH")
	}
	return &git{bin: bin, repo: repo, ctx: ctx}, nil
}

func (g *git) cmd(args ...string) *exec.Cmd {
	c := exec.CommandContext(g.ctx, g.bin, append(append([]string{}, hardArgs...), append([]string{"-C", g.repo}, args...)...)...)
	c.Env = hardEnv()
	return c
}

// out runs one command and returns its standard output.
func (g *git) out(args ...string) ([]byte, error) {
	c := g.cmd(args...)
	var o bytes.Buffer
	c.Stdout = &o
	if err := c.Run(); err != nil {
		return nil, g.wrap(err)
	}
	return o.Bytes(), nil
}

// wrap turns an expired context into the limit code and leaves any other failure as it is.
func (g *git) wrap(err error) error {
	if errors.Is(g.ctx.Err(), context.DeadlineExceeded) {
		return fail(exitLimit, "time-limit", "the time limit for this command was reached")
	}
	return err
}

// refuse returns a limit error as it is and turns any other failure into a state error.
func (g *git) refuse(err error, code, msg string) error {
	if e := new(Error); errors.As(g.wrap(err), &e) {
		return e
	}
	return fail(exitState, code, "%s", msg)
}

// Location is where a repository lives. Root and GitDir are the two directories a state directory
// or an output path must stay out of (plan section 2.4).
type Location struct {
	Root, GitDir string
	Bare         bool
}

// Locate finds the repository the operator named, from the path the operator gave and nothing the
// repository says about itself. It walks up from that path to the first directory that holds a
// .git directory (a work tree) or that looks like a bare repository, then asks Git and requires
// Git to agree: the same git directory, the same bare or not, and for a work tree the same top
// directory. A repository whose own configuration disagrees (core.worktree names another
// directory, core.bare lies) is refused with repository-redirected, because that configuration
// would otherwise choose which repository is captured and where the inside-target check looks.
//
// A .git that is a file (gitdir: elsewhere) or a link is refused with gitdir-file. Linked
// worktrees and submodules use such a file, and so can a hostile repository to make the object
// source another repository. Commit mode needs none of them: name the repository that holds the
// objects and pick the commit with --ref. Object alternates and a commondir are followed by Git
// and remain a stated limit (docs/archive/spike-git-reader.md).
//
// Inside the git directory the same rule holds: no entry anywhere below it may be a link (Git
// follows a link at any depth, in objects/pack or refs/heads for example, and it can point into
// another repository), objects and refs must be directories and HEAD and packed-refs files, there
// must be no commondir (git rev-parse --git-common-dir must be the git directory itself), and there must be no
// objects/info/alternates. A repository that borrows objects, from --reference or --shared clones
// for example, is refused with repository-redirected; git repack -a -d makes it standalone. These
// are the redirections this code detects; it does not claim to detect every way a repository can
// be built to confuse Git.
//
// A path that is not a repository, or one Git refuses (for example dubious ownership), is code 3.
func Locate(ctx context.Context, repo string) (Location, error) {
	notRepo := fail(exitInput, "not-a-repository", "not a git repository, or Git refused to open it (for example for ownership)")
	redirected := fail(exitInput, "repository-redirected", "Git does not agree with the path named: the repository's own configuration or a link redirects it")
	dir, err := filepath.Abs(repo)
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return Location{}, notRepo
	}
	if fi, err := os.Stat(dir); err != nil {
		return Location{}, notRepo
	} else if !fi.IsDir() {
		dir = filepath.Dir(dir)
	}
	var loc Location
	for {
		fi, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil && fi.IsDir() {
			loc = Location{Root: dir, GitDir: filepath.Join(dir, ".git")}
			break
		}
		if err == nil {
			return Location{}, fail(exitInput, "gitdir-file", "%s is a file or a link, so it can point at another repository; name the repository that holds the objects", filepath.Join(dir, ".git"))
		}
		if looksBare(dir) {
			loc = Location{Root: dir, GitDir: dir, Bare: true}
			break
		}
		if parent := filepath.Dir(dir); parent != dir {
			dir = parent
			continue
		}
		return Location{}, notRepo
	}
	if ok, err := gitDirIsPlain(ctx, loc.GitDir); err != nil {
		return Location{}, err
	} else if !ok {
		return Location{}, redirected
	}
	g, err := newGit(ctx, loc.Root)
	if err != nil {
		return Location{}, err
	}
	b, err := g.out("rev-parse", "--is-bare-repository", "--absolute-git-dir", "--git-common-dir")
	if err != nil {
		if e := new(Error); errors.As(err, &e) {
			return Location{}, e
		}
		return Location{}, notRepo
	}
	f := strings.Split(strings.TrimSpace(string(b)), "\n")
	common := ""
	if len(f) == 3 {
		common = f[2]
		if !filepath.IsAbs(common) {
			common = filepath.Join(loc.Root, common)
		}
	}
	if len(f) != 3 || (f[0] == "true") != loc.Bare || !sameDir(f[1], loc.GitDir) || !sameDir(common, loc.GitDir) {
		return Location{}, redirected
	}
	if !loc.Bare {
		top, err := g.out("rev-parse", "--show-toplevel")
		if err != nil || !sameDir(strings.TrimRight(string(top), "\n"), loc.Root) {
			return Location{}, redirected
		}
	}
	return loc, nil
}

// gitDirIsPlain reports whether the git directory holds no link anywhere below it, since Git
// follows a link at any depth (objects/pack, objects/<xx>, objects/info, refs/heads, a single ref
// file). It walks the whole directory with WalkDir, which does not follow links, looks at the type
// of each entry as the directory listing gives it (nothing is opened or read), and stops at the
// first link. objects, refs, HEAD and packed-refs must also be the right kind of entry, and there
// must be no alternates file. The walk checks the context every thousand entries, so the time
// limit holds on a very large git directory.
func gitDirIsPlain(ctx context.Context, gitDir string) (bool, error) {
	for name, dir := range map[string]bool{"objects": true, "refs": true, "HEAD": false, "packed-refs": false} {
		fi, err := os.Lstat(filepath.Join(gitDir, name))
		switch {
		case errors.Is(err, os.ErrNotExist) && name == "packed-refs":
		case err != nil || fi.IsDir() != dir:
			return false, nil
		}
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "objects", "info", "alternates")); !errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	errLink := errors.New("link")
	n := 0
	err := filepath.WalkDir(gitDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return errLink
		}
		if n++; n%1000 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	})
	switch {
	case errors.Is(err, errLink):
		return false, nil
	case errors.Is(err, context.DeadlineExceeded):
		return false, fail(exitLimit, "time-limit", "the time limit for this command was reached")
	}
	return err == nil, nil
}

func looksBare(dir string) bool {
	for _, n := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			return false
		}
	}
	return true
}

func sameDir(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

// resolve turns a ref into one commit id. The ref is passed after --end-of-options, so a ref can
// never be read as an option.
func (g *git) resolve(ref string) (string, error) {
	b, err := g.out("rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if e := new(Error); errors.As(err, &e) {
			return "", e
		}
		return "", fail(exitInput, "ref-unresolved", "the ref does not resolve to a commit")
	}
	return strings.TrimSpace(string(b)), nil
}

type entry struct {
	mode, typ, oid, path string
	size                 int64
}

// list reads the whole tree of a commit by object id, one NUL-delimited record at a time, and
// stops with code 6 when the tree has more than limit entries. Size is -1 for a submodule entry.
func (g *git) list(commit string, limit int) ([]entry, error) {
	c := g.cmd("ls-tree", "-r", "-z", "-l", "--full-tree", commit)
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, g.refuse(err, "tree-unreadable", "the tree of the commit cannot be read")
	}
	ents, err := g.readTreeEntries(out, limit, func() {
		c.Process.Kill()
		c.Wait()
	})
	if err != nil {
		return nil, err
	}
	if err := c.Wait(); err != nil {
		return nil, g.refuse(err, "tree-unreadable", "the tree of the commit cannot be read")
	}
	return ents, nil
}

// ponytail: extracted reader helper to allow testing non-EOF stream errors without fork-exec mocking
func (g *git) readTreeEntries(reader io.Reader, limit int, kill func()) ([]entry, error) {
	var ents []entry
	r := bufio.NewReader(reader)
	for {
		rec, rerr := r.ReadString(0)
		if rec = strings.TrimSuffix(rec, "\x00"); rec != "" {
			meta, p, ok := strings.Cut(rec, "\t")
			f := strings.Fields(meta)
			if !ok || len(f) != 4 {
				if kill != nil {
					kill()
				}
				return nil, fail(exitState, "tree-unreadable", "the tree listing is malformed")
			}
			if len(ents) >= limit {
				if kill != nil {
					kill()
				}
				return nil, fail(exitLimit, "tree-too-large", "the tree has more than %d entries", limit)
			}
			size, err := strconv.ParseInt(f[3], 10, 64)
			if err != nil {
				size = -1
			}
			ents = append(ents, entry{f[0], f[1], f[2], p, size})
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			if kill != nil {
				kill()
			}
			return nil, g.refuse(rerr, "tree-unreadable", "the tree of the commit cannot be read")
		}
	}
	return ents, nil
}

// batch is one cat-file --batch process. It is fed object ids only, never a path or a revision.
type batch struct {
	c  *exec.Cmd
	in io.WriteCloser
	r  *bufio.Reader
	g  *git
}

func (g *git) batch() (*batch, error) {
	c := g.cmd("cat-file", "--batch")
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	return &batch{c, in, bufio.NewReader(out), g}, nil
}

func (b *batch) close() {
	b.in.Close()
	b.c.Wait()
}

const unreadable = "an object cannot be read"

// get returns the content of one object, or ok=false when the object is missing.
func (b *batch) get(oid string) (data []byte, ok bool, err error) {
	if _, err = fmt.Fprintf(b.in, "%s\n", oid); err != nil {
		return nil, false, b.g.refuse(err, "object-unreadable", unreadable)
	}
	line, err := b.r.ReadString('\n')
	if err != nil {
		return nil, false, b.g.refuse(err, "object-unreadable", unreadable)
	}
	f := strings.Fields(line)
	if len(f) == 2 && f[1] == "missing" {
		return nil, false, nil
	}
	var n int64
	if len(f) == 3 {
		n, err = strconv.ParseInt(f[2], 10, 64)
	}
	if len(f) != 3 || err != nil || f[0] != oid || n < 0 {
		return nil, false, fail(exitState, "object-unreadable", "an object header is malformed")
	}
	data = make([]byte, n+1)
	if _, err = io.ReadFull(b.r, data); err != nil {
		return nil, false, b.g.refuse(err, "object-unreadable", unreadable)
	}
	return data[:n], true, nil
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// Reader serves the bytes of a snapshot. It is the only way later commands read the snapshot. A
// path is relative to the repository root; an absolute path or a .. segment is code 9, so is a
// request for a secret path, an alias of one, or a symlink. Every blob is checked against the
// digest in the manifest.
type Reader struct {
	snap *Snapshot
	ctx  context.Context
}

func NewReader(ctx context.Context, snap *Snapshot) *Reader { return &Reader{snap, ctx} }

// Read returns the bytes of one selected file.
func (r *Reader) Read(rel string) ([]byte, error) {
	if err := r.check(rel); err != nil {
		return nil, err
	}
	f, ok := r.snap.file(rel)
	if !ok {
		return nil, fail(exitInput, "not-in-inventory", "the path is not in the inventory")
	}
	g, err := newGit(r.ctx, r.snap.Repo)
	if err != nil {
		return nil, err
	}
	b, err := g.batch()
	if err != nil {
		return nil, fail(exitState, "object-unreadable", "the object reader did not start")
	}
	defer b.close()
	data, found, err := b.get(f.OID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fail(exitState, "object-unreadable", "a selected object can no longer be read")
	}
	if sum(data) != f.SHA256 {
		return nil, fail(exitState, "digest-mismatch", "the snapshot bytes no longer match the manifest")
	}
	return data, nil
}

// check applies the refusals that need no object read.
func (r *Reader) check(rel string) error {
	escape := fail(exitSafety, "path-escape", "the path is not a relative path inside the snapshot")
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "\x00") {
		return escape
	}
	for _, s := range strings.Split(rel, "/") {
		if s == ".." {
			return escape
		}
	}
	if IsSecretPath(rel, r.snap.SecretGlobs) {
		return fail(exitSafety, "secret-path-requested", "a secret path was requested")
	}
	for _, x := range r.snap.Excluded {
		if x.Path != rel {
			continue
		}
		switch x.Reason {
		case "secret-path", "secret-alias":
			return fail(exitSafety, "secret-path-requested", "a secret path or its alias was requested")
		case "symlink", "symlink-escape", "symlink-to-secret":
			return fail(exitSafety, "symlink-requested", "a symlink was requested")
		}
		return fail(exitInput, "not-selected", "the path is excluded: %s", x.Reason)
	}
	return nil
}

// Difference compares the live working tree with the snapshot, for information only. Nothing read
// here reaches a pass: it lists paths whose bytes differ, and the files are opened through os.Root,
// which refuses any path that leaves the repository root.
type Difference struct {
	Worktree bool   `json:"worktree"`
	Compared bool   `json:"compared"`
	RefNow   string `json:"ref_now"`
	// RefMoved is true when the ref now names another commit and also when it no longer resolves
	// (RefGone), so a deleted ref never reads as unchanged.
	RefMoved bool     `json:"ref_moved"`
	RefGone  bool     `json:"ref_gone"`
	Modified []string `json:"modified"`
	Missing  []string `json:"missing"`
}

func (r *Reader) Difference() Difference {
	// ponytail: boolean Compared flag, caller inspects false on open failure
	d := Difference{Worktree: r.snap.Worktree, Compared: r.snap.Worktree, Modified: []string{}, Missing: []string{}}
	d.RefMoved, d.RefGone = true, true
	if g, err := newGit(r.ctx, r.snap.Repo); err == nil {
		if now, err := g.resolve(r.snap.Ref); err == nil {
			d.RefNow, d.RefMoved, d.RefGone = now, now != r.snap.Commit, false
		}
	}
	if !r.snap.Worktree {
		return d
	}
	root, err := os.OpenRoot(r.snap.Repo)
	if err != nil {
		d.Compared = false
		return d
	}
	defer root.Close()
	for _, f := range r.snap.Selected {
		fi, err := root.Lstat(f.Path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			d.Missing = append(d.Missing, f.Path)
		case err != nil || !fi.Mode().IsRegular() || fi.Size() != f.Size || !sameBytes(root, f):
			d.Modified = append(d.Modified, f.Path)
		}
	}
	return d
}

func sameBytes(root *os.Root, f File) bool {
	h, err := root.Open(path.Clean(f.Path))
	if err != nil {
		return false
	}
	defer h.Close()
	data, err := io.ReadAll(io.LimitReader(h, f.Size+1))
	return err == nil && sum(data) == f.SHA256
}
