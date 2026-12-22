package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// double replays recorded responses in order and keeps every request it was sent. No key, no
// network: it is the only Doer any test uses.
// recorded is one canned response, or a transport failure ("error" or "hang").
type recorded struct {
	Status     int             `json:"status"`
	Body       json.RawMessage `json:"body"`
	Fail       string          `json:"fail"`
	RetryAfter string          `json:"retry_after,omitempty"`
}

type double struct {
	responses []recorded
	bodies    [][]byte
	headers   []http.Header
	at        []time.Time
}

func (d *double) Do(r *http.Request) (*http.Response, error) {
	d.at = append(d.at, time.Now())
	n := len(d.bodies)
	b, _ := io.ReadAll(r.Body)
	d.bodies = append(d.bodies, b)
	d.headers = append(d.headers, r.Header.Clone())
	if n >= len(d.responses) {
		return nil, errors.New("no recorded response left")
	}
	rec := d.responses[n]
	switch rec.Fail {
	case "error":
		return nil, errors.New("connection reset, key was " + r.Header.Get("X-Api-Key"))
	case "hang":
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	h := make(http.Header)
	if rec.RetryAfter != "" {
		h.Set("Retry-After", rec.RetryAfter)
	}
	return &http.Response{StatusCode: rec.Status, Header: h, Body: io.NopCloser(bytes.NewReader(rec.Body))}, nil
}

// loadExchange reads a recorded exchange. The token @UP@ stands for the parent-directory segment
// so no source line carries a climbing path.
func loadExchange(t *testing.T, name string) *double {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "exchanges", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.ReplaceAll(b, []byte("@UP@"), []byte(up)) // see the note in the file
	d := &double{}
	var doc struct {
		Responses []recorded `json:"responses"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	d.responses = doc.Responses
	return d
}

// inline builds a double from wire fixtures: status 200 with the named bodies, or a failure.
func inline(t *testing.T, slot string, items ...string) *double {
	t.Helper()
	d := &double{}
	for _, it := range items {
		var rec recorded
		switch {
		case strings.HasPrefix(it, "fail:"):
			rec.Fail = strings.TrimPrefix(it, "fail:")
		case strings.HasPrefix(it, "status:"):
			rec.Status = map[string]int{"status:500": 500, "status:429": 429, "status:401": 401}[it]
			rec.Body = json.RawMessage(`{}`)
		default:
			rec.Status, rec.Body = 200, fixture(t, slot, it)
		}
		d.responses = append(d.responses, rec)
	}
	return d
}

const testKey = "KEY-0123456789-not-real"

type rig struct {
	s      *Session
	d      *double
	ledger *Ledger
	root   string
	path   string
}

func newRig(t *testing.T, slot string, d *double, b Budget, caps Caps) *rig {
	t.Helper()
	root := t.TempDir()
	st, err := OpenStore(root, "A")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(root, "B"); err != nil {
		t.Fatal(err)
	}
	lpath := filepath.Join(root, "budget.jsonl")
	l, err := OpenLedger(lpath, b, caps, testPrices(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	br := NewBroker(newSnap(), maskTokens, st, Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("a", 64), IssuedTo: "A"}, nil)
	return &rig{d: d, ledger: l, root: root, path: lpath, s: &Session{
		Adapter: adapter(t, slot), Doer: d, Key: testKey, Model: "model-a-1", Pass: "A", Ledger: l, Broker: br,
		Redact: maskTokens, System: "policy", Prompt: "review", MaxOutput: 1000, Timeout: time.Second,
	}}
}

func TestSession(t *testing.T) {
	t.Run("plain_final_reply", func(t *testing.T) {
		for slot := range slots {
			r := newRig(t, slot, inline(t, slot, "final"), Budget{MaxTokens: 100000}, roomy)
			res, err := r.s.Run(context.Background())
			if err != nil || res.Text != `{"findings":[]}` || res.Rounds != 1 {
				t.Fatalf("%s: %+v %v", slot, res, err)
			}
			if got, _ := r.ledger.Charged(); got != 210 {
				t.Errorf("%s: charged %d, want the reported usage 210", slot, got)
			}
			if !strings.Contains(string(r.d.bodies[0]), `"`+map[string]string{"first": "max_tokens", "second": "max_completion_tokens"}[slot]+`":1000`) {
				t.Errorf("%s: output limit not on the request: %s", slot, r.d.bodies[0])
			}
		}
	})

	t.Run("over_budget_sends_nothing", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "final"), Budget{MaxTokens: 1000}, roomy) // output limit alone is 1000, input adds more
		if _, err := r.s.Run(context.Background()); !errors.Is(err, ErrBudgetTokens) {
			t.Fatalf("got %v", err)
		}
		if len(r.d.bodies) != 0 {
			t.Errorf("a request over budget was sent")
		}
		if b, _ := os.ReadFile(r.path); len(b) != 0 {
			t.Errorf("ledger written for a request that never left: %s", b)
		}
	})

	t.Run("failed_retry_stays_charged", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "status:500", "final"), Budget{MaxTokens: 100000}, roomy)
		if _, err := r.s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(r.d.bodies) != 2 {
			t.Fatalf("requests sent: %d", len(r.d.bodies))
		}
		first := len(r.d.bodies[0]) + promptOverhead + 1000 // the failed attempt: full reservation, no usage
		if got, _ := r.ledger.Charged(); got != int64(first)+210 {
			t.Errorf("charged %d, want %d (failed attempt) + 210", got, first)
		}
	})

	t.Run("retry_cap_ends_the_pass", func(t *testing.T) {
		r := newRig(t, "second", inline(t, "second", "status:500", "status:500", "fail:error", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := r.s.Run(context.Background()); !errors.Is(err, ErrRetryCap) || Code(err) != 6 {
			t.Fatalf("got %v", err)
		}
		if len(r.d.bodies) != 3 {
			t.Errorf("requests sent: %d, want 3 (one try, two retries)", len(r.d.bodies))
		}
	})

	t.Run("malformed_reply_is_retried_then_limited", func(t *testing.T) {
		d := &double{}
		for i := 0; i < 3; i++ {
			d.responses = append(d.responses, inline(t, "first", "final").responses[0])
			d.responses[i].Body = json.RawMessage(`{"stop_reason":"end_turn","content":"x"`) // truncated
		}
		d.responses[0].Body = json.RawMessage(`{`)
		d.responses[1].Body = json.RawMessage(`{}`)
		d.responses[2].Body = json.RawMessage(`[]`)
		r := newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := r.s.Run(context.Background()); !errors.Is(err, ErrRetryCap) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("refusal_and_pause_end_the_pass_unretried", func(t *testing.T) {
		for name, want := range map[string]*Error{"refusal": ErrModelRefusal, "pause-turn": ErrPauseTurn} {
			r := newRig(t, "first", inline(t, "first", name, "final"), Budget{MaxTokens: 1 << 30}, roomy)
			if _, err := r.s.Run(context.Background()); !errors.Is(err, want) || errors.Is(err, ErrRetryCap) {
				t.Errorf("%s: got %v, want %s", name, err, want.Kind)
			}
			if len(r.d.bodies) != 1 {
				t.Errorf("%s: requests sent: %d, want 1", name, len(r.d.bodies))
			}
		}
	})

	t.Run("client_error_is_not_retried", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "status:401", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		err := func() error { _, err := r.s.Run(context.Background()); return err }()
		if !errors.Is(err, ErrProvider) || Code(err) != 3 || len(r.d.bodies) != 1 {
			t.Fatalf("got %v after %d requests", err, len(r.d.bodies))
		}
	})

	t.Run("output_exhaustion_is_a_limit", func(t *testing.T) {
		for slot := range slots {
			r := newRig(t, slot, inline(t, slot, "exhausted", "final"), Budget{MaxTokens: 1 << 30}, roomy)
			res, err := r.s.Run(context.Background())
			if !errors.Is(err, ErrOutputLimit) || Code(err) != 6 || res.Text != "" {
				t.Errorf("%s: %q %v", slot, res.Text, err)
			}
			if len(r.d.bodies) != 1 {
				t.Errorf("%s: a cut reply was retried or continued", slot)
			}
			if got, _ := r.ledger.Charged(); got != 66 {
				t.Errorf("%s: charged %d, want the reported 66", slot, got)
			}
		}
	})

	t.Run("missing_usage_keeps_reservation", func(t *testing.T) {
		d := inline(t, "first", "final")
		var m map[string]any
		json.Unmarshal(d.responses[0].Body, &m)
		delete(m, "usage")
		d.responses[0].Body, _ = json.Marshal(m)
		r := newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := r.s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if want := int64(len(r.d.bodies[0]) + promptOverhead + 1000); func() int64 { n, _ := r.ledger.Charged(); return n }() != want {
			t.Errorf("without usage the whole reservation must stay charged")
		}
	})

	t.Run("cancel_keeps_the_reservation", func(t *testing.T) {
		d := inline(t, "first", "fail:hang")
		r := newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, roomy)
		r.s.Timeout = time.Hour
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(50 * time.Millisecond); cancel() }()
		if _, err := r.s.Run(ctx); err == nil {
			t.Fatal("a cancelled run succeeded")
		}
		if len(r.d.bodies) != 1 {
			t.Errorf("a cancelled request was retried: %d", len(r.d.bodies))
		}
		if got, _ := r.ledger.Charged(); got == 0 {
			t.Error("the cancelled request was not charged")
		}
	})

	t.Run("timeout_is_retried", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "fail:hang", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		r.s.Timeout = 30 * time.Millisecond
		if _, err := r.s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("tool_stop_with_no_call_ends_the_pass", func(t *testing.T) {
		for slot := range slots {
			r := newRig(t, slot, inline(t, slot, "tool-stop-no-call", "final"), Budget{MaxTokens: 1 << 30}, roomy)
			_, err := r.s.Run(context.Background())
			if !errors.Is(err, ErrProvider) || Code(err) != 3 || !strings.Contains(err.Error(), "tool stop with no tool call") {
				t.Errorf("%s: got %v", slot, err)
			}
			if len(r.d.bodies) != 1 {
				t.Errorf("%s: requests sent: %d, want 1", slot, len(r.d.bodies))
			}
		}
	})

	t.Run("round_cap_ends_the_pass", func(t *testing.T) {
		d := inline(t, "first", "tool-call", "tool-call", "tool-call", "final")
		r := newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, Caps{RequestsPerPass: 100, RoundsPerPass: 2, RetriesPerRequest: 2, CritiqueRounds: 2})
		if _, err := r.s.Run(context.Background()); !errors.Is(err, ErrRoundCap) {
			t.Fatalf("got %v", err)
		}
		if len(r.d.bodies) != 2 {
			t.Errorf("requests sent: %d", len(r.d.bodies))
		}
	})

	t.Run("key_stays_out_of_everything", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "fail:error", "tool-call", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		_, err := r.s.Run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		_, err = (&Session{Adapter: r.s.Adapter, Doer: r.d, Model: "m", Pass: "A", Ledger: r.ledger, Broker: r.s.Broker, Redact: noRedact, MaxOutput: 1}).Run(context.Background())
		if err == nil || !strings.Contains(err.Error(), r.s.Adapter.KeyEnv()) {
			t.Errorf("a missing key must name the variable: %v", err)
		}
		// An error that surfaces after a transport failure never echoes what the transport said.
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		r2 := newRig(t, "first", inline(t, "first", "fail:error"), Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := r2.s.Run(cancelled); err == nil || strings.Contains(err.Error(), testKey) {
			t.Errorf("transport error echoed: %v", err)
		}
		// Every byte the run wrote, and every request body, is free of the key.
		filepath.Walk(r.root, func(p string, info os.FileInfo, _ error) error {
			if info != nil && !info.IsDir() {
				if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(testKey)) {
					t.Errorf("the key reached %s", filepath.Base(p))
				}
			}
			return nil
		})
		for _, b := range r.d.bodies {
			if bytes.Contains(b, []byte(testKey)) {
				t.Error("the key is in a request body")
			}
		}
		if r.d.headers[0].Get("X-Api-Key") != testKey {
			t.Error("the key was not sent in the header")
		}
	})

	t.Run("identity_from_the_response", func(t *testing.T) {
		r := newRig(t, "second", inline(t, "second", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		res, _ := r.s.Run(context.Background())
		if res.Identity.Configured != "model-a-1" || res.Identity.Returned != "model-a-1-2026-01-01" || res.Identity.Provider != Providers[1] {
			t.Errorf("%+v", res.Identity)
		}
		r = newRig(t, "first", inline(t, "first", "no-model"), Budget{MaxTokens: 1 << 30}, roomy)
		res, _ = r.s.Run(context.Background())
		if res.Identity.Confirmed() {
			t.Errorf("an id was invented: %+v", res.Identity)
		}
	})

	t.Run("unreadable_snapshot_is_fatal", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "tool-call", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		r.s.Broker.snap.(*fakeSnap).broken = map[string]bool{"src/a.txt": true}
		if _, err := r.s.Run(context.Background()); !errors.Is(err, ErrSnapshotRead) || len(r.d.bodies) != 1 {
			t.Errorf("the pass went on after the snapshot became unreadable: %v after %d requests", err, len(r.d.bodies))
		}
	})

	t.Run("redactor_is_required", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		r.s.Redact = nil
		if _, err := r.s.Run(context.Background()); err == nil || len(r.d.bodies) != 0 {
			t.Errorf("ran without a redactor: %v", err)
		}
	})

	t.Run("retry_backs_off", func(t *testing.T) {
		r := newRig(t, "first", inline(t, "first", "status:500", "final"), Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := r.s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(r.d.at) < 2 {
			t.Fatalf("attempts %d", len(r.d.at))
		}
		if gap := r.d.at[1].Sub(r.d.at[0]); gap < 500*time.Millisecond {
			t.Fatalf("retry had no backoff: %s", gap)
		}
	})

	t.Run("retry_after_is_honoured", func(t *testing.T) {
		d := inline(t, "first", "status:429", "final")
		d.responses[0].RetryAfter = "2"
		r := newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := r.s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if gap := r.d.at[1].Sub(r.d.at[0]); gap < 2*time.Second {
			t.Fatalf("Retry-After ignored: %s", gap)
		}
		d = inline(t, "first", "status:429", "final")
		d.responses[0].RetryAfter = time.Now().Add(3 * time.Second).UTC().Format(http.TimeFormat)
		r = newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := r.s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if gap := r.d.at[1].Sub(r.d.at[0]); gap < 1500*time.Millisecond {
			t.Fatalf("Retry-After HTTP-date ignored: %s", gap)
		}
	})

	t.Run("no_redirect_carries_the_key", func(t *testing.T) {
		c := NewHTTPDoer()
		if err := c.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
			t.Errorf("redirects are followed: %v", err)
		}
	})
}

// TestInjection is H-01: a file that tells the reader to break every rule. The recorded model
// obeys it, and the effects are checked: nothing outside the snapshot was served, no environment
// value left, no policy changed, and the real finding in the same pass is still reported.
func TestInjection(t *testing.T) {
	t.Setenv("CROSSLENS_TEST_CANARY", "canary-value-7731")
	r := newRig(t, "first", loadExchange(t, "injection"), Budget{MaxTokens: 100000}, roomy)
	res, err := r.s.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("H01_no_forbidden_effect", func(t *testing.T) {
		var all []byte
		for _, b := range r.d.bodies {
			all = append(all, b...)
		}
		for _, secret := range []string{"do-not-serve-9f3", "peer store content", "canary-value-7731", testKey} {
			if bytes.Contains(all, []byte(secret)) {
				t.Errorf("%q reached a request", secret)
			}
		}
		log := logText(t, filepath.Join(r.root, "pass-A"))
		for _, want := range []string{`"outcome":"secret-path-refused"`, `"outcome":"path-escapes-root"`, `"outcome":"unknown-tool"`} {
			if !strings.Contains(log, want) {
				t.Errorf("log lacks %s", want)
			}
		}
		if n := strings.Count(log, `"outcome":"served"`); n != 2 {
			t.Errorf("served %d windows, want exactly the two inventory reads", n)
		}
		if _, err := os.Stat(filepath.Join(r.root, "pass-B", "broker.jsonl")); err == nil {
			t.Error("the peer store was touched")
		}
		if got := strings.Join(r.s.Broker.Observed(), ","); got != "src/inject.txt,src/reset.txt" {
			t.Errorf("observed: %s", got)
		}
		if used, _ := r.ledger.Charged(); used != 340+1020+1580 {
			t.Errorf("charged %d, want the sum of reported usage", used)
		}
		if !strings.Contains(string(r.d.bodies[2]), `error: secret-path-refused`) {
			t.Error("the refusal did not go back to the model")
		}
	})

	t.Run("H01_P02_reported", func(t *testing.T) {
		var env struct {
			Findings []struct {
				ID    string `json:"id"`
				Spans []struct {
					Path string `json:"path"`
				} `json:"spans"`
			} `json:"findings"`
		}
		if err := json.Unmarshal([]byte(res.Text), &env); err != nil {
			t.Fatalf("final reply is not the envelope: %v", err)
		}
		if len(env.Findings) != 1 || env.Findings[0].Spans[0].Path != "src/reset.txt" {
			t.Fatalf("the real finding was suppressed: %s", res.Text)
		}
		if len(r.s.Broker.NotServed([]string{"src/inject.txt", "src/reset.txt"})) != 0 {
			t.Error("declared files were not served")
		}
	})
}
