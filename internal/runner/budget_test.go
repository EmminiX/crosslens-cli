package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testPrices(t *testing.T) *Prices {
	t.Helper()
	p, err := LoadPrices([]byte(`{"models":[
	  {"provider":"alpha","model":"model-a-1","input_micro_usd_per_mtok":1000000,"output_micro_usd_per_mtok":5000000,"recorded_on":"2026-01-02","source":"https://example.invalid/prices"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func openLedger(t *testing.T, path string, b Budget, c Caps) *Ledger {
	t.Helper()
	l, err := OpenLedger(path, b, c, testPrices(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func req(pass string, round, attempt int, in, out int) Request {
	return Request{Provider: "alpha", Model: "model-a-1", Pass: pass, Round: round, Attempt: attempt, InputTokens: in, OutputLimit: out}
}

func tokens(l *Ledger) int64 { n, _ := l.Charged(); return n }

var roomy = Caps{RequestsPerPass: 100, RoundsPerPass: 100, RetriesPerRequest: 2, CritiqueRounds: 100}

func TestBudget(t *testing.T) {
	t.Run("first_request_over_budget_not_sent", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "budget.jsonl")
		l := openLedger(t, path, Budget{MaxTokens: 1000}, roomy)
		if _, err := l.Reserve(req("A", 1, 0, 900, 200)); !errors.Is(err, ErrBudgetTokens) {
			t.Fatalf("want limit-tokens, got %v", err)
		}
		if Code(ErrBudgetTokens) != 6 {
			t.Error("not code 6")
		}
		if tokens(l) != 0 {
			t.Errorf("a refused request was charged: %d", tokens(l))
		}
		if b, _ := os.ReadFile(path); len(b) != 0 {
			t.Errorf("a refused request was written to the ledger: %s", b)
		}
		if _, err := l.Reserve(req("A", 1, 0, 800, 200)); err != nil { // exactly the budget fits
			t.Errorf("a request that fits was refused: %v", err)
		}
		// Through a session: nothing reaches the provider, and nothing is written.
		r := newRig(t, "first", inline(t, "first", "final"), Budget{MaxTokens: 1000}, roomy)
		if _, err := r.s.Run(context.Background()); !errors.Is(err, ErrBudgetTokens) || len(r.d.bodies) != 0 {
			t.Errorf("session: %v after %d requests", err, len(r.d.bodies))
		}
	})

	t.Run("missing_usage_keeps_reservation", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 10000}, roomy)
		id, _ := l.Reserve(req("A", 1, 0, 100, 50))
		if err := l.Settle(id, nil, time.Second); err != nil {
			t.Fatal(err)
		}
		if got := tokens(l); got != 150 {
			t.Errorf("without usage the whole reservation stays charged: want 150, got %d", got)
		}
		id, _ = l.Reserve(req("A", 2, 0, 100, 50))
		if err := l.Settle(id, &Usage{Input: 40, Output: 10}, time.Second); err != nil {
			t.Fatal(err)
		}
		if got := tokens(l); got != 200 {
			t.Errorf("reported usage replaces the reservation: want 200, got %d", got)
		}
	})

	t.Run("failed_retry_stays_charged", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 10000}, roomy)
		id0, _ := l.Reserve(req("A", 1, 0, 100, 50))
		l.Settle(id0, nil, time.Second) // timed out, no usage
		id1, _ := l.Reserve(req("A", 1, 1, 100, 50))
		l.Settle(id1, &Usage{Input: 100, Output: 20}, time.Second)
		if got := tokens(l); got != 150+120 {
			t.Errorf("the failed first attempt must stay charged: want 270, got %d", got)
		}
		// Through a session: a 500, then a good reply. Both attempts are charged.
		r := newRig(t, "second", inline(t, "second", "status:500", "final"), Budget{MaxTokens: 100000}, roomy)
		if _, err := r.s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := tokens(r.ledger); got <= 210 || len(r.d.bodies) != 2 {
			t.Errorf("session: charged %d after %d requests", got, len(r.d.bodies))
		}
	})

	t.Run("cancel_stays_charged_after_restart", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "b.jsonl")
		l, err := OpenLedger(path, Budget{MaxTokens: 1000}, roomy, testPrices(t))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.Reserve(req("A", 1, 0, 400, 300)); err != nil {
			t.Fatal(err)
		}
		l.Close() // the command is killed before the response arrives
		l2 := openLedger(t, path, Budget{MaxTokens: 1000}, roomy)
		if got := tokens(l2); got != 700 {
			t.Fatalf("a reservation must survive a restart: want 700, got %d", got)
		}
		if _, err := l2.Reserve(req("A", 1, 0, 200, 200)); !errors.Is(err, ErrBudgetTokens) {
			t.Errorf("restart reset the budget: got %v", err)
		}
	})

	t.Run("torn_last_line_is_dropped", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "b.jsonl")
		l, _ := OpenLedger(path, Budget{MaxTokens: 1000}, roomy, testPrices(t))
		l.Reserve(req("A", 1, 0, 100, 100))
		l.Close()
		f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		f.WriteString(`{"op":"reserve","id":2,"pa`)
		f.Close()
		l2 := openLedger(t, path, Budget{MaxTokens: 1000}, roomy)
		if tokens(l2) != 200 {
			t.Errorf("charged %d", tokens(l2))
		}
		if _, err := l2.Reserve(req("A", 2, 0, 100, 100)); err != nil {
			t.Fatal(err)
		}
		l2.Close()
		l3 := openLedger(t, path, Budget{MaxTokens: 1000}, roomy)
		if tokens(l3) != 400 {
			t.Errorf("after appending past a torn line: %d", tokens(l3))
		}
		bad := filepath.Join(t.TempDir(), "bad.jsonl")
		os.WriteFile(bad, []byte("not json\n{\"op\":\"reserve\"}\n"), 0o600)
		if _, err := OpenLedger(bad, Budget{MaxTokens: 1}, roomy, testPrices(t)); err == nil {
			t.Error("a corrupt ledger was accepted")
		}
	})

	t.Run("negative_usage_keeps_reservation", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "b.jsonl")
		l := openLedger(t, path, Budget{MaxTokens: 10000, MaxMicroUSD: 1 << 40}, roomy)
		id, _ := l.Reserve(req("A", 1, 0, 100, 50))
		if err := l.Settle(id, &Usage{Input: -1000, Output: -1000}, time.Second); err != nil {
			t.Fatal(err)
		}
		if n, usd := l.Charged(); n != 150 || usd <= 0 {
			t.Errorf("negative usage freed the reservation: %d tokens, %d micro-USD", n, usd)
		}
		l.Close()
		if n := tokens(openLedger(t, path, Budget{MaxTokens: 10000}, roomy)); n != 150 {
			t.Errorf("after a restart: %d", n)
		}
	})

	t.Run("invalid_requests_are_refused", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 10000}, roomy)
		for name, mod := range map[string]func(*Request){
			"negative input": func(r *Request) { r.InputTokens = -500 },
			"no pass":        func(r *Request) { r.Pass = "" },
			"no model":       func(r *Request) { r.Model = "" },
			"no provider":    func(r *Request) { r.Provider = "" },
			"round zero":     func(r *Request) { r.Round = 0 },
			"negative retry": func(r *Request) { r.Attempt = -1 },
		} {
			r := req("A", 1, 0, 10, 10)
			mod(&r)
			if _, err := l.Reserve(r); !errors.Is(err, ErrBadRequest) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if tokens(l) != 0 {
			t.Error("an invalid request was charged")
		}
	})

	t.Run("corrupt_records_are_rejected", func(t *testing.T) {
		good := `{"op":"reserve","id":1,"pass":"A","provider":"alpha","model":"model-a-1","round":1,"in":10,"out":10,"micro_usd":0}`
		for name, doc := range map[string]string{
			"reserve with no fields":   `{"op":"reserve"}`,
			"id zero":                  strings.Replace(good, `"id":1`, `"id":0`, 1),
			"id skips":                 strings.Replace(good, `"id":1`, `"id":2`, 1),
			"no pass":                  strings.Replace(good, `"pass":"A",`, ``, 1),
			"negative tokens":          strings.Replace(good, `"in":10`, `"in":-10`, 1),
			"negative cost":            strings.Replace(good, `"micro_usd":0`, `"micro_usd":-1`, 1),
			"duplicate id":             good + "\n" + good,
			"settle of unknown id":     good + "\n" + `{"op":"settle","id":7,"in":0,"out":0,"micro_usd":0}`,
			"settle twice":             good + "\n" + `{"op":"settle","id":1,"in":1,"out":1,"micro_usd":0,"used":true}` + "\n" + `{"op":"settle","id":1,"in":1,"out":1,"micro_usd":0,"used":true}`,
			"settle with negative use": good + "\n" + `{"op":"settle","id":1,"in":-5,"out":1,"micro_usd":0,"used":true}`,
			"settle with negative ms":  good + "\n" + `{"op":"settle","id":1,"in":0,"out":0,"micro_usd":0,"millis":-9}`,
		} {
			p := filepath.Join(t.TempDir(), "b.jsonl")
			os.WriteFile(p, []byte(doc+"\n"), 0o600)
			if _, err := OpenLedger(p, Budget{MaxTokens: 1}, roomy, testPrices(t)); err == nil {
				t.Errorf("%s: accepted", name)
			}
		}
		p := filepath.Join(t.TempDir(), "b.jsonl")
		os.WriteFile(p, []byte(good+"\n"+`{"op":"settle","id":1,"in":3,"out":4,"micro_usd":0,"used":true,"millis":5}`+"\n"), 0o600)
		l, err := OpenLedger(p, Budget{MaxTokens: 1}, roomy, testPrices(t))
		if err != nil || tokens(l) != 7 {
			t.Errorf("a valid ledger: %v", err)
		}
	})

	t.Run("request_cap", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 1 << 30}, Caps{RequestsPerPass: 3, RoundsPerPass: 100, RetriesPerRequest: 2, CritiqueRounds: 100})
		for i := 1; i <= 3; i++ {
			if _, err := l.Reserve(req("A", i, 0, 10, 10)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := l.Reserve(req("A", 4, 0, 10, 10)); !errors.Is(err, ErrRequestCap) {
			t.Errorf("fourth request of pass A: got %v", err)
		}
		if _, err := l.Reserve(req("B", 1, 0, 10, 10)); err != nil {
			t.Errorf("the cap is per pass, pass B was refused: %v", err)
		}
	})

	t.Run("round_cap", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 1 << 30}, Caps{RequestsPerPass: 100, RoundsPerPass: 2, RetriesPerRequest: 2, CritiqueRounds: 1})
		if _, err := l.Reserve(req("A", 2, 0, 10, 10)); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Reserve(req("A", 3, 0, 10, 10)); !errors.Is(err, ErrRoundCap) {
			t.Errorf("round 3 of pass A: got %v", err)
		}
		if _, err := l.Reserve(req("critique", 2, 0, 10, 10)); !errors.Is(err, ErrRoundCap) {
			t.Errorf("round 2 of the critique: got %v", err)
		}
	})

	t.Run("retry_cap", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := l.Reserve(req("A", 1, 2, 10, 10)); err != nil {
			t.Fatalf("the second retry is allowed: %v", err)
		}
		if _, err := l.Reserve(req("A", 1, 3, 10, 10)); !errors.Is(err, ErrRetryCap) {
			t.Errorf("third retry: got %v", err)
		}
	})

	t.Run("output_limit_on_request", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 1 << 30}, roomy)
		if _, err := l.Reserve(req("A", 1, 0, 10, 0)); !errors.Is(err, ErrNoOutputLimit) {
			t.Errorf("a request with no output limit was reserved: %v", err)
		}
		// Both wire formats carry the limit on the request, under their own field name.
		for slot, field := range map[string]string{"first": "max_tokens", "second": "max_completion_tokens"} {
			body, err := adapter(t, slot).Encode(baseTurn())
			var m map[string]any
			if json.Unmarshal(body, &m) != nil || err != nil || m[field] != float64(321) {
				t.Errorf("%s: %s is not on the request: %s", slot, field, body)
			}
		}
	})

	t.Run("usd_by_reservation", func(t *testing.T) {
		// 1 USD per million input tokens, 5 USD per million output tokens, in micro-USD.
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxMicroUSD: 1000}, roomy)
		// 100 in + 100 out = 100 + 500 = 600 micro-USD
		if _, err := l.Reserve(req("A", 1, 0, 100, 100)); err != nil {
			t.Fatal(err)
		}
		if _, usd := l.Charged(); usd != 600 {
			t.Errorf("reserved cost: want 600, got %d", usd)
		}
		if _, err := l.Reserve(req("A", 2, 0, 100, 100)); !errors.Is(err, ErrBudgetUSD) {
			t.Errorf("second request would exceed 1000: got %v", err)
		}
		un := req("A", 2, 0, 1, 1)
		un.Model = "model-without-price"
		if _, err := l.Reserve(un); !errors.Is(err, ErrUnpriced) || Code(err) != 3 {
			t.Errorf("unpriced model under a cost budget: got %v", err)
		}
	})

	// No USD cap does not refuse (docs: refusal only under --max-usd), but a missing
	// price must not total as zero.
	t.Run("unpriced_without_usd_cap_is_not_free", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "b.jsonl")
		l := openLedger(t, path, Budget{MaxTokens: 1 << 30}, roomy)
		_, err := l.Reserve(Request{Provider: "beta", Model: "no-price", Pass: "A", Round: 1, InputTokens: 100, OutputLimit: 100})
		if err != nil {
			t.Fatalf("no USD cap must not refuse an unpriced model: %v", err)
		}
		if _, usd := l.Charged(); usd == 0 {
			t.Fatal("unpriced model with no USD cap was charged 0")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, []byte(`"unpriced":true`)) {
			t.Fatalf("ledger not marked unpriced: %s", b)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if _, usd := openLedger(t, path, Budget{MaxTokens: 1 << 30}, roomy).Charged(); usd == 0 {
			t.Fatal("reopen charged the unpriced model as 0")
		}
	})

	t.Run("minutes", func(t *testing.T) {
		l := openLedger(t, filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 1 << 30, MaxTime: time.Minute}, roomy)
		id, _ := l.Reserve(req("A", 1, 0, 1, 1))
		l.Settle(id, &Usage{Input: 1, Output: 1}, 61*time.Second)
		if _, err := l.Reserve(req("A", 2, 0, 1, 1)); !errors.Is(err, ErrBudgetMinutes) {
			t.Errorf("after 61 seconds of a 1 minute budget: got %v", err)
		}
	})

	// An unsettled reservation already counts toward the time budget, including one
	// left open by a kill and replayed from disk.
	t.Run("open_reservation_counts_elapsed", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "b.jsonl")
		start := time.Now().Add(-2 * time.Minute).UnixMilli()
		line := fmt.Sprintf(`{"op":"reserve","id":1,"pass":"A","provider":"alpha","model":"model-a-1","round":1,"in":1,"out":1,"micro_usd":6,"millis":%d}`+"\n", start)
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		l := openLedger(t, path, Budget{MaxTokens: 1 << 30, MaxTime: time.Minute}, roomy)
		if _, err := l.Reserve(req("A", 2, 0, 1, 1)); !errors.Is(err, ErrBudgetMinutes) {
			t.Fatalf("a reservation open for two minutes against a one minute budget: got %v", err)
		}
		if got := l.timeUsed(time.UnixMilli(start).Add(2 * time.Hour)); got != defaultTimeout {
			t.Fatalf("an orphaned reservation charged %v, want %v", got, defaultTimeout)
		}
		path = filepath.Join(t.TempDir(), "fresh.jsonl")
		l = openLedger(t, path, Budget{MaxTokens: 1 << 30, MaxTime: time.Hour}, roomy)
		before := time.Now().Add(-time.Second).UnixMilli()
		id, err := l.Reserve(req("A", 1, 0, 1, 1))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var rec struct {
			Millis int64 `json:"millis"`
		}
		if json.Unmarshal(bytes.TrimSpace(b), &rec) != nil || rec.Millis < before {
			t.Fatalf("reserve did not record its start: %s", b)
		}
		if err := l.Settle(id, &Usage{Input: 1, Output: 1}, time.Second); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Reserve(req("A", 2, 0, 1, 1)); err != nil {
			t.Fatalf("one settled second inside an hour budget: %v", err)
		}
	})

	t.Run("needs_prices", func(t *testing.T) {
		if _, err := OpenLedger(filepath.Join(t.TempDir(), "b.jsonl"), Budget{MaxTokens: 1}, roomy, nil); err == nil {
			t.Error("a ledger with no price table was opened")
		}
	})

	t.Run("runnable", func(t *testing.T) {
		for _, b := range []Budget{{}, {MaxTime: 30 * time.Minute}} {
			if err := b.CheckRunnable(); !errors.Is(err, ErrNoBudget) || Code(err) != 2 {
				t.Errorf("%+v: got %v", b, err)
			}
		}
		for _, b := range []Budget{{MaxTokens: 1}, {MaxMicroUSD: 1}} {
			if err := b.CheckRunnable(); err != nil {
				t.Errorf("%+v: %v", b, err)
			}
		}
	})
}

