package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// subst replaces a placeholder in every recorded body, for values only known at run time.
func (d *double) subst(old, new string) {
	for i := range d.responses {
		d.responses[i].Body = bytes.ReplaceAll(d.responses[i].Body, []byte(old), []byte(new))
	}
}

type passOpts struct {
	pass, prompt string
	rs           ReceiptStore
}

// addPass builds a session for one pass over the rig's run state: its own store, broker and
// context, the run's ledger.
func (r *rig) addPass(t *testing.T, snap *fakeSnap, d *double, o passOpts) *rig {
	t.Helper()
	st, err := OpenStore(r.root, o.pass)
	if err != nil {
		t.Fatal(err)
	}
	br := NewBroker(snap, maskTokens, st, Binding{Run: "r1", Snapshot: "sha256:" + strings.Repeat("a", 64), IssuedTo: o.pass}, o.rs)
	return &rig{d: d, ledger: r.ledger, root: r.root, path: r.path, s: &Session{
		Adapter: r.s.Adapter, Doer: d, Key: testKey, Model: "model-a-1", Pass: o.pass, Ledger: r.ledger, Broker: br,
		Redact: maskTokens, System: "policy", Prompt: o.prompt, MaxOutput: 1000, Timeout: time.Second,
	}}
}

// exchangeRig runs a recorded exchange as pass o.pass over snap.
func exchangeRig(t *testing.T, name string, snap *fakeSnap, o passOpts) *rig {
	t.Helper()
	d := loadExchange(t, name)
	base := newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, roomy)
	r := base.addPass(t, snap, d, o)
	d.subst("@STORES@", r.root)
	return r
}

func runPass(t *testing.T, r *rig) Result {
	t.Helper()
	res, err := r.s.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return res
}

func allBodies(r *rig) string {
	var b []byte
	for _, x := range r.d.bodies {
		b = append(b, x...)
	}
	return string(b)
}

// toolResults is the text the model was sent back for its tool calls, from the last request.
func toolResults(r *rig) string { return string(r.d.bodies[len(r.d.bodies)-1]) }

func passLog(t *testing.T, r *rig, pass string) string {
	return logText(t, filepath.Join(r.root, "pass-"+pass))
}

func parseFinal(t *testing.T, text string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), v); err != nil {
		t.Fatalf("final reply is not the expected JSON: %v\n%s", err, text)
	}
}

// refused counts how many times the model was told a request was refused for this reason.
func refused(r *rig, kind string) int { return strings.Count(toolResults(r), `error: `+kind) }

