package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRealModelAnswers(t *testing.T) {
	for name, wrap := range map[string]func(string) string{
		"code_fence": func(e string) string { return "```json\n" + e + "\n```" },
		"bare":       func(e string) string { return e },
	} {
		t.Run("accepts_"+name, func(t *testing.T) {
			run := passRepo(t)
			d := &runDouble{responses: []recResp{aRead(), aFinal(wrap(runEnvelope(t, run, "A")))}}
			if rc, out, errs := doRun(t, d, runArgs(run, passA...)...); rc != 0 {
				t.Fatalf("run: %d %s %s", rc, out, errs)
			}
		})
	}

	t.Run("two_envelopes_are_rejected_and_kept", func(t *testing.T) {
		run := passRepo(t)
		e := runEnvelope(t, run, "A")
		d := &runDouble{responses: []recResp{aFinal(e + "\nor maybe\n" + e)}}
		if rc, _, _ := doRun(t, d, runArgs(run, passA...)...); rc != 5 {
			t.Fatalf("exit %d, want 5", rc)
		}
		got := runFile(t, run, "runner/rejected-A.txt")
		if !strings.Contains(string(got), "or maybe") {
			t.Fatalf("the rejected answer was not kept: %q", got)
		}
		fi, err := os.Stat(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, "runner", "rejected-A.txt"))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v %v, want 600", fi.Mode(), err)
		}
		rej, _ := statusJSON(t, run)["rejected_answers"].(map[string]any)
		if !strings.HasSuffix(rej["A"].(string), "rejected-A.txt") {
			t.Fatalf("status does not name the file: %v", rej)
		}
	})

	t.Run("rejected_answer_is_redacted", func(t *testing.T) {
		run := passRepo(t)
		d := &runDouble{responses: []recResp{aFinal("no envelope, but a key " + fakeKey)}}
		doRun(t, d, runArgs(run, passA...)...)
		if strings.Contains(string(runFile(t, run, "runner/rejected-A.txt")), fakeKey) {
			t.Fatal("the key reached the kept answer")
		}
	})

	t.Run("sealed_pass_keeps_no_rejection", func(t *testing.T) {
		run, _, _, _ := sealedRun(t)
		if _, ok := statusJSON(t, run)["rejected_answers"]; ok {
			t.Fatal("status names a rejected answer for a clean run")
		}
	})
}

func TestRunEffort(t *testing.T) {
	t.Run("sent_as_output_config", func(t *testing.T) {
		run := passRepo(t)
		d := &runDouble{responses: []recResp{aRead(), aFinal(runEnvelope(t, run, "A"))}}
		args := append(runArgs(run, passA...), "--effort", "medium")
		if rc, out, errs := doRun(t, d, args...); rc != 0 {
			t.Fatalf("run: %d %s %s", rc, out, errs)
		}
		if !strings.Contains(d.bodies[0], `"output_config":{"effort":"medium"}`) {
			t.Fatalf("request: %s", d.bodies[0])
		}
	})
	t.Run("unknown_level_is_usage", func(t *testing.T) {
		run := passRepo(t)
		d := &runDouble{}
		if rc, _, _ := doRun(t, d, append(runArgs(run, passA...), "--effort", "extreme")...); rc != 2 || len(d.bodies) != 0 {
			t.Fatalf("exit %d, %d requests", rc, len(d.bodies))
		}
	})
	t.Run("adapter_without_the_field_refuses", func(t *testing.T) {
		run := passRepo(t)
		d := &runDouble{}
		t.Setenv("OPENAI_API_KEY", fakeKey)
		args := runArgs(run, "--pass", "A", "--provider", "openai", "--model", "gpt-5.4-nano", "--effort", "low")
		if rc, _, _ := doRun(t, d, args...); rc != 3 || len(d.bodies) != 0 {
			t.Fatalf("exit %d, %d requests, want 3 and 0", rc, len(d.bodies))
		}
	})
}
