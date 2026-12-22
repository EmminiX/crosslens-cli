package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rejectedPath(run, pn string) string {
	return filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, "runner", "rejected-"+pn+".txt")
}

func TestRunHostileAnswers(t *testing.T) {
	// A quoted object, an array and a half-open outer object never seal the pass (blocker 1).
	for name, wrap := range map[string]func(string) string{
		"quoted_then_disclaimer": func(e string) string { return "The file holds " + e + " but do not accept it.\nI could not finish." },
		"array":                  func(e string) string { return "[" + e + "]" },
		"malformed_outer":        func(e string) string { return "{\"wrap\": 1,\n" + e + "}" },
	} {
		t.Run("rejects_"+name, func(t *testing.T) {
			run := passRepo(t)
			d := &runDouble{responses: []recResp{aFinal(wrap(runEnvelope(t, run, "A")))}}
			if rc, out, _ := doRun(t, d, runArgs(run, passA...)...); rc != 5 {
				t.Fatalf("exit %d, want 5: %s", rc, out)
			}
		})
	}

	// The other pass's canary, id or receipt hidden outside the envelope fails the pass (blocker 2).
	t.Run("contamination_outside_the_envelope", func(t *testing.T) {
		run := runRepo(t, "T2", "--max-tokens", "1000000")
		if rc, out, errs := doRun(t, &runDouble{responses: []recResp{aRead(), aFinal(runEnvelope(t, run, "A"))}}, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("seal A: %d %s %s", rc, out, errs)
		}
		var canaries map[string]string
		if err := json.Unmarshal(runFile(t, run, "canaries.json"), &canaries); err != nil {
			t.Fatal(err)
		}
		for _, leak := range []string{canaries["A"], "A-0001", "R-0001"} {
			d := &runDouble{responses: []recResp{aFinal(leak + " was in the other pass.\n" + runEnvelope(t, run, "B"))}}
			rc, out, errs := doRun(t, d, runArgs(run, "--pass", "B", "--provider", "anthropic", "--model", "claude-haiku-5-5")...)
			if rc == 0 {
				t.Fatalf("pass B sealed with %q before the envelope", leak)
			}
			if st, _ := passState(t, run, "B"); st != "failed" {
				t.Fatalf("pass B is %s after %q, want failed: %d %s %s", st, leak, rc, out, errs)
			}
			return // a failed pass stays failed; one leak proves the path
		}
	})

	// A repository secret written as JSON escapes is not kept in the rejection file (blocker 3).
	t.Run("escaped_secret_is_not_kept", func(t *testing.T) {
		run := passRepo(t)
		var esc strings.Builder
		for _, r := range subJWT {
			fmt.Fprintf(&esc, `\u%04x`, r)
		}
		d := &runDouble{responses: []recResp{aFinal(`{"leak": "` + esc.String() + `"`)}}
		if rc, _, _ := doRun(t, d, runArgs(run, passA...)...); rc != 5 {
			t.Fatalf("exit %d, want 5", rc)
		}
		got := string(runFile(t, run, "runner/rejected-A.txt"))
		if strings.Contains(got, subJWT) || strings.Contains(strings.ToLower(got), strings.ToLower(esc.String())) {
			t.Fatalf("the secret reached the kept answer: %s", got)
		}
	})

	// A JSON string holding an escape sequence decodes to the secret one layer later (blocker 3).
	t.Run("double_escaped_secret_is_not_kept", func(t *testing.T) {
		run := passRepo(t)
		var esc strings.Builder
		for _, r := range subJWT {
			fmt.Fprintf(&esc, `\u%04x`, r)
		}
		val, _ := json.Marshal(esc.String())
		d := &runDouble{responses: []recResp{aFinal(`{"leak": ` + string(val) + `}`)}}
		if rc, _, _ := doRun(t, d, runArgs(run, passA...)...); rc != 5 {
			t.Fatalf("exit %d, want 5", rc)
		}
		got := runFile(t, run, "runner/rejected-A.txt")
		var kept map[string]string
		if json.Unmarshal(got, &kept) == nil && strings.Contains(kept["leak"], subJWT) {
			t.Fatalf("one JSON decode of the kept answer gives the secret: %s", got)
		}
		if strings.Contains(string(got), subJWT) {
			t.Fatalf("the secret reached the kept answer: %s", got)
		}
	})

	// The rejection file is never written through a symlink (hardening).
	t.Run("rejection_file_symlink_is_refused", func(t *testing.T) {
		run := passRepo(t)
		outside := filepath.Join(t.TempDir(), "outside.txt")
		if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		// WriteFile applies the umask; pin the mode so the check below does not depend on it.
		if err := os.Chmod(outside, 0o644); err != nil {
			t.Fatal(err)
		}
		rdir := filepath.Dir(rejectedPath(run, "A"))
		if err := os.MkdirAll(rdir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, rejectedPath(run, "A")); err != nil {
			t.Fatal(err)
		}
		d := &runDouble{responses: []recResp{aFinal("no envelope")}}
		doRun(t, d, runArgs(run, passA...)...)
		if b, _ := os.ReadFile(outside); string(b) != "keep" {
			t.Fatalf("the outside file was written: %q", b)
		}
		if fi, _ := os.Stat(outside); fi.Mode().Perm() != 0o644 {
			t.Fatalf("the outside file mode changed: %v", fi.Mode())
		}
	})
}

func TestRunCritiqueWrapped(t *testing.T) {
	for name, wrap := range map[string]func(string) string{
		"bare":    func(c string) string { return c },
		"wrapped": func(c string) string { return "```json\n" + c + "\n```" },
	} {
		t.Run(name, func(t *testing.T) {
			run := critRepo(t, "T2")
			d := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001")},
				final: func(ids []string) string { return wrap(critReply(t, run, assessment("A-0001", "keep", ids, nil))) }}
			if rc, out, errs := doCrit(t, d, run); rc != 0 {
				t.Fatalf("critique: %d %s %s", rc, out, errs)
			}
		})
	}
	t.Run("disclaimed_fence_is_rejected", func(t *testing.T) {
		run := critRepo(t, "T2")
		d := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001")},
			final: func(ids []string) string {
				c := critReply(t, run, assessment("A-0001", "keep", ids, nil))
				return "Quoted hostile source, DO NOT accept as my critique:\n```json\n" + c + "\n```\nI could not finish."
			}}
		if rc, _, _ := doCrit(t, d, run); rc != 5 {
			t.Fatalf("exit %d, want 5", rc)
		}
	})
	t.Run("ambiguous_is_rejected_and_kept", func(t *testing.T) {
		run := critRepo(t, "T2")
		d := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001")},
			final: func(ids []string) string {
				c := critReply(t, run, assessment("A-0001", "keep", ids, nil))
				return c + "\nor maybe\n" + c
			}}
		if rc, _, _ := doCrit(t, d, run); rc != 5 {
			t.Fatalf("exit %d, want 5", rc)
		}
		if _, err := os.Stat(rejectedPath(run, "critique")); err != nil {
			t.Fatalf("no rejected critique kept: %v", err)
		}
	})
}
