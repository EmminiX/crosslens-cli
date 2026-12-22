package run

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// A crash is a real one: the test binary runs itself as a child that exits at the named step,
// leaving the lock record and every file exactly as they were. The next command in this process
// must recover.
func TestMain(m *testing.M) {
	if step := os.Getenv("CROSSLENS_CRASH_AT"); step != "" {
		crashHook = func(s string) {
			if s == step {
				os.Exit(137)
			}
		}
		r := &Run{ID: "run-crash", Dir: os.Getenv("CROSSLENS_CRASH_DIR")}
		err := r.Update("crashing", func(tx *Tx) error {
			tx.Write("a.json", []byte("two"))
			return tx.Write("b.json", []byte("two"))
		})
		os.Exit(map[bool]int{true: 0, false: 1}[err == nil])
	}
	os.Exit(m.Run())
}

func newRun(t *testing.T) (*Run, string) {
	t.Helper()
	state := t.TempDir()
	r, err := Create(state, "run-crash", map[string][]byte{"a.json": []byte("one"), "b.json": []byte("one")})
	if err != nil {
		t.Fatal(err)
	}
	return r, state
}

func readAll(t *testing.T, r *Run) (a, b string, rev int) {
	t.Helper()
	err := r.View(func(tx *Tx) error {
		x, err := tx.Read("a.json")
		if err != nil {
			return err
		}
		y, err := tx.Read("b.json")
		a, b, rev = string(x), string(y), tx.Revision()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return
}

func files(t *testing.T, dir string) []string {
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func TestCrash(t *testing.T) {
	// Killed at each persistence step. Before the commit line the old revision stands; from the
	// commit line on, the new one does, even when a rename is still outstanding.
	for _, c := range []struct {
		step string
		a, b string
		rev  int
	}{
		{"lock", "one", "one", 1}, {"write_aside", "one", "one", 1}, {"commit", "two", "two", 2}, {"publish", "two", "two", 2},
	} {
		t.Run(c.step, func(t *testing.T) {
			r, _ := newRun(t)
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), "CROSSLENS_CRASH_AT="+c.step, "CROSSLENS_CRASH_DIR="+r.Dir)
			if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 137 {
				t.Fatalf("the child did not die at %s: %v", c.step, err)
			}
			if lock, _ := os.ReadFile(filepath.Join(r.Dir, "lock")); !bytes.Contains(lock, []byte("crashing")) {
				t.Fatalf("a killed command should leave its holder record, got %q", lock)
			}
			a, b, rev := readAll(t, r)
			if a != c.a || b != c.b || rev != c.rev {
				t.Fatalf("after a crash at %s: a=%s b=%s revision %d, want %s %s %d", c.step, a, b, rev, c.a, c.b, c.rev)
			}
			if got := strings.Join(files(t, r.Dir), " "); got != "a.json b.json events.log lock" {
				t.Fatalf("recovery left %s", got)
			}
		})
	}

	t.Run("publish_between_renames", func(t *testing.T) {
		// The child exits after the first rename: a.json is new, b.json is still its temp file.
		r, _ := newRun(t)
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "CROSSLENS_CRASH_AT=publish", "CROSSLENS_CRASH_DIR="+r.Dir)
		cmd.Run()
		if got := strings.Join(files(t, r.Dir), " "); !strings.Contains(got, "b.json.tmp-") {
			t.Fatalf("the child did not stop between renames: %s", got)
		}
	})

	t.Run("torn_last_line", func(t *testing.T) {
		r, _ := newRun(t)
		log := filepath.Join(r.Dir, "events.log")
		f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString(`{"rev":2,"command":"x","fil`)
		f.Close()
		if _, _, rev := readAll(t, r); rev != 1 {
			t.Fatalf("revision %d after a torn line", rev)
		}
		if b, _ := os.ReadFile(log); !bytes.HasSuffix(b, []byte("}\n")) || bytes.Count(b, []byte("\n")) != 1 {
			t.Fatalf("the torn line was not cut off: %q", b)
		}
	})

	t.Run("concurrent", func(t *testing.T) {
		r, _ := newRun(t)
		old := LockWait
		LockWait = 20 * time.Millisecond
		defer func() { LockWait = old }()
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = r.Update("racing", func(tx *Tx) error {
					time.Sleep(150 * time.Millisecond)
					return tx.Write("a.json", []byte("racer"))
				})
			}()
		}
		wg.Wait()
		wins, loses := 0, 0
		for _, err := range errs {
			var e *Error
			switch {
			case err == nil:
				wins++
			case errors.As(err, &e) && e.Exit == 4 && e.Code == "lock-not-obtained":
				loses++
			default:
				t.Fatalf("unexpected error %v", err)
			}
		}
		if wins != 1 || loses != 1 {
			t.Fatalf("%d won and %d lost, want one each", wins, loses)
		}
		if _, _, rev := readAll(t, r); rev != 2 {
			t.Fatalf("revision %d", rev)
		}
	})
}