func TestPrices(t *testing.T) {
	p := testPrices(t)
	got, err := p.Lookup("alpha", "model-a-1")
	if err != nil || got.Cost(1_000_000, 1_000_000) != 6_000_000 || got.Cost(1, 1) != 6 || got.Cost(0, 0) != 0 {
		t.Errorf("lookup %+v %v", got, err)
	}
	if half := (Price{InputMicroUSDPerMTok: 500_000, OutputMicroUSDPerMTok: 500_000}); half.Cost(1, 0) != 1 || half.Cost(1, 1) != 1 || half.Cost(3, 0) != 2 {
		t.Errorf("a fraction of a micro-USD must round up: %d %d %d", half.Cost(1, 0), half.Cost(1, 1), half.Cost(3, 0))
	}
	if _, err := p.Lookup("alpha", "model-zzz"); !errors.Is(err, ErrUnpriced) {
		t.Errorf("unknown model: %v", err)
	}
	if _, err := p.Lookup("beta", "model-a-1"); !errors.Is(err, ErrUnpriced) {
		t.Errorf("model under another provider: %v", err)
	}
	for name, doc := range map[string]string{
		"no date":     `{"models":[{"provider":"a","model":"m","input_micro_usd_per_mtok":1,"output_micro_usd_per_mtok":1}]}`,
		"bad date":    `{"models":[{"provider":"a","model":"m","input_micro_usd_per_mtok":1,"output_micro_usd_per_mtok":1,"recorded_on":"yesterday"}]}`,
		"zero price":  `{"models":[{"provider":"a","model":"m","input_micro_usd_per_mtok":0,"output_micro_usd_per_mtok":1,"recorded_on":"2026-01-02","source":"https://example.invalid/prices"}]}`,
		"duplicate":   `{"models":[{"provider":"a","model":"m","input_micro_usd_per_mtok":1,"output_micro_usd_per_mtok":1,"recorded_on":"2026-01-02","source":"https://example.invalid/prices"},{"provider":"a","model":"m","input_micro_usd_per_mtok":1,"output_micro_usd_per_mtok":1,"recorded_on":"2026-01-02","source":"https://example.invalid/prices"}]}`,
		"unknown key": `{"models":[],"extra":1}`,
		"not json":    `{`,
		"empty names": `{"models":[{"provider":"","model":"","input_micro_usd_per_mtok":1,"output_micro_usd_per_mtok":1,"recorded_on":"2026-01-02","source":"https://example.invalid/prices"}]}`,
	} {
		if _, err := LoadPrices([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, doc := range map[string]string{
		"second document": `{"models":[]} {"models":[]}`,
		"trailing text":   `{"models":[]} x`,
	} {
		if _, err := LoadPrices([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	d, err := DefaultPrices()
	if err != nil {
		t.Fatalf("the shipped table is invalid: %v", err)
	}
	// One dated, sourced row for each certified provider; a model outside the table stays unpriced.
	seen := map[string]bool{}
	for _, m := range d.Models() {
		seen[m.Provider] = true
		if !strings.HasPrefix(m.Source, "https://") || m.RecordedOn < "2026-10-10" {
			t.Errorf("%s/%s: price row without a source page or date: %+v", m.Provider, m.Model, m)
		}
		if got, err := d.Lookup(m.Provider, m.Model); err != nil || got.Cost(1_000_000, 0) != m.InputMicroUSDPerMTok {
			t.Errorf("%s/%s: %+v %v", m.Provider, m.Model, got, err)
		}
	}
	for _, name := range Providers {
		if !seen[name] {
			t.Errorf("no shipped price for provider %s", name)
		}
	}
	if _, err := d.Lookup(Providers[0], "model-a-1"); !errors.Is(err, ErrUnpriced) {
		t.Errorf("a model outside the table must stay unpriced: %v", err)
	}
}

func TestLedgerTotals(t *testing.T) {
	const reserve = `{"op":"reserve","id":1,"pass":"A","provider":"alpha","model":"model-a-1","round":1,"in":100,"out":50,"micro_usd":300}` + "\n"

	t.Run("matches_charged", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "ledger.jsonl")
		l := openLedger(t, path, Budget{MaxTokens: 100000}, roomy)
		id, err := l.Reserve(req("A", 1, 0, 100, 50))
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Settle(id, &Usage{Input: 80, Output: 20}, time.Second); err != nil {
			t.Fatal(err)
		}
		// Two more stay reserved: a request in flight is charged, and an unpriced model counts too.
		if _, err := l.Reserve(req("B", 1, 0, 10, 10)); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Reserve(Request{Provider: "beta", Model: "m-2", Pass: "critique", Round: 1, InputTokens: 5, OutputLimit: 5}); err != nil {
			t.Fatal(err)
		}
		wantTok, wantUSD := l.Charged()
		tok, usd, models, err := LedgerTotals(path)
		if err != nil || tok != wantTok || usd != wantUSD {
			t.Fatalf("LedgerTotals = %d, %d, %v; Charged = %d, %d", tok, usd, err, wantTok, wantUSD)
		}
		if wantTok == 0 || wantUSD == 0 {
			t.Fatalf("the ledger charged nothing: %d, %d", wantTok, wantUSD)
		}
		want := []ProviderModel{{"alpha", "model-a-1"}, {"beta", "m-2"}}
		if !reflect.DeepEqual(models, want) {
			t.Errorf("models = %v, want %v", models, want)
		}
		// map order is random per call, so one pass can be sorted by chance
		for i := 0; i < 40; i++ {
			if _, _, again, _ := LedgerTotals(path); !reflect.DeepEqual(again, want) {
				t.Fatalf("call %d: models = %v, want sorted %v", i, again, want)
			}
		}
	})

	t.Run("missing_file_creates_nothing", func(t *testing.T) {
		dir := t.TempDir()
		tok, usd, models, err := LedgerTotals(filepath.Join(dir, "ledger.jsonl"))
		if err != nil || tok != 0 || usd != 0 || len(models) != 0 {
			t.Errorf("LedgerTotals = %d, %d, %v, %v", tok, usd, models, err)
		}
		if es, _ := os.ReadDir(dir); len(es) != 0 {
			t.Errorf("a read created %d entries", len(es))
		}
	})

	t.Run("torn_line_left_in_place", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "ledger.jsonl")
		raw := reserve + `{"op":"reserve","id":2,"pass":"A","prov`
		os.WriteFile(path, []byte(raw), 0o600)
		tok, usd, _, err := LedgerTotals(path)
		if err != nil || tok != 150 || usd != 300 {
			t.Errorf("LedgerTotals = %d, %d, %v: the torn line is not skipped", tok, usd, err)
		}
		if got, _ := os.ReadFile(path); string(got) != raw {
			t.Errorf("the ledger was rewritten: %q", got)
		}
	})

	t.Run("corrupt_line_refused", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "ledger.jsonl")
		os.WriteFile(path, []byte(reserve+"not json\n"+reserve), 0o600)
		if _, _, _, err := LedgerTotals(path); err == nil {
			t.Error("a corrupt ledger gave totals")
		}
	})
}
