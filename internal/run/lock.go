package run

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// holder is what the lock file says about the command that holds it (plan section 2.4).
type holder struct {
	PID     int    `json:"pid"`
	Host    string `json:"host"`
	Machine string `json:"machine,omitempty"`
	Started string `json:"started"`
	Command string `json:"command"`
}

// acquire takes the run's lock, waiting up to wait, and returns the function that releases it. The
// kernel lock is the authority, so a holder that died has already let go. What stays in the file
// after a crash is the holder's record: from this host it is stale and the lock is taken over,
// from another host it is never taken over and the command exits 4 with the record.
func acquire(path, command string, wait time.Duration) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fail(exitState, "lock-not-obtained", "cannot open the lock file: %v", err)
	}
	deadline := time.Now().Add(wait)
	for {
		ok, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, fail(exitState, "lock-not-obtained", "cannot lock: %v", err)
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			rec := readHolder(f)
			f.Close()
			return nil, fail(exitState, "lock-not-obtained", "the run is locked by pid %d on %s running %q since %s", rec.PID, rec.Host, rec.Command, rec.Started)
		}
		time.Sleep(10 * time.Millisecond)
	}
	host, _ := os.Hostname()
	machine := machineID()
	if prev := readHolder(f); foreign(prev, host, machine) {
		unlock(f)
		f.Close()
		return nil, fail(exitState, "lock-foreign-host", "the lock was left by pid %d on another machine, %s, running %q since %s, and is not taken over. If that process is known to be dead, delete the lock file %s and run the command again", prev.PID, prev.Host, prev.Command, prev.Started, path)
	}
	rec, _ := json.Marshal(holder{os.Getpid(), host, machine, time.Now().UTC().Format(time.RFC3339), command})
	f.Truncate(0)
	f.WriteAt(rec, 0)
	return func() { f.Truncate(0); unlock(f); f.Close() }, nil
}

// foreign reports whether a left-over record names another machine. The machine identifier is
// compared when the record has one, so a host name that changed (a laptop, a container) does not
// strand the run; an older record without one falls back to the host name.
func foreign(h holder, host, machine string) bool {
	switch {
	case h.Machine != "":
		return h.Machine != machine
	default:
		return h.Host != "" && h.Host != host
	}
}

// machineID is a stable identifier of this machine: a hash of the platform UUID on macOS or of
// /etc/machine-id on Linux, and of the host name when neither is available. A variable so a test
// can replace it.
var machineID = func() string {
	var raw string
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output(); err == nil {
			if _, rest, ok := strings.Cut(string(out), "\"IOPlatformUUID\" = \""); ok {
				raw, _, _ = strings.Cut(rest, "\"")
			}
		}
	case "linux":
		if b, err := os.ReadFile("/etc/machine-id"); err == nil {
			raw = strings.TrimSpace(string(b))
		}
	}
	if raw == "" {
		raw, _ = os.Hostname()
	}
	return "m1-" + hexSum([]byte("crosslens machine " + raw))[:16]
}

func readHolder(f *os.File) holder {
	var h holder
	f.Seek(0, io.SeekStart)
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	json.Unmarshal(b, &h)
	if h.PID == 0 && len(b) > 0 {
		h.Command = "unreadable record: " + strconv.Quote(string(b[:min(len(b), 80)]))
	}
	return h
}