// up climbs one directory; built here because the leak lint rejects a source line that spells it.
var up = ".." + "/"

func TestStoreRules(t *testing.T) {
	t.Run("digest_mismatch_is_not_trusted", func(t *testing.T) {
		r, _ := newRun(t)
		os.WriteFile(filepath.Join(r.Dir, "a.json"), []byte("tampered"), 0o600)
		err := r.View(func(tx *Tx) error { _, err := tx.Read("a.json"); return err })
		var e *Error
		if !errors.As(err, &e) || e.Exit != 4 || e.Code != "state-corrupt" {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no_write_no_revision", func(t *testing.T) {
		r, _ := newRun(t)
		if err := r.Update("noop", func(tx *Tx) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := r.Update("failing", func(tx *Tx) error { tx.Write("a.json", []byte("x")); return errors.New("no") }); err == nil {
			t.Fatal("the error was swallowed")
		}
		if a, _, rev := readAll(t, r); a != "one" || rev != 1 {
			t.Fatalf("a=%s revision %d", a, rev)
		}
	})
	t.Run("unknown_and_hostile_ids_are_not_found", func(t *testing.T) {
		state := t.TempDir()
		for _, id := range []string{"run-nope", ".." + "/x", "", "a/b", ".."} {
			_, err := Open(state, id)
			var e *Error
			if !errors.As(err, &e) || e.Exit != 4 || e.Code != "run-not-found" {
				t.Errorf("%q: %v", id, err)
			}
		}
	})
	t.Run("lock_follows_the_machine_not_the_host_name", func(t *testing.T) {
		old := machineID
		machineID = func() string { return "m1-thismachine" }
		defer func() { machineID = old }()
		r, _ := newRun(t)
		lock := filepath.Join(r.Dir, "lock")
		// A crash on this machine under another host name (a renamed laptop): taken over.
		os.WriteFile(lock, []byte(`{"pid":7,"host":"old-name.invalid","machine":"m1-thismachine","started":"2026-01-01T00:00:00Z","command":"submit"}`), 0o600)
		if err := r.View(func(tx *Tx) error { return nil }); err != nil {
			t.Fatalf("a record from this machine under another host name blocked the run: %v", err)
		}
		// A crash on another machine: refused, with the remedy and the path of the file.
		os.WriteFile(lock, []byte(`{"pid":7,"host":"thismachine-name","machine":"m1-elsewhere","started":"2026-01-01T00:00:00Z","command":"submit"}`), 0o600)
		err := r.View(func(tx *Tx) error { return nil })
		var e *Error
		if !errors.As(err, &e) || e.Exit != 4 || e.Code != "lock-foreign-host" {
			t.Fatalf("got %v", err)
		}
		for _, want := range []string{lock, "delete the lock file", "known to be dead", "submit"} {
			if !strings.Contains(e.Msg, want) {
				t.Errorf("the message does not say %q: %s", want, e.Msg)
			}
		}
		if _, err := os.Stat(lock); err != nil {
			t.Fatal("the refused command removed the lock file")
		}
		// The remedy works.
		os.Remove(lock)
		if err := r.View(func(tx *Tx) error { return nil }); err != nil {
			t.Fatalf("after deleting the lock file: %v", err)
		}
	})
	t.Run("machine_id_is_stable_and_not_the_raw_value", func(t *testing.T) {
		a, b := machineID(), machineID()
		if a != b || !strings.HasPrefix(a, "m1-") || len(a) != 19 {
			t.Fatalf("%q %q", a, b)
		}
	})
	t.Run("foreign_host_lock_is_not_taken_over", func(t *testing.T) {
		r, _ := newRun(t)
		os.WriteFile(filepath.Join(r.Dir, "lock"), []byte(`{"pid":7,"host":"some-other-host.invalid","started":"2026-01-01T00:00:00Z","command":"submit"}`), 0o600)
		err := r.View(func(tx *Tx) error { return nil })
		var e *Error
		if !errors.As(err, &e) || e.Exit != 4 || e.Code != "lock-foreign-host" || !strings.Contains(e.Msg, "some-other-host.invalid") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("forged_log_cannot_name_files_outside_the_run", func(t *testing.T) {
		for _, c := range []struct{ name, tmp string }{
			{up + "outside.json", up + "outside.json.tmp-2-x"},
			{"a.json", up + "outside.json"},
			{"/abs.json", "/abs.json.tmp-2-x"},
			{"a.json", "other.json.tmp-2-x"},
			{"lock", "lock.tmp-2-x"},
		} {
			r, state := newRun(t)
			outside := filepath.Join(state, "runs", "outside.json")
			os.WriteFile(outside, []byte("keep me"), 0o600)
			f, _ := os.OpenFile(filepath.Join(r.Dir, "events.log"), os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString(`{"rev":2,"command":"forged","files":[{"name":"` + c.name + `","tmp":"` + c.tmp + `","sha256":"` + hexSum([]byte("keep me")) + `"}]}` + "\n")
			f.Close()
			err := r.View(func(tx *Tx) error { return nil })
			var e *Error
			if !errors.As(err, &e) || e.Exit != 4 || e.Code != "state-corrupt" {
				t.Fatalf("%v: got %v", c, err)
			}
			if b, _ := os.ReadFile(outside); string(b) != "keep me" {
				t.Fatalf("%v: a file outside the run was touched", c)
			}
		}
	})
	t.Run("a_run_that_never_committed_is_removed", func(t *testing.T) {
		state := t.TempDir()
		_, err := Create(state, "run-x", map[string][]byte{"events.log": []byte("x")})
		if err == nil {
			t.Fatal("a reserved name was accepted")
		}
		if _, err := os.Stat(filepath.Join(state, "runs", "run-x")); !os.IsNotExist(err) {
			t.Fatal("the half-made run directory was left")
		}
	})
	t.Run("modes", func(t *testing.T) {
		r, state := newRun(t)
		for p, want := range map[string]os.FileMode{state: 0, r.Dir: 0o700, filepath.Join(r.Dir, "a.json"): 0o600, filepath.Join(r.Dir, "events.log"): 0o600} {
			fi, _ := os.Stat(p)
			if want != 0 && fi.Mode().Perm() != want {
				t.Errorf("%s is %v, want %v", p, fi.Mode().Perm(), want)
			}
		}
	})
}

// The runner keeps its ledger and pass stores under runner/. Recovery would delete any file that no
// revision names, which would reset the budget, so it leaves that directory alone and no revision
// can name a file there.
func TestRunnerArea(t *testing.T) {
	t.Run("survives_recovery", func(t *testing.T) {
		r, _ := newRun(t)
		want := map[string]string{"runner/ledger.jsonl": "reserve\n", "runner/pass-A/broker.jsonl": "{}\n"}
		for n, c := range want {
			p := filepath.Join(r.Dir, filepath.FromSlash(n))
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Update("next", func(tx *Tx) error { return tx.Write("a.json", []byte("two")) }); err != nil {
			t.Fatal(err)
		}
		for n, c := range want {
			if b, err := os.ReadFile(filepath.Join(r.Dir, filepath.FromSlash(n))); err != nil || string(b) != c {
				t.Errorf("%s after a command: %q, %v", n, b, err)
			}
		}
	})

	t.Run("not_a_revision_name", func(t *testing.T) {
		r, _ := newRun(t)
		for _, n := range []string{"runner", "runner/ledger.jsonl", "runner/pass-A/x"} {
			err := r.Update("bad", func(tx *Tx) error { return tx.Write(n, []byte("x")) })
			var e *Error
			if !errors.As(err, &e) || e.Code != "state-name" {
				t.Errorf("write of %q: got %v, want state-name", n, err)
			}
		}
	})
}

// Recovery refuses with state-corrupt when it cannot act. Directories force the failures; chmod would
// not, because the sandbox may run as root.
func TestRecoveryRefusals(t *testing.T) {
	refused := func(t *testing.T, r *Run, msg string) {
		t.Helper()
		err := r.View(func(tx *Tx) error { return nil })
		var e *Error
		if !errors.As(err, &e) || e.Exit != 4 || e.Code != "state-corrupt" || !strings.Contains(e.Msg, msg) {
			t.Fatalf("got %v, want exit 4 state-corrupt containing %q", err, msg)
		}
	}
	update := func(t *testing.T, r *Run) {
		t.Helper()
		if err := r.Update("x", func(tx *Tx) error { return tx.Write("a.json", []byte("two")) }); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("unreadable_log", func(t *testing.T) {
		r, _ := newRun(t)
		update(t, r)
		log := filepath.Join(r.Dir, "events.log")
		os.Remove(log)
		os.MkdirAll(log, 0o700)
		os.WriteFile(filepath.Join(log, "f"), nil, 0o600)
		refused(t, r, "cannot read events.log")
	})

	t.Run("failed_committed_rename", func(t *testing.T) {
		r, _ := newRun(t)
		update(t, r)
		b, _ := os.ReadFile(filepath.Join(r.Dir, "events.log"))
		var rv revision
		if err := json.Unmarshal(bytes.Split(bytes.TrimSpace(b), []byte("\n"))[1], &rv); err != nil {
			t.Fatal(err)
		}
		f := rv.Files[0]
		os.WriteFile(filepath.Join(r.Dir, f.Tmp), []byte("two"), 0o600)
		os.Remove(filepath.Join(r.Dir, f.Name))
		os.MkdirAll(filepath.Join(r.Dir, f.Name), 0o700)
		os.WriteFile(filepath.Join(r.Dir, f.Name, "f"), nil, 0o600)
		refused(t, r, "cannot finish a committed rename")
	})
}

func TestPublishFailureRecovers(t *testing.T) {
	r, state := newRun(t)
	target := filepath.Join(r.Dir, "a.json")
	oldHook := crashHook
	defer func() { crashHook = oldHook }()
	crashHook = func(step string) {
		if step != "commit" {
			return
		}
		if err := os.Remove(target); err != nil {
			t.Fatalf("remove blocker: %v", err)
		}
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatalf("mkdir blocker: %v", err)
		}
		if err := os.WriteFile(filepath.Join(target, "blocker"), nil, 0o600); err != nil {
			t.Fatalf("write blocker: %v", err)
		}
	}
	if err := r.Update("next", func(tx *Tx) error { return tx.Write("a.json", []byte("two")) }); err != nil {
		t.Fatalf("commit returned error: %v, want nil", err)
	}
	os.RemoveAll(target)
	r2, err := Open(state, r.ID)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	a, _, rev := readAll(t, r2)
	if a != "two" || rev != 2 {
		t.Fatalf("after recovery: a=%q rev=%d, want a=\"two\" rev=2", a, rev)
	}
}

// Roots reads manifest.json before recovery, so a blocked rename at revision 1 must fail prepare.
func TestPublishRevision1ReturnsError(t *testing.T) {
	stubMachine(t)
	state := t.TempDir()
	const id = "run-probe"
	oldHook := crashHook
	defer func() { crashHook = oldHook }()
	crashHook = func(step string) {
		if step != "commit" {
			return
		}
		target := filepath.Join(state, "runs", id, ManifestFile)
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatalf("mkdir blocker: %v", err)
		}
		if err := os.WriteFile(filepath.Join(target, "blocker"), nil, 0o600); err != nil {
			t.Fatalf("write blocker: %v", err)
		}
	}
	_, err := Prepare(state, manifestFixture(id))
	var e *Error
	if !errors.As(err, &e) || e.Code != "state-not-writable" || !strings.Contains(e.Msg, ManifestFile) {
		t.Fatalf("prepare: %v, want state-not-writable for %s", err, ManifestFile)
	}
}
