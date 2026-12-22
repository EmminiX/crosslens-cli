package render

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
)

const (
	unmeasured = "spend not measured and not bounded by crosslens"
	haikuLine  = `{"op":"reserve","id":1,"pass":"A","provider":"anthropic","model":"claude-haiku-5-5","round":1,"in":100,"out":50,"micro_usd":1234567}` + "\n"
	sonnetLine = `{"op":"reserve","id":2,"pass":"A","provider":"anthropic","model":"claude-sonnet-5-5","round":1,"in":10,"out":10,"micro_usd":1}` + "\n"
	unknownRow = `{"op":"reserve","id":1,"pass":"A","provider":"nowhere","model":"no-such-model","round":1,"in":100,"out":50,"micro_usd":0}` + "\n"
	legacyZero = `{"op":"reserve","id":1,"pass":"A","provider":"anthropic","model":"claude-haiku-5-5","round":1,"in":100,"out":50,"micro_usd":0}` + "\n"
)

func ledgerFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ledger.jsonl")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// spendInput has one runner pass "A", and a harness pass "H" when harness is set.
func spendInput(ledger string, runner, harness bool) Input {
	in := Input{LedgerPath: ledger, Passes: map[string]*pass.StoredPass{}, PassStates: map[string]state.PassState{}}
	if runner {
		in.Manifest.Passes = append(in.Manifest.Passes, "A")
		in.Passes["A"] = &pass.StoredPass{Pass: "A", Runner: &pass.RunnerRecord{}}
	}
	if harness {
		in.Manifest.Passes = append(in.Manifest.Passes, "H")
		in.Passes["H"] = &pass.StoredPass{Pass: "H"}
	}
	return in
}

func TestUnpricedLedgerOmitsUSD(t *testing.T) {
	body := `{"op":"reserve","id":1,"pass":"A","provider":"beta","model":"no-price","round":1,"in":100,"out":50,"micro_usd":0,"unpriced":true}` + "\n"
	got := ComputeSpend(spendInput(ledgerFile(t, body), true, false))
	if !got.Measured || got.USD != nil || got.Tokens == nil || *got.Tokens != 150 {
		t.Fatalf("unpriced ledger must not total as USD: %+v", got)
	}
}

func TestComputeSpend(t *testing.T) {
	const priced = "computed from prices recorded on 2026-10-10"
	const unpriced = "tokens measured with incomplete recorded pricing for the models charged"
	legacyMixed := haikuLine + strings.Replace(unknownRow, `"id":1`, `"id":2`, 1)
	tests := []struct {
		name    string
		in      Input
		measure bool
		tokens  int64
		usd     float64
		recDate string // "" means PricesRecorded is nil
		stmt    string
	}{
		{"no_ledger_path", spendInput("", true, false), false, 0, 0, "", unmeasured},
		{"missing_ledger", spendInput(filepath.Join(t.TempDir(), "none.jsonl"), true, false), false, 0, 0, "", unmeasured},
		{"zero_tokens", spendInput(ledgerFile(t, `{"op":"reserve","id":1,"pass":"A","provider":"anthropic","model":"claude-haiku-5-5","round":1,"in":0,"out":0,"micro_usd":0}`+"\n"), true, false), false, 0, 0, "", unmeasured},
		{"runner_priced", spendInput(ledgerFile(t, haikuLine), true, false), true, 150, 1.234567, "2026-10-10", priced},
		{"oldest_price_date_wins", spendInput(ledgerFile(t, haikuLine+sonnetLine), true, false), true, 170, 1.234568, "2026-10-10", priced},
		{"runner_and_harness", spendInput(ledgerFile(t, haikuLine), true, true), true, 150, 1.234567, "2026-10-10", priced + ". Spend for passes submitted through a harness was not measured"},
		{"harness_only", spendInput(ledgerFile(t, haikuLine), false, true), false, 0, 0, "", unmeasured},
		{"unpriced_model", spendInput(ledgerFile(t, unknownRow), true, false), true, 150, 0, "", unpriced},
		{"legacy_mixed_unpriced", spendInput(ledgerFile(t, legacyMixed), true, false), true, 300, 0, "", unpriced},
		{"legacy_unpriced_model_now_has_price", spendInput(ledgerFile(t, legacyZero), true, false), true, 150, 0, "", unpriced},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeSpend(tc.in)
			if got.Statement != tc.stmt || got.Measured != tc.measure {
				t.Fatalf("Statement %q Measured %v, want %q %v", got.Statement, got.Measured, tc.stmt, tc.measure)
			}
			if !tc.measure {
				if got.Tokens != nil || got.USD != nil || got.PricesRecorded != nil {
					t.Fatalf("an unmeasured spend carries figures: %+v", got)
				}
				return
			}
			if got.Tokens == nil || *got.Tokens != tc.tokens {
				t.Fatalf("Tokens %v, want %d", got.Tokens, tc.tokens)
			}
			if tc.recDate == "" {
				if got.USD != nil {
					t.Fatalf("USD %v, want absent", *got.USD)
				}
			} else if got.USD == nil || *got.USD != tc.usd {
				t.Fatalf("USD %v, want %v", got.USD, tc.usd)
			}
			if (tc.recDate == "") != (got.PricesRecorded == nil) || (got.PricesRecorded != nil && *got.PricesRecorded != tc.recDate) {
				t.Fatalf("PricesRecorded %v, want %q", got.PricesRecorded, tc.recDate)
			}
		})
	}
}

// receiptLines renders a report whose one finding cites the given receipts and returns the
// Markdown lines that start with "- Receipt".
func receiptLines(t *testing.T, rcs ...pass.Receipt) []string {
	t.Helper()
	f := h07(t)
	for _, rc := range rcs {
		f.ProofReceipts = append(f.ProofReceipts, rc.ID)
	}
	in := input(t, f, "T1")
	// A receipt the finding does not cite must not render.
	in.Receipts = append([]pass.Receipt{{ID: "uncited", Kind: "default"}}, rcs...)
	var s redact.Scrubber
	var got []string
	for _, l := range strings.Split(Build(in).Markdown(&s), "\n") {
		if strings.HasPrefix(l, "- Receipt") {
			got = append(got, l)
		}
	}
	return got
}

func TestMarkdownReceipts(t *testing.T) {
	n := 7
	tests := []struct {
		name string
		rc   pass.Receipt
		want []string
	}{
		{"window", pass.Receipt{ID: "r1", Kind: "window", ServedSpans: []pass.ServedSpan{{Path: "a/b.go", StartLine: 3, EndLine: 9, Redactions: 2}, {Path: "c.go", StartLine: 1, EndLine: 1}}},
			[]string{"- Receipt r1: window `a/b.go` lines 3 to 9 served, 2 redactions.", "- Receipt r1: window `c.go` lines 1 to 1 served, 0 redactions."}},
		{"search_with_count", pass.Receipt{ID: "r2", Kind: "search", Query: &pass.Query{Patterns: []string{"foo", "bar"}, Scope: "src"}, ResultCount: &n},
			[]string{"- Receipt r2: search for `foo`, `bar` over `src`, 7 matching lines."}},
		{"search_nil_count", pass.Receipt{ID: "r3", Kind: "search", Query: &pass.Query{Patterns: []string{"foo"}, Scope: "src"}},
			[]string{"- Receipt r3: search for `foo` over `src`, 0 matching lines."}},
		{"default_kind", pass.Receipt{ID: "r4", Kind: "other"},
			[]string{"- Receipt r4: the cited span was checked at submit."}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := receiptLines(t, tc.rc); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("receipt lines = %q, want %q", got, tc.want)
			}
		})
	}
}
