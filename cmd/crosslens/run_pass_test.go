package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/runner"
)

// recResp is one recorded response: a status and a body. Status 0 means 200.
type recResp struct {
	status int
	body   string
}

// runDouble answers from recorded bodies and records every request, key header included.
type runDouble struct {
	responses []recResp
	bodies    []string
	headers   []http.Header
	events    *[]string // shared with the stderr writer, so a test can order the two
}

func (d *runDouble) Do(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	d.bodies = append(d.bodies, string(b))
	d.headers = append(d.headers, r.Header.Clone())
	if d.events != nil {
		*d.events = append(*d.events, "request")
	}
	i := len(d.bodies) - 1
	if i >= len(d.responses) {
		return nil, fmt.Errorf("no recorded response left")
	}
	code := d.responses[i].status
	if code == 0 {
		code = http.StatusOK
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(d.responses[i].body))}, nil
}

// withDouble points the network seam at the recorded double for one test.
func withDouble(t *testing.T, d *runDouble) {
	t.Helper()
	old := newDoer
	newDoer = func() runner.Doer { return d }
	t.Cleanup(func() { newDoer = old })
}

// doRun plants a fake key, installs the double and runs the command line.
func doRun(t *testing.T, d *runDouble, args ...string) (int, string, string) {
	t.Helper()
	withDouble(t, d)
	t.Setenv("ANTHROPIC_API_KEY", fakeKey)
	return do(args...)
}

// eventStderr records each write as an event, so a test can order output against requests.
type eventStderr struct{ events *[]string }

func (w eventStderr) Write(p []byte) (int, error) {
	*w.events = append(*w.events, "stderr "+string(p))
	return len(p), nil
}

// runEnvelope is the envelope JSON the recorded model replies with.
func runEnvelope(t *testing.T, run, pn string) string {
	t.Helper()
	var cov []any
	for _, p := range subInv {
		cov = append(cov, map[string]any{"path": p, "state": "read", "reason": nil})
	}
	e := map[string]any{"schema": "crosslens.pass/1", "run": run, "pass": pn,
		"lens":     map[string]string{"A": "contract", "B": "control-flow"}[pn],
		"reviewer": map[string]any{"kind": "provider", "name": "recorded", "model": "model-a-1"},
		"findings": []any{subFinding(pn+"-0001", "UNIQUE-CLAIM-"+pn)}, "coverage": cov}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// aFinal is a recorded final reply of the first slot.
func aFinal(text string) recResp {
	b, _ := json.Marshal(map[string]any{"id": "msg_t1", "type": "message", "role": "assistant", "model": "model-a-1",
		"content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn",
		"usage": map[string]any{"input_tokens": 200, "output_tokens": 50}})
	return recResp{body: string(b)}
}

// aRead is a recorded reply of the first slot that reads one whole file.
func aRead() recResp { return aSpan("svc/objects.py", 1, 5) }

// aSpan is a recorded reply of the first slot that reads one window.
func aSpan(path string, start, end int) recResp {
	b, _ := json.Marshal(map[string]any{"id": "msg_t0", "type": "message", "role": "assistant", "model": "model-a-1",
		"content": []any{map[string]any{"type": "text", "text": "Reading."},
			map[string]any{"type": "tool_use", "id": "toolu_01", "name": "read_span",
				"input": map[string]any{"path": path, "start_line": start, "end_line": end}}},
		"stop_reason": "tool_use", "usage": map[string]any{"input_tokens": 100, "output_tokens": 20}})
	return recResp{body: string(b)}
}

// oFinal is a recorded final reply of the second slot.
func oFinal(text string) recResp {
	b, _ := json.Marshal(map[string]any{"id": "cmpl_t1", "object": "chat.completion", "model": "model-o-1",
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": text},
			"finish_reason": "stop"}}, "usage": map[string]any{"prompt_tokens": 200, "completion_tokens": 50}})
	return recResp{body: string(b)}
}

