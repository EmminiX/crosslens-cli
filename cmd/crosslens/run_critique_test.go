package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/runner"
)

// This file tests `run --critique` (M8 slice 5): the broker issues receipts bound to the critique,
// the final reply goes through the same checks as `submit --critique`, a limit marks the run, the
// critique shares the run's budget, and a T3 run reaches T3 end to end on recorded exchanges.

// critRepo prepares a run with a token budget and both passes sealed through submit, so the
// critique stage is reached without the runner.
func critRepo(t *testing.T, tier string, extra ...string) string {
	t.Helper()
	repo, _ := mkrepo(t, subFiles)
	rc, out, e := do(append([]string{"prepare", repo, "--ref", "HEAD", "--tier", tier, "--max-tokens", "1000000"}, extra...)...)
	if rc != 0 {
		t.Fatalf("prepare: %d %s %s", rc, out, e)
	}
	run := strings.TrimSpace(out)
	for _, s := range []struct{ pass, name string }{{"A", "a.json"}, {"B", "b.json"}} {
		if rc, o, _ := do("submit", "--run", run, "--pass", s.pass, subEnvelope(t, run, s.pass, s.name, nil)); rc != 0 {
			t.Fatalf("submit %s: %d %s", s.pass, rc, o)
		}
	}
	return run
}

// passRead is a recorded pass reply of the first slot that reads one whole file. A pass names no
// finding, so its broker issues no receipt.
func passRead(path string) recResp {
	return aReadOf(path, 100, 20)
}

// aReadOf is a recorded pass reply of the first slot that reads one whole file and reports the
// given usage, so a test can spend a budget on purpose.
func aReadOf(path string, in, out int) recResp {
	b, _ := json.Marshal(map[string]any{"id": "msg_t0", "type": "message", "role": "assistant", "model": "model-a-1",
		"content": []any{map[string]any{"type": "text", "text": "Reading."},
			map[string]any{"type": "tool_use", "id": "toolu_01", "name": "read_span",
				"input": map[string]any{"path": path, "start_line": 1, "end_line": 5}}},
		"stop_reason": "tool_use", "usage": map[string]any{"input_tokens": in, "output_tokens": out}})
	return recResp{body: string(b)}
}

// aFinalOf is a recorded final reply of the first slot that reports the given usage.
func aFinalOf(text string, in, out int) recResp {
	b, _ := json.Marshal(map[string]any{"id": "msg_t1", "type": "message", "role": "assistant", "model": "model-a-1",
		"content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn",
		"usage": map[string]any{"input_tokens": in, "output_tokens": out}})
	return recResp{body: string(b)}
}

// critRead is a recorded critique reply that reads one whole file for one finding, which is what
// binds the receipt the broker issues.
func critRead(path, finding string) recResp {
	b, _ := json.Marshal(map[string]any{"id": "msg_c0", "type": "message", "role": "assistant", "model": "model-a-1",
		"content": []any{map[string]any{"type": "text", "text": "Reading."},
			map[string]any{"type": "tool_use", "id": "toolu_c1", "name": "read_span",
				"input": map[string]any{"path": path, "start_line": 1, "end_line": 5, "finding": finding}}},
		"stop_reason": "tool_use", "usage": map[string]any{"input_tokens": 100, "output_tokens": 20}})
	return recResp{body: string(b)}
}

// oRead is a recorded reply of the second slot that reads one whole file.
func oRead(path string) recResp { return oSpan(path, 1, 5) }

// oSpan is a recorded reply of the second slot that reads one window.
func oSpan(path string, start, end int) recResp {
	args, _ := json.Marshal(map[string]any{"path": path, "start_line": start, "end_line": end})
	b, _ := json.Marshal(map[string]any{"id": "cmpl_t0", "object": "chat.completion", "model": "model-o-1",
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "Reading.",
			"tool_calls": []any{map[string]any{"id": "call_01", "type": "function",
				"function": map[string]any{"name": "read_span", "arguments": string(args)}}}},
			"finish_reason": "tool_calls"}}, "usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 20}})
	return recResp{body: string(b)}
}

