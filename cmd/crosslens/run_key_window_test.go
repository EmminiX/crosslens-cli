package main

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

// keyWindowFiles holds one fake private key per line ending, its body on the lines named in
// keyWindows. Built here so no key-shaped literal sits in the source. eof.txt ends on the END line
// with no final newline, so its last line is public text.
var keyWindowFiles = func() map[string]string {
	key := func(eol, tag, tail string) string {
		return strings.Join([]string{"before", "-----BEGIN " + "PRIVATE KEY-----", "kbody" + tag + "AAAAAAAAAAAAAAAAAAAAAAAA",
			"kbody" + tag + "BBBBBBBBBBBBBBBBBBBBBBBB", "-----END " + "PRIVATE KEY-----"}, eol) + tail
	}
	return map[string]string{
		"docs/lf.txt":   key("\n", "LF", "\nafter\n"),
		"docs/crlf.txt": key("\r\n", "CRLF", "\r\nafter\r\n"),
		"docs/eof.txt":  key("\n", "EOF", "\nafter"),
	}
}()

type keyWindow struct {
	path       string
	start, end int
}

// keyWindows are the interior slices of each key, its boundary lines, and the public text around it.
var keyWindows = []keyWindow{
	{"docs/lf.txt", 3, 3}, {"docs/lf.txt", 3, 4}, {"docs/lf.txt", 4, 4}, {"docs/lf.txt", 4, 5},
	{"docs/lf.txt", 5, 5}, {"docs/lf.txt", 1, 3}, {"docs/lf.txt", 6, 6},
	{"docs/crlf.txt", 3, 3}, {"docs/crlf.txt", 4, 4}, {"docs/crlf.txt", 3, 5},
	{"docs/eof.txt", 3, 3}, {"docs/eof.txt", 4, 4}, {"docs/eof.txt", 4, 9}, {"docs/eof.txt", 5, 5}, {"docs/eof.txt", 6, 6},
}

// keyWindowRepo prepares a repository holding the key files next to the usual ones, with a token
// budget, and returns the run.
func keyWindowRepo(t *testing.T, tier string) (string, string) {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	files := maps.Clone(subFiles)
	maps.Copy(files, keyWindowFiles)
	repo, _ := mkrepo(t, files)
	rc, out, e := do("prepare", repo, "--ref", "HEAD", "--tier", tier, "--max-tokens", "1000000", "--coverage", "declared")
	if rc != 0 {
		t.Fatalf("prepare: %d %s %s", rc, out, e)
	}
	return strings.TrimSpace(out), repo
}

// aWindow is a recorded reply of the first slot that reads one window. finding is "" for a pass.
func aWindow(w keyWindow, finding string) recResp {
	in := map[string]any{"path": w.path, "start_line": w.start, "end_line": w.end}
	if finding != "" {
		in["finding"] = finding
	}
	b, _ := json.Marshal(map[string]any{"id": "msg_w", "type": "message", "role": "assistant", "model": "model-a-1",
		"content":     []any{map[string]any{"type": "tool_use", "id": "toolu_w", "name": "read_span", "input": in}},
		"stop_reason": "tool_use", "usage": map[string]any{"input_tokens": 100, "output_tokens": 20}})
	return recResp{body: string(b)}
}

// oWindow is a recorded reply of the second slot that reads one window.
func oWindow(w keyWindow) recResp {
	args, _ := json.Marshal(map[string]any{"path": w.path, "start_line": w.start, "end_line": w.end})
	b, _ := json.Marshal(map[string]any{"id": "cmpl_w", "object": "chat.completion", "model": "model-o-1",
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant",
			"tool_calls": []any{map[string]any{"id": "call_w", "type": "function",
				"function": map[string]any{"name": "read_span", "arguments": string(args)}}}},
			"finish_reason": "tool_calls"}}, "usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 20}})
	return recResp{body: string(b)}
}

// wantNoKeyBody fails for any request that carries a key body, and when the last request does not
// carry the windows at all (the control: the double saw what the broker served).
func wantNoKeyBody(t *testing.T, bodies []string) {
	t.Helper()
	if len(bodies) != len(keyWindows)+1 {
		t.Fatalf("the provider got %d requests, want %d", len(bodies), len(keyWindows)+1)
	}
	for i, b := range bodies {
		if j := strings.Index(b, "kbody"); j >= 0 {
			t.Errorf("request %d carried a key body: ...%.60s...", i+1, b[j:])
			break
		}
	}
	last := bodies[len(bodies)-1]
	for _, w := range []string{"docs/lf.txt lines 3-3 of 6", "docs/crlf.txt lines 3-5 of 6", "docs/eof.txt lines 4-6 of 6"} {
		if !strings.Contains(last, w) {
			t.Errorf("the last request does not hold the served window %q", w)
		}
	}
}

// TestRunnerKeyBodyIsNeverSent asks the runner's read_span tool for windows inside a private key,
// as pass A, as pass B and as the critique, and checks every encoded request of both providers.
func TestRunnerKeyBodyIsNeverSent(t *testing.T) {
	t.Run("pass_A_anthropic", func(t *testing.T) {
		run, _ := keyWindowRepo(t, "T1")
		var rs []recResp
		for _, w := range keyWindows {
			rs = append(rs, aWindow(w, ""))
		}
		d := &runDouble{responses: append(rs, aFinal("done"))}
		doRun(t, d, runArgs(run, passA...)...)
		wantNoKeyBody(t, d.bodies)
	})

	t.Run("pass_B_openai", func(t *testing.T) {
		run, _ := keyWindowRepo(t, "T2")
		var rs []recResp
		for _, w := range keyWindows {
			rs = append(rs, oWindow(w))
		}
		d := &runDouble{responses: append(rs, oFinal("done"))}
		withDouble(t, d)
		t.Setenv("OPENAI_API_KEY", fakeKey)
		do(runArgs(run, "--pass", "B", "--provider", "openai", "--model", "gpt-5.2")...)
		wantNoKeyBody(t, d.bodies)
	})

	t.Run("critique", func(t *testing.T) {
		run, _ := keyWindowRepo(t, "T2")
		for _, p := range []string{"A", "B"} {
			env := subEnvelope(t, run, p, p+".json", func(e map[string]any) {
				for path := range keyWindowFiles {
					e["coverage"] = append(e["coverage"].([]any), map[string]any{"path": path, "state": "read", "reason": nil})
				}
			})
			if rc, o, e := do("submit", "--run", run, "--pass", p, env); rc != 0 {
				t.Fatalf("submit %s: %d %s %s", p, rc, o, e)
			}
		}
		var rs []recResp
		for _, w := range keyWindows {
			rs = append(rs, aWindow(w, "A-0001"))
		}
		c := &critDouble{reads: rs, final: func([]string) string { return "done" }}
		doCrit(t, c, run)
		wantNoKeyBody(t, c.bodies)
	})
}