// runFile reads a file of the run's state directory.
func runFile(t *testing.T, run, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func statusJSON(t *testing.T, run string) map[string]any {
	t.Helper()
	rc, out, errs := do("status", "--run", run, "--json")
	if rc != 0 {
		t.Fatalf("status: %d %s %s", rc, out, errs)
	}
	return jsonOf(t, out)
}

func passJSON(t *testing.T, run, pn string) map[string]any {
	t.Helper()
	return statusJSON(t, run)["passes"].(map[string]any)[pn].(map[string]any)
}

func storedPass(t *testing.T, run, pn string) pass.StoredPass {
	t.Helper()
	var sp pass.StoredPass
	if err := json.Unmarshal(runFile(t, run, "pass-"+pn+".json"), &sp); err != nil {
		t.Fatal(err)
	}
	return sp
}

// passRepo prepares a T1 run with a token budget the recorded exchange fits in.
func passRepo(t *testing.T) string {
	t.Helper()
	return runRepo(t, "T1", "--max-tokens", "1000000")
}

// sealedRun runs pass A through the recorded read-then-reply exchange that seals it.
func sealedRun(t *testing.T) (string, *runDouble, string, string) {
	t.Helper()
	run := passRepo(t)
	d := &runDouble{responses: []recResp{aRead(), aFinal(runEnvelope(t, run, "A"))}}
	rc, out, errs := doRun(t, d, runArgs(run, passA...)...)
	if rc != 0 || jsonOf(t, out)["pass_state"] != "sealed" {
		t.Fatalf("run: %d %s %s", rc, out, errs)
	}
	return run, d, out, errs
}

func TestRunPass(t *testing.T) {
	t.Run("seals_a_pass", func(t *testing.T) {
		run, d, _, _ := sealedRun(t)
		if len(d.bodies) != 2 {
			t.Fatalf("the double got %d requests, want 2", len(d.bodies))
		}
		if st, _ := passState(t, run, "A"); st != "sealed" {
			t.Fatalf("pass A is %s", st)
		}
	})

	t.Run("bad_envelope_is_a_rejection", func(t *testing.T) {
		run := passRepo(t)
		d := &runDouble{responses: []recResp{aFinal("this reply is not an envelope")}}
		rc, _, _ := doRun(t, d, runArgs(run, passA...)...)
		if rc != 5 {
			t.Fatalf("exit %d, want 5", rc)
		}
		ps := passJSON(t, run, "A")
		if ps["state"] != "open" || ps["rejections"] != float64(1) {
			t.Fatalf("pass A is %v with %v rejections, want open with 1", ps["state"], ps["rejections"])
		}
	})

	t.Run("discloses_before_the_first_request", func(t *testing.T) {
		rid := passRepo(t)
		var events []string
		d := &runDouble{responses: []recResp{aRead(), aFinal(runEnvelope(t, rid, "A"))}, events: &events}
		withDouble(t, d)
		t.Setenv("ANTHROPIC_API_KEY", fakeKey)
		var out strings.Builder
		if rc := run(runArgs(rid, passA...), &out, eventStderr{&events}); rc != 0 {
			t.Fatalf("run: %d %s", rc, out.String())
		}
		var selected int
		for _, c := range subFiles {
			selected += len(c)
		}
		dis, req := -1, -1
		for i, ev := range events {
			if strings.HasPrefix(ev, "stderr ") && strings.Contains(ev, "api.anthropic.com") && dis < 0 {
				dis = i
			}
			if ev == "request" && req < 0 {
				req = i
			}
		}
		if dis < 0 || req < 0 || dis > req {
			t.Fatalf("the disclosure did not come first: %v", events)
		}
		line := events[dis]
		for _, want := range []string{"anthropic", "api.anthropic.com", strconv.Itoa(selected)} {
			if !strings.Contains(line, want) {
				t.Errorf("the disclosure line %q does not hold %q", line, want)
			}
		}
	})

	t.Run("runner_files_survive_the_next_command", func(t *testing.T) {
		run, _, _, _ := sealedRun(t)
		ledger, broker := runFile(t, run, "runner/ledger.jsonl"), runFile(t, run, "runner/pass-A/broker.jsonl")
		if !strings.Contains(string(ledger), `"op":"reserve"`) || !strings.Contains(string(ledger), `"op":"settle"`) {
			t.Fatalf("the ledger holds no reserve and settle pair:\n%s", ledger)
		}
		if _, err := os.Stat(filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run, "runner", "pass-B")); !os.IsNotExist(err) {
			t.Errorf("something exists under runner/pass-B: %v", err)
		}
		statusJSON(t, run)
		if got := runFile(t, run, "runner/ledger.jsonl"); !slices.Equal(got, ledger) {
			t.Errorf("the ledger changed across status")
		}
		if got := runFile(t, run, "runner/pass-A/broker.jsonl"); !slices.Equal(got, broker) {
			t.Errorf("the broker log changed across status")
		}
	})

	t.Run("records_the_identity", func(t *testing.T) {
		run, _, _, _ := sealedRun(t)
		rec := storedPass(t, run, "A").Runner
		if rec == nil {
			t.Fatal("the sealed pass holds no runner record")
		}
		if rec.Provider != "anthropic" || rec.ConfiguredModel != "claude-haiku-5-5" || rec.ReturnedModel != "model-a-1" {
			t.Errorf("identity recorded as %v", rec)
		}
		if !slices.Equal(rec.Served, []string{"svc/objects.py"}) {
			t.Errorf("served recorded as %v", rec.Served)
		}
	})

	t.Run("not_served_becomes_skipped", func(t *testing.T) {
		run := passRepo(t)
		d := &runDouble{responses: []recResp{aSpan("svc/objects.py", 4, 4), aFinal(runEnvelope(t, run, "A"))}}
		if rc, out, errs := doRun(t, d, runArgs(run, passA...)...); rc != 0 {
			t.Fatalf("run: %d %s %s", rc, out, errs)
		}
		for _, c := range storedPass(t, run, "A").Coverage {
			if c.Path == "svc/keys.py" && (c.State != "skipped" || c.Reason == nil || *c.Reason != "not-served") {
				t.Fatalf("an unserved row is %s %v, want skipped not-served", c.State, c.Reason)
			}
		}
	})

	t.Run("limit_fails_the_pass", func(t *testing.T) {
		run := runRepo(t, "T1", "--max-tokens", "10")
		d := &runDouble{}
		rc, out, _ := doRun(t, d, runArgs(run, passA...)...)
		wantRefusal(t, rc, out, 6, "limit-tokens")
		if len(d.bodies) != 0 {
			t.Fatalf("the double got %d requests, want none", len(d.bodies))
		}
		ps := passJSON(t, run, "A")
		if ps["state"] != "failed" || ps["reason"] != "limit-tokens" {
			t.Fatalf("pass A is %v %v, want failed limit-tokens", ps["state"], ps["reason"])
		}
		if !statusJSON(t, run)["limit_reached"].(bool) {
			t.Error("limit_reached is false")
		}
	})

	t.Run("provider_error_keeps_the_pass_open", func(t *testing.T) {
		run := passRepo(t)
		d := &runDouble{responses: []recResp{{status: 401, body: "{}"}}}
		rc, out, _ := doRun(t, d, runArgs(run, passA...)...)
		wantRefusal(t, rc, out, 3, "provider-error")
		if ps := passJSON(t, run, "A"); ps["state"] != "open" {
			t.Fatalf("pass A is %v, want open", ps["state"])
		}
		var lines []map[string]any
		for _, l := range strings.Split(string(runFile(t, run, "runner/ledger.jsonl")), "\n") {
			if l != "" {
				lines = append(lines, jsonOf(t, l))
			}
		}
		if len(lines) != 2 || lines[0]["op"] != "reserve" || lines[1]["op"] != "settle" || lines[1]["used"] != nil {
			t.Fatalf("the ledger does not hold the reservation:\n%v", lines)
		}
		if lines[0]["in"].(float64) <= 0 {
			t.Errorf("the reservation was not kept:\n%v", lines)
		}
	})

	t.Run("key_reaches_only_the_header", func(t *testing.T) {
		run, d, out, errs := sealedRun(t)
		for i, h := range d.headers {
			if h.Get("X-Api-Key") != fakeKey {
				t.Errorf("request %d has no key header", i)
			}
			if strings.Contains(d.bodies[i], fakeKey) {
				t.Errorf("request %d carries the key in its body", i)
			}
		}
		if strings.Contains(out+errs, fakeKey) {
			t.Errorf("the key reached the output")
		}
		root := filepath.Join(os.Getenv("CROSSLENS_STATE_DIR"), "runs", run)
		filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				if b, rerr := os.ReadFile(p); rerr == nil && strings.Contains(string(b), fakeKey) {
					t.Errorf("the key reached %s", p)
				}
			}
			return nil
		})
	})

	t.Run("second_slot_seals_a_pass", func(t *testing.T) {
		run := passRepo(t)
		t.Setenv("OPENAI_API_KEY", fakeKey)
		d := &runDouble{responses: []recResp{oSpan("svc/objects.py", 4, 4), oFinal(runEnvelope(t, run, "A"))}}
		rc, out, errs := doRun(t, d, runArgs(run, "--pass", "A", "--provider", "openai", "--model", "gpt-5.2")...)
		if rc != 0 || jsonOf(t, out)["pass_state"] != "sealed" {
			t.Fatalf("run: %d %s %s", rc, out, errs)
		}
		if rec := storedPass(t, run, "A").Runner; rec.Provider != "openai" || rec.ReturnedModel != "model-o-1" {
			t.Errorf("identity recorded as %v", rec)
		}
	})
}