// critReply is the assessments file the recorded critique model replies with.
func critReply(t *testing.T, run string, as ...obj) string {
	t.Helper()
	list := []any{}
	for _, a := range as {
		list = append(list, a)
	}
	b, err := json.Marshal(obj{"schema": "crosslens.critique/1", "run": run,
		"reviewer": obj{"kind": "provider", "name": "recorded", "model": "model-a-1"}, "assessments": list})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// receiptInBody finds the receipt ids a request body carries back as tool results, in the order
// the broker issued them.
var receiptInBody = regexp.MustCompile(`receipt (R-[0-9]{4})`)

// critDouble plays a recorded critique exchange: the reads are served in order, then one final
// reply built from the receipts the broker issued for them.
type critDouble struct {
	reads  []recResp
	final  func(receipts []string) string
	bodies []string
}

func (d *critDouble) Do(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	d.bodies = append(d.bodies, string(b))
	var body string
	if len(d.bodies) <= len(d.reads) {
		body = d.reads[len(d.bodies)-1].body
	} else {
		var ids []string
		for _, m := range receiptInBody.FindAllStringSubmatch(string(b), -1) {
			ids = append(ids, m[1])
		}
		body = aFinalOf(d.final(ids), 200, 50).body
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// doCrit installs the critique double and runs the critique command line.
func doCrit(t *testing.T, d *critDouble, run string) (int, string, string) {
	t.Helper()
	old := newDoer
	newDoer = func() runner.Doer { return d }
	t.Cleanup(func() { newDoer = old })
	t.Setenv("ANTHROPIC_API_KEY", fakeKey)
	return do(runArgs(run, critRef...)...)
}

func TestRunCritique(t *testing.T) {
	t.Run("issues_receipts_for_findings", func(t *testing.T) {
		run := critRepo(t, "T2")
		d := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001")},
			final: func(ids []string) string { return critReply(t, run, assessment("A-0001", "keep", ids, nil)) }}
		rc, out, errs := doCrit(t, d, run)
		if rc != 0 {
			t.Fatalf("run --critique: %d %s %s", rc, out, errs)
		}
		rcpts := string(runFile(t, run, "receipts.json"))
		for _, want := range []string{`"issued_to": "critique"`, `"finding": "A-0001"`, `"kind": "window"`} {
			if !strings.Contains(rcpts, want) {
				t.Errorf("the run's receipts lack %s:\n%s", want, rcpts)
			}
		}
		if _, err := os.Stat(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, "runner", "pass-critique", "broker.jsonl")); err != nil {
			t.Errorf("no critique broker log: %v", err)
		}
	})

	t.Run("assessments_accepted_like_submit", func(t *testing.T) {
		run := critRepo(t, "T2")
		var doc string
		d := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001"), critRead("svc/objects.py", "B-0001")},
			final: func(ids []string) string {
				doc = critReply(t, run, assessment("A-0001", "keep", ids[:1], nil), assessment("B-0001", "keep", ids[1:2], nil))
				return doc
			}}
		rc, out, errs := doCrit(t, d, run)
		if rc != 0 {
			t.Fatalf("run --critique: %d %s %s", rc, out, errs)
		}
		sum := sha256.Sum256([]byte(doc))
		want := fmt.Sprintf("{\"assessments\":2,\"critique\":\"accepted\",\"critique_sha256\":%q}\n", hex.EncodeToString(sum[:]))
		if out != want {
			t.Errorf("the verdict is %q, want %q", out, want)
		}
		// The same bytes through submit --critique take the same path: accepted, nothing new.
		f := filepath.Join(t.TempDir(), "c.json")
		if err := os.WriteFile(f, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		if rc2, out2, _ := do("submit", "--run", run, "--critique", f); rc2 != 0 || out2 != out {
			t.Errorf("submit of the same bytes: %d %q, want the same acceptance", rc2, out2)
		}
	})

	t.Run("borrowed_receipt_is_rejected", func(t *testing.T) {
		run := critRepo(t, "T2")
		before := string(runFile(t, run, "receipts.json"))
		d := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001")},
			final: func(ids []string) string {
				return critReply(t, run, assessment("A-0001", "keep", ids, nil),
					assessment("B-0001", "merge", ids, obj{"merge_into": "A-0001"}))
			}}
		rc, out, _ := doCrit(t, d, run)
		wantRefusal(t, rc, out, 5, "receipt-unbound")
		if got := string(runFile(t, run, "receipts.json")); got != before {
			t.Error("a rejected critique committed its receipts")
		}
	})

	t.Run("invented_receipt_is_rejected", func(t *testing.T) {
		run := critRepo(t, "T2")
		d := &critDouble{final: func([]string) string {
			return critReply(t, run, assessment("A-0001", "keep", []string{"R-9999"}, nil))
		}}
		rc, out, _ := doCrit(t, d, run)
		wantRefusal(t, rc, out, 5, "receipt-unbound")
	})

	t.Run("limit_marks_the_run", func(t *testing.T) {
		run := critRepo(t, "T2")
		reads := make([]recResp, 200) // the critique round cap is 200 rounds
		for i := range reads {
			reads[i] = critRead("svc/objects.py", "A-0001")
		}
		d := &critDouble{reads: reads, final: func([]string) string { return "" }}
		rc, out, _ := doCrit(t, d, run)
		wantRefusal(t, rc, out, 6, "limit-rounds")
		if !statusJSON(t, run)["limit_reached"].(bool) {
			t.Error("limit_reached is false")
		}
		rc, out, _ = do("converge", "--run", run, "--without-critique")
		if rc != 7 {
			t.Fatalf("converge --without-critique: exit %d, want 7", rc)
		}
		if c := jsonOf(t, out); c["run_status"] != "partial" || !c["limit_reached"].(bool) {
			t.Errorf("converged to %v with limit_reached %v, want partial with the limit", c["run_status"], c["limit_reached"])
		}
	})

	t.Run("shares_the_run_budget", func(t *testing.T) {
		run := runRepo(t, "T2", "--max-tokens", "80000")
		d := &runDouble{responses: []recResp{aReadOf("svc/objects.py", 34000, 20), aFinalOf(runEnvelope(t, run, "A"), 34000, 50)}}
		if rc, out, errs := doRun(t, d, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("run A: %d %s %s", rc, out, errs)
		}
		if rc, _, _ := do("abandon", "--run", run, "--pass", "B"); rc != 0 {
			t.Fatalf("abandon B: %d", rc)
		}
		c := &critDouble{final: func([]string) string { return "" }}
		rc, out, _ := doCrit(t, c, run)
		wantRefusal(t, rc, out, 6, "limit-tokens")
		if len(c.bodies) != 0 {
			t.Fatalf("the critique sent %d requests, want none", len(c.bodies))
		}
		if !statusJSON(t, run)["limit_reached"].(bool) {
			t.Error("limit_reached is false")
		}
	})

	t.Run("end_to_end_reaches_T3", func(t *testing.T) {
		run := runRepo(t, "T3", "--max-tokens", "1000000")
		all := []string{"svc/objects.py", "svc/keys.py", "README.md"}
		var reads []recResp
		for _, p := range all {
			reads = append(reads, passRead(p))
		}
		a := &runDouble{responses: append(reads, aFinalOf(runEnvelope(t, run, "A"), 200, 50))}
		if rc, out, errs := doRun(t, a, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("run A: %d %s %s", rc, out, errs)
		}
		t.Setenv("OPENAI_API_KEY", fakeKey)
		var ors []recResp
		for _, p := range all {
			ors = append(ors, oRead(p))
		}
		o := &runDouble{responses: append(ors, oFinal(runEnvelope(t, run, "B")))}
		withDouble(t, o)
		if rc, out, errs := do(runArgs(run, "--pass", "B", "--provider", "openai", "--model", "gpt-5.2")...); rc != 0 {
			t.Fatalf("run B: %d %s %s", rc, out, errs)
		}
		c := &critDouble{reads: []recResp{critRead("svc/objects.py", "A-0001"), critRead("svc/objects.py", "B-0001")},
			final: func(ids []string) string {
				return critReply(t, run, assessment("A-0001", "keep", ids[:1], nil), assessment("B-0001", "keep", ids[1:2], nil))
			}}
		rc, out, errs := doCrit(t, c, run)
		if rc != 0 {
			t.Fatalf("run --critique: %d %s %s", rc, out, errs)
		}
		if rc, out, _ = do("converge", "--run", run); rc != 0 {
			t.Fatalf("converge: %d %s", rc, out)
		}
		if got := jsonOf(t, out)["reached_tier"]; got != "T3" {
			t.Fatalf("reached tier %v, want T3", got)
		}
		rc, out, _ = do("report", "--run", run, "--format", "json")
		if rc != 0 {
			t.Fatalf("report: %d %s", rc, out)
		}
		rep := jsonOf(t, out)
		if rep["reached_tier"] != "T3" {
			t.Errorf("the report's reached_tier is %v", rep["reached_tier"])
		}
		want := runner.T3Sentence(runner.Identity{Provider: "anthropic", Configured: "claude-haiku-5-5", Returned: "model-a-1"},
			runner.Identity{Provider: "openai", Configured: "gpt-5.2", Returned: "model-o-1"})
		if rep["tier_sentence"] != want {
			t.Errorf("tier sentence %q, want %q", rep["tier_sentence"], want)
		}
		models := map[string]string{}
		for _, p := range rep["passes"].([]any) {
			pd := p.(obj)
			models[pd["pass"].(string)] = pd["returned_model"].(string)
		}
		if models["A"] != "model-a-1" || models["B"] != "model-o-1" {
			t.Errorf("returned models %v", models)
		}
	})
}