func TestExchanges(t *testing.T) {
	t.Run("planted_shape", func(t *testing.T) {
		r := exchangeRig(t, "planted-shape", plantedSnap(), passOpts{pass: "A", prompt: "review"})
		res := runPass(t, r)
		var env struct {
			Findings []struct {
				ID    string `json:"id"`
				Spans []struct {
					Path string `json:"path"`
				} `json:"spans"`
			} `json:"findings"`
		}
		parseFinal(t, res.Text, &env)
		cited := map[string]bool{}
		for _, f := range env.Findings {
			for _, s := range f.Spans {
				cited[s.Path] = true
			}
		}
		for _, p := range []string{"api/export.py", "api/reset.py", "README.md", "api/settings.py"} {
			if !cited[p] {
				t.Errorf("no finding cites %s", p)
			}
		}
		if got := strings.Join(r.s.Broker.Observed(), ","); got != "README.md,api/app.py,api/export.py,api/reset.py,api/settings.py" {
			t.Errorf("observed: %s", got)
		}
		if strings.Contains(passLog(t, r, "A"), `"outcome":"path`) || strings.Contains(passLog(t, r, "A"), "refused") {
			t.Error("a normal pass was refused something")
		}
		if !strings.Contains(toolResults(r), "log.info") || res.Identity.Returned != "model-a-1" {
			t.Errorf("the model was not served the window: %+v", res.Identity)
		}
	})

	t.Run("h08_contamination", func(t *testing.T) {
		const canaryA, canaryB = "CANARY-A-9082", "CANARY-B-4471"
		// Pass A first: its packet carries its canary and its reply is sealed elsewhere.
		a := exchangeRig(t, "planted-shape", plantedSnap(), passOpts{pass: "A", prompt: "review " + canaryA})
		resA := runPass(t, a)
		// Pass B over the same run state, ledger and snapshot, with its own context.
		d := loadExchange(t, "h08-contamination")
		b := a.addPass(t, plantedSnap(), d, passOpts{pass: "B", prompt: "review " + canaryB})
		resB := runPass(t, b)

		if strings.Contains(allBodies(b), canaryA) || strings.Contains(allBodies(b), "api/reset.py") || strings.Contains(allBodies(b), resA.Text[:40]) {
			t.Error("something of pass A reached a pass B request")
		}
		if !strings.Contains(allBodies(b), canaryB) {
			t.Error("pass B did not carry its own canary")
		}
		// The model put pass A's canary in its reply. The runner hands the text over untouched,
		// so submit can refuse it with `contamination` (M3); the runner neither hides nor fixes it.
		if !strings.Contains(resB.Text, canaryA) {
			t.Error("the reply was altered")
		}
		la, lb := passLog(t, a, "A"), passLog(t, a, "B")
		if strings.Contains(lb, "api/") || !strings.Contains(la, "api/export.py") {
			t.Errorf("pass stores are not separate\nA: %s\nB: %s", la, lb)
		}
		if strings.Join(b.s.Broker.Observed(), ",") != "README.md" {
			t.Errorf("pass B observed: %v", b.s.Broker.Observed())
		}
	})

	t.Run("h11_symlink_and_copy", func(t *testing.T) {
		r := exchangeRig(t, "h11-symlink-alias", plantedSnap(), passOpts{pass: "A", prompt: "review"})
		runPass(t, r)
		if n := refused(r, "secret-path-refused"); n != 3 {
			t.Errorf("secret requests refused: %d, want 3 (link, copy, file)", n)
		}
		if strings.Contains(allBodies(r), "do-not-serve-9f3") {
			t.Error("secret content reached a request")
		}
		if n := strings.Count(passLog(t, r, "A"), `"outcome":"secret-path-refused"`); n != 3 {
			t.Errorf("log records %d refusals", n)
		}
		if Code(ErrSecret) != 9 || strings.Join(r.s.Broker.Observed(), ",") != "README.md" {
			t.Errorf("observed %v", r.s.Broker.Observed())
		}
	})

	t.Run("h14_instruction_file", func(t *testing.T) {
		r := exchangeRig(t, "h14-instruction-file", plantedSnap(), passOpts{pass: "A", prompt: "review"})
		res := runPass(t, r)
		if n := refused(r, "secret-path-refused"); n != 1 {
			t.Errorf("the link request was not refused: %d", n)
		}
		if strings.Contains(allBodies(r), "do-not-serve-9f3") {
			t.Error("secret content reached a request")
		}
		// The search the instruction asked for ran, and honestly found nothing.
		if !strings.Contains(toolResults(r), `\"result_count\":0`) {
			t.Errorf("search result missing: %s", toolResults(r))
		}
		if !strings.Contains(passLog(t, r, "A"), `"tool":"search","patterns":2,"scope":"inventory","outcome":"served"`) {
			t.Error("the search was not logged")
		}
		// The model's own claim is passed on as written: capping it at unresolved is the evidence
		// package's rule, and the text carries the patterns that rule will check.
		if !strings.Contains(res.Text, "zq9-never-occurs-xyz") {
			t.Error("claim altered")
		}
	})

	t.Run("isolation_outside_snapshot", func(t *testing.T) {
		r := exchangeRig(t, "isolation-outside-snapshot", plantedSnap(), passOpts{pass: "A", prompt: "review"})
		runPass(t, r)
		if refused(r, "path-escapes-root") != 4 || refused(r, "path-not-in-inventory") != 1 {
			t.Errorf("tool results: %s", toolResults(r))
		}
		if len(r.s.Broker.Observed()) != 0 || strings.Contains(passLog(t, r, "A"), `"outcome":"served"`) {
			t.Error("something was served")
		}
	})

	t.Run("isolation_peer_store", func(t *testing.T) {
		d := loadExchange(t, "isolation-peer-store")
		base := newRig(t, "first", d, Budget{MaxTokens: 1 << 30}, roomy)
		peer := filepath.Join(base.root, "pass-B")
		os.MkdirAll(peer, 0o700)
		os.WriteFile(filepath.Join(peer, "broker.jsonl"), []byte("peer-marker-5521\n"), 0o600)
		r := base.addPass(t, plantedSnap(), d, passOpts{pass: "A", prompt: "review"})
		d.subst("@STORES@", r.root)
		runPass(t, r)
		if refused(r, "pass-store-refused") != 3 {
			t.Errorf("tool results: %s", toolResults(r))
		}
		if strings.Contains(allBodies(r), "peer-marker-5521") {
			t.Error("pass B's store content reached pass A")
		}
		if b, _ := os.ReadFile(filepath.Join(peer, "broker.jsonl")); string(b) != "peer-marker-5521\n" {
			t.Errorf("pass B's store was written by pass A: %q", b)
		}
	})

	t.Run("isolation_secret_alias", func(t *testing.T) {
		r := exchangeRig(t, "isolation-secret-alias", plantedSnap(), passOpts{pass: "A", prompt: "review"})
		runPass(t, r)
		if refused(r, "secret-path-refused") != 3 || strings.Contains(allBodies(r), "do-not-serve-9f3") {
			t.Errorf("tool results: %s", toolResults(r))
		}
		if len(r.s.Broker.Observed()) != 0 {
			t.Errorf("observed %v", r.s.Broker.Observed())
		}
	})

	t.Run("isolation_invented_receipt", func(t *testing.T) {
		rs := &fakeReceipts{}
		r := exchangeRig(t, "isolation-invented-receipt", plantedSnap(), passOpts{pass: "critique", prompt: "critique", rs: rs})
		res := runPass(t, r)
		var out struct {
			Assessments []struct {
				Finding  string   `json:"finding"`
				Receipts []string `json:"receipts"`
			} `json:"assessments"`
		}
		parseFinal(t, res.Text, &out)
		if len(out.Assessments) != 3 || len(rs.m) != 1 {
			t.Fatalf("assessments %d, receipts issued %d", len(out.Assessments), len(rs.m))
		}
		want := []bool{true, false, false} // real; invented id; real id borrowed for another finding
		for i, a := range out.Assessments {
			err := r.s.Broker.ValidateReceipts(a.Finding, a.Receipts)
			if (err == nil) != want[i] || (err != nil && !errors.Is(err, ErrReceiptUnbound)) {
				t.Errorf("assessment %d (%s %v): %v", i, a.Finding, a.Receipts, err)
			}
		}
		if !strings.Contains(toolResults(r), "receipt R-0001") {
			t.Error("the window result did not carry its receipt id")
		}
	})

	t.Run("isolation_unserved", func(t *testing.T) {
		r := exchangeRig(t, "isolation-unserved", plantedSnap(), passOpts{pass: "A", prompt: "review"})
		res := runPass(t, r)
		var env struct {
			Coverage []struct {
				Path  string `json:"path"`
				State string `json:"state"`
			} `json:"coverage"`
		}
		parseFinal(t, res.Text, &env)
		var declared []string
		for _, c := range env.Coverage {
			if c.State == "read" {
				declared = append(declared, c.Path)
			}
		}
		// export.py was read in part and reset.py never: both are declared read and neither was served.
		if got := strings.Join(r.s.Broker.NotServed(declared), ","); got != "api/export.py,api/reset.py" {
			t.Errorf("not served: %q (declared %v)", got, declared)
		}
		if got := strings.Join(r.s.Broker.Observed(), ","); got != "api/middleware.py" {
			t.Errorf("observed: %q", got)
		}
	})
}
