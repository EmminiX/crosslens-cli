package run

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// State is plain files in one directory per run, changed only by revisions (plan section 2.4):
// lock, write aside, commit one line to events.log, publish by rename. Recovery runs at the start
// of every command, under the lock.

// LockWait is how long a command waits for the run's lock before it exits 4.
var LockWait = 10 * time.Second

// crashHook is called after each persistence step. A test replaces it to kill the process there.
var crashHook = func(step string) {}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// NewID returns a fresh run id.
func NewID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "run-" + hex.EncodeToString(b)
}

// Run is one run's state directory.
type Run struct {
	ID, Dir string
}

type committed struct {
	Name   string `json:"name"`
	Tmp    string `json:"tmp"`
	SHA256 string `json:"sha256"`
}

type revision struct {
	Rev     int         `json:"rev"`
	Command string      `json:"command"`
	Files   []committed `json:"files"`
}

func notFound(id string) error {
	return fail(exitState, "run-not-found", "no run %q in the state directory", id)
}

// Open finds an existing run. An id that is not a plain name is not found, so it cannot leave the
// state directory.
func Open(stateDir, id string) (*Run, error) {
	if !idPattern.MatchString(id) {
		return nil, notFound(id)
	}
	dir := filepath.Join(stateDir, "runs", id)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return nil, notFound(id)
	}
	return &Run{id, dir}, nil
}

// Create makes a new run whose first revision holds files. A run that never committed is removed.
func Create(stateDir, id string, files map[string][]byte) (*Run, error) {
	if !idPattern.MatchString(id) {
		return nil, fail(exitInput, "bad-run-id", "%q is not a run id", id)
	}
	if err := os.MkdirAll(filepath.Join(stateDir, "runs"), 0o700); err != nil {
		return nil, fail(exitInput, "state-not-writable", "cannot create the state directory: %v", err)
	}
	dir := filepath.Join(stateDir, "runs", id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fail(exitState, "run-exists", "cannot create the run directory: %v", err)
	}
	r := &Run{id, dir}
	err := r.do("prepare", func(tx *Tx) error {
		for n, b := range files {
			if err := tx.Write(n, b); err != nil {
				return err
			}
		}
		return nil
	}, true, true)
	if err != nil {
		if b, _ := os.ReadFile(filepath.Join(dir, "events.log")); len(b) == 0 {
			os.RemoveAll(dir)
		}
		return nil, err
	}
	return r, nil
}

// Update runs fn under the run's lock and commits what it wrote as one revision. A function that
// writes nothing, or returns an error, leaves no revision.
func (r *Run) Update(command string, fn func(*Tx) error) error { return r.do(command, fn, true, false) }

// View runs fn under the lock, after recovery, without changing anything.
func (r *Run) View(fn func(*Tx) error) error { return r.do("view", fn, false, false) }

// Tx is the committed state of a run as one command sees it, and the writes it makes.
type Tx struct {
	r      *Run
	cur    map[string]string
	rev    int
	writes map[string][]byte
}

// Revision is the number of the last committed revision.
func (t *Tx) Revision() int { return t.rev }

// Read returns a committed file. A file whose digest does not match its commit line is not trusted.
func (t *Tx) Read(name string) ([]byte, error) {
	want, ok := t.cur[name]
	if !ok {
		return nil, fail(exitState, "state-missing", "the run has no %s", name)
	}
	b, err := os.ReadFile(filepath.Join(t.r.Dir, filepath.FromSlash(name)))
	if err != nil || hexSum(b) != want {
		return nil, fail(exitState, "state-corrupt", "%s does not match its commit line", name)
	}
	return b, nil
}

// Write queues a file for the revision. The name is relative and stays inside the run directory.
func (t *Tx) Write(name string, data []byte) error {
	if !validName(name) {
		return fail(exitState, "state-name", "%q is not a state file name", name)
	}
	t.writes[name] = data
	return nil
}

// runnerDir is the runner's own area of the run directory: its budget ledger and pass stores. It is
// not state the store commits, so recovery leaves it alone (a deleted ledger would reset the
// budget, spec 10.3) and no revision can name a file in it.
const runnerDir = "runner"

// validName is a relative path inside the run directory that is not one of the files the store
// keeps for itself. Writes and recovery both apply it, so a forged log cannot name anything else.
func validName(name string) bool {
	return fs.ValidPath(name) && name != "." && name != "lock" && name != "lock.held" && name != "events.log" &&
		name != runnerDir && !strings.HasPrefix(name, runnerDir+"/")
}

func hexSum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (r *Run) do(command string, fn func(*Tx) error, write, create bool) error {
	release, err := acquire(filepath.Join(r.Dir, "lock"), command, LockWait)
	if err != nil {
		return err
	}
	defer release()
	revs, err := recoverState(r.Dir)
	if err != nil {
		return err
	}
	crashHook("lock")
	if len(revs) == 0 && !create {
		return notFound(r.ID)
	}
	tx := &Tx{r: r, cur: map[string]string{}, rev: len(revs), writes: map[string][]byte{}}
	for _, rv := range revs {
		for _, f := range rv.Files {
			tx.cur[f.Name] = f.SHA256
		}
	}
	if err := fn(tx); err != nil || !write || len(tx.writes) == 0 {
		return err
	}
	return r.persist(command, tx)
}

func (r *Run) persist(command string, tx *Tx) error {
	rev := revision{Rev: tx.rev + 1, Command: command}
	names := make([]string, 0, len(tx.writes))
	for n := range tx.writes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		tmp := n + ".tmp-" + strconv.Itoa(rev.Rev) + "-" + hexSum([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)))[:8]
		path := filepath.Join(r.Dir, filepath.FromSlash(tmp))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fail(exitState, "state-not-writable", "%v", err)
		}
		if err := writeSynced(path, tx.writes[n], os.O_WRONLY|os.O_CREATE|os.O_EXCL); err != nil {
			return fail(exitState, "state-not-writable", "%v", err)
		}
		rev.Files = append(rev.Files, committed{n, tmp, hexSum(tx.writes[n])})
	}
	crashHook("write_aside")
	line, _ := json.Marshal(rev)
	if err := writeSynced(filepath.Join(r.Dir, "events.log"), append(line, '\n'), os.O_WRONLY|os.O_CREATE|os.O_APPEND); err != nil {
		return fail(exitState, "state-not-writable", "%v", err)
	}
	syncDir(r.Dir)
	crashHook("commit")
	err := publish(r.Dir, rev.Files)
	if rev.Rev > 1 {
		// Later revisions are recovered on the next command. Revision 1 is not:
		// Roots reads manifest.json before Load, so prepare must surface this error.
		if err != nil {
			log.Printf("publish: %v", err)
		}
		return nil
	}
	return err
}

func publish(dir string, files []committed) error {
	for _, f := range files {
		final := filepath.Join(dir, filepath.FromSlash(f.Name))
		if err := os.Rename(filepath.Join(dir, filepath.FromSlash(f.Tmp)), final); err != nil {
			return fail(exitState, "state-not-writable", "%v", err)
		}
		crashHook("publish")
		syncDir(filepath.Dir(final))
	}
	return nil
}

func writeSynced(path string, data []byte, flag int) error {
	f, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// recoverState brings the directory back to the last committed revision: it cuts off a torn last
// line of events.log, finishes the renames the last commit names, and deletes every file that no
// committed revision names. It returns the committed revisions.
func recoverState(dir string) ([]revision, error) {
	logPath := filepath.Join(dir, "events.log")
	data, err := os.ReadFile(logPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fail(exitState, "state-corrupt", "cannot read events.log: %v", err)
	}
	if end := bytes.LastIndexByte(data, '\n') + 1; end < len(data) {
		if err := os.Truncate(logPath, int64(end)); err != nil {
			return nil, fail(exitState, "state-corrupt", "cannot cut the torn last line: %v", err)
		}
		data = data[:end]
	}
	var revs []revision
	allowed := map[string]bool{"lock": true, "lock.held": true, "events.log": true}
	for _, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
		if len(line) == 0 && len(revs) == 0 {
			break
		}
		var rv revision
		if json.Unmarshal(line, &rv) != nil || rv.Rev != len(revs)+1 {
			return nil, fail(exitState, "state-corrupt", "events.log line %d is not the next revision", len(revs)+1)
		}
		for _, f := range rv.Files {
			if !validName(f.Name) || !validName(f.Tmp) || !strings.HasPrefix(f.Tmp, f.Name+".tmp-") {
				return nil, fail(exitState, "state-corrupt", "events.log line %d names a file outside the run directory", len(revs)+1)
			}
			allowed[f.Name] = true
		}
		revs = append(revs, rv)
	}
	if len(revs) > 0 {
		for _, f := range revs[len(revs)-1].Files {
			final, tmp := filepath.Join(dir, filepath.FromSlash(f.Name)), filepath.Join(dir, filepath.FromSlash(f.Tmp))
			switch {
			case fileSum(final) == f.SHA256:
			case fileSum(tmp) == f.SHA256:
				if err := os.Rename(tmp, final); err != nil {
					return nil, fail(exitState, "state-corrupt", "cannot finish a committed rename: %v", err)
				}
			default:
				return nil, fail(exitState, "state-corrupt", "%s was committed but neither it nor its temporary file is intact", f.Name)
			}
		}
	}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		rel, rerr := filepath.Rel(dir, p)
		switch {
		case err != nil || rerr != nil:
		case d.IsDir() && rel == runnerDir:
			return fs.SkipDir
		case !d.IsDir() && !allowed[filepath.ToSlash(rel)]:
			os.Remove(p)
		}
		return nil
	})
	return revs, nil
}

func fileSum(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return hexSum(b)
}
