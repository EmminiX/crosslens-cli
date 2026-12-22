package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/runner"
)

func init() { find("run").handler = runCmd }

// newDoer is the one network seam of the command: the real transport. Only a _test.go file
// replaces it, and no flag or environment variable selects a double.
var newDoer = func() runner.Doer { return runner.NewHTTPDoer() }

// maxRunOutput is the output limit every runner request carries (spec 10.3).
const maxRunOutput = 16000

// runSystem is the one fixed sentence a runner pass is given.
const runSystem = "You may call only the read_span and search tools, and your final reply is the pass envelope JSON."

// critiqueSystem is the one fixed sentence a runner critique is given.
const critiqueSystem = "You may call only the read_span and search tools, every call names the finding it is for, and your final reply is the assessments file submit --critique accepts."

// runCmd is the API runner's command (spec 7.1, 10.3). The refusals come in a fixed order, because
// the order decides the exit code: flags (2), run found (4), budget usable (2), price present
// under --max-usd (3), key present (3), stage (4). Nothing is sent before every one has passed.
func runCmd(p parsed, stdout, stderr io.Writer) int {
	const cmd = "run"
	nPass, nCritique := len(p.flags["pass"]), len(p.flags["critique"])
	if nPass+nCritique != 1 {
		return usage(cmd, stderr, "give exactly one of --pass A|B and --critique")
	}
	pn := "critique"
	if nPass == 1 {
		var bad string
		if pn, bad = passArg(p); bad != "" {
			return usage(cmd, stderr, "%s", bad)
		}
	}
	provider, model := onlyFlag(p, "provider"), onlyFlag(p, "model")
	if !slices.Contains(runner.Providers, provider) {
		return usage(cmd, stderr, "give --provider once, one of %s", strings.Join(runner.Providers, " "))
	}
	if model == "" {
		return usage(cmd, stderr, "give --model once, the provider's model id")
	}
	effort := onlyFlag(p, "effort")
	if _, given := p.flags["effort"]; given && !slices.Contains([]string{"low", "medium", "high"}, effort) {
		return usage(cmd, stderr, "give --effort once, one of low medium high")
	}
	r, l, _, err := openRun(p)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	b := runnerBudget(l.Manifest.Budget)
	if err := b.CheckRunnable(); err != nil {
		return refuse(cmd, asRefusal(err, "the run has no token or cost budget: a time limit alone bounds no spending, set --max-tokens or --max-usd at prepare"), stdout, stderr)
	}
	if b.MaxMicroUSD > 0 {
		prices, err := runner.DefaultPrices()
		if err == nil {
			_, err = prices.Lookup(provider, model)
		}
		if err != nil {
			return refuse(cmd, asRefusal(err, fmt.Sprintf("no recorded price for %s/%s, so --max-usd cannot be enforced", provider, model)), stdout, stderr)
		}
	}
	// The key is named, never printed.
	ad, err := runner.NewAdapter(provider)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	if effort != "" && !runner.SupportsEffort(ad) {
		return refuse(cmd, stateErr(exitInput, "effort-unsupported", "the %s adapter has no effort field, run without --effort", provider), stdout, stderr)
	}
	key := strings.TrimSpace(os.Getenv(ad.KeyEnv()))
	if key == "" {
		return refuse(cmd, stateErr(exitInput, "missing-key", "set %s to your %s key", ad.KeyEnv(), provider), stdout, stderr)
	}
	m := &l.Manifest
	if nCritique == 1 {
		// The critique runs inside one Update, like a pass: the run's lock is held for the whole
		// command (D3), and the receipts the broker issued are committed with the assessments, in
		// the same revision.
		var (
			v     verdict
			limit string
		)
		err = r.Update(cmd, func(tx *state.Tx) error {
			d, err := loadData(tx, m)
			if err != nil {
				return err
			}
			if err := d.mayChange(m); err != nil {
				return err
			}
			prompt, err := critiquePrompt(m, d)
			if err != nil {
				return err
			}
			sc, err := learnedScrubber(m, time.Now())
			if err != nil {
				return err
			}
			red := scrubberRedactor(sc)
			prices, err := runner.DefaultPrices()
			if err != nil {
				return err
			}
			rdir := filepath.Join(r.Dir, "runner") // outside the store's revisions, so recovery keeps it
			if err := os.MkdirAll(rdir, 0o700); err != nil {
				return err
			}
			ledger, err := runner.OpenLedger(filepath.Join(rdir, "ledger.jsonl"), runnerBudget(m.Budget), runner.DefaultCaps, prices)
			if err != nil {
				return err
			}
			store, err := runner.OpenStore(rdir, "critique")
			if err != nil {
				return err
			}
			book := newReceiptBook(d.receipts, time.Now())
			br := runner.NewBroker(newRunSnapshot(m), red, store,
				runner.Binding{Run: m.Run, Snapshot: m.Digest, IssuedTo: "critique"}, book).WithSpans(scrubberSpans(sc)).WithOverlaps(sc.OverlapsSecret)
			// Spec 10.2: provider, endpoint host and the selected byte count, before the first request.
			fmt.Fprintf(stderr, "crosslens %s: the critique goes to %s at %s, at most %d selected bytes can leave the machine\n",
				cmd, ad.Name(), ad.Host(), m.Scope().Selected.Bytes)
			res, err := (&runner.Session{Adapter: ad, Doer: newDoer(), Key: key, Model: model, Pass: "critique",
				Ledger: ledger, Broker: br, Redact: red, System: critiqueSystem, Prompt: prompt,
				MaxOutput: maxRunOutput, Effort: effort}).Run(background())
			if err != nil {
				var e *runner.Error
				if errors.As(err, &e) && e.Code == exitLimit {
					d.st.CritiqueLimit = e.Kind
					limit = e.Kind
					return writeJSON(tx, stateFile, d.st)
				}
				msg := "the provider failed the request, nothing was committed"
				if runner.Code(err) == exitState {
					msg = "an inventory file can no longer be read, nothing was committed"
				}
				return asRefusal(err, msg)
			}
			v, err = acceptCritique(tx, m, d, []byte(extractedOrWhole(res.Text)), book.Added())
			if err != nil {
				return err
			}
			return keepRejected(rdir, "critique", res.Text, v.exit != exitOK, sc)
		})
		if err != nil {
			return refuse(cmd, err, stdout, stderr)
		}
		if limit != "" {
			return refuse(cmd, stateErr(exitLimit, limit, "the critique failed on the %s limit", limit), stdout, stderr)
		}
		return printVerdict(cmd, v, stdout, stderr)
	}
	// The pass runs inside one Update, so the run's lock is held for the whole command and every
	// other command on the run waits for it (D3).
	var (
		v     verdict
		limit string
	)
	err = r.Update(cmd, func(tx *state.Tx) error {
		st, ps, err := openPass(tx, pn, true)
		if err != nil {
			return err
		}
		canaries := map[string]string{}
		if err := readJSON(tx, canariesFile, &canaries); err != nil {
			return err
		}
		if canaries[pn] == "" {
			canaries[pn] = pass.NewCanary()
		}
		// The canary is committed with whatever else this command commits, so the other pass's
		// contamination check sees the token the model was shown.
		if err := writeJSON(tx, canariesFile, canaries); err != nil {
			return err
		}
		sc := m.Scope()
		pin := pass.PacketInput{Run: m.Run, Pass: pn, Lens: m.Lenses[pn], Snapshot: m.Digest, Commit: m.Commit,
			Canary: canaries[pn], SubmitCommand: fmt.Sprintf("crosslens run --run %s --pass %s, the final reply is the envelope JSON", m.Run, pn),
			CoverageMode: m.CoverageMode, SelectedBytes: sc.Selected.Bytes, ExcludedByOperator: sc.ExcludedByOperator.Files, ExcludedByPolicy: sc.ExcludedByPolicy.Files}
		for _, f := range m.Selected {
			pin.Inventory = append(pin.Inventory, pass.InventoryFile{Path: f.Path, Size: f.Size, SHA256: f.SHA256})
		}
		prompt, err := pass.Packet(pin)
		if err != nil {
			return err
		}
		sc2, err := learnedScrubber(m, time.Now())
		if err != nil {
			return err
		}
		red := scrubberRedactor(sc2)
		prices, err := runner.DefaultPrices()
		if err != nil {
			return err
		}
		rdir := filepath.Join(r.Dir, "runner") // outside the store's revisions, so recovery keeps it
		if err := os.MkdirAll(rdir, 0o700); err != nil {
			return err
		}
		ledger, err := runner.OpenLedger(filepath.Join(rdir, "ledger.jsonl"), runnerBudget(m.Budget), runner.DefaultCaps, prices)
		if err != nil {
			return err
		}
		store, err := runner.OpenStore(rdir, pn)
		if err != nil {
			return err
		}
		br := runner.NewBroker(newRunSnapshot(m), red, store,
			runner.Binding{Run: m.Run, Snapshot: m.Digest, IssuedTo: pn}, nil).WithSpans(scrubberSpans(sc2)).WithOverlaps(sc2.OverlapsSecret)
		// Spec 10.2: provider, endpoint host and the selected byte count, before the first request.
		fmt.Fprintf(stderr, "crosslens %s: pass %s goes to %s at %s, at most %d selected bytes can leave the machine\n",
			cmd, pn, ad.Name(), ad.Host(), sc.Selected.Bytes)
		res, err := (&runner.Session{Adapter: ad, Doer: newDoer(), Key: key, Model: model, Pass: pn,
			Ledger: ledger, Broker: br, Redact: red, System: runSystem, Prompt: string(prompt),
			MaxOutput: maxRunOutput, Effort: effort}).Run(background())
		if err != nil {
			var e *runner.Error
			if errors.As(err, &e) && e.Code == exitLimit {
				ps.State, ps.Reason = "failed", e.Kind
				st.Passes[pn] = ps
				limit = e.Kind
				return writeJSON(tx, stateFile, st)
			}
			msg := "the provider failed the request, the pass stays open and nothing was committed"
			if runner.Code(err) == exitState {
				msg = "an inventory file can no longer be read, the pass stays open and nothing was committed"
			}
			return asRefusal(err, msg)
		}
		rec := &pass.RunnerRecord{Provider: ad.Name(), ConfiguredModel: model, ReturnedModel: res.Identity.Returned, Served: br.Observed(), Windows: br.Windows()}
		// Spec 10.3: the reply may wrap its one envelope, in the shapes ExtractEnvelope allows. The
		// contamination check reads the whole reply, so what the wrapper holds is judged too.
		whole := res.Text
		v, err = sealPass(tx, m, pn, []byte(extractedOrWhole(whole)), func() (io.Reader, error) { return strings.NewReader(whole), nil }, rec, true)
		if err != nil {
			return err
		}
		return keepRejected(rdir, pn, res.Text, v.exit != exitOK, sc2)
	})
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	if limit != "" {
		return refuse(cmd, stateErr(exitLimit, limit, "pass %s failed on the %s limit", pn, limit), stdout, stderr)
	}
	return printVerdict(cmd, v, stdout, stderr)
}

// onlyFlag is a flag's value when it was given exactly once, else "".
func onlyFlag(p parsed, name string) string {
	if v := p.flags[name]; len(v) == 1 {
		return v[0]
	}
	return ""
}

// asRefusal gives a runner refusal the shape refuse() understands: it treats any other error as a
// bug, exit 1. An error that is not a runner refusal passes through unchanged.
func asRefusal(err error, msg string) error {
	var e *runner.Error
	if errors.As(err, &e) {
		return stateErr(e.Code, e.Kind, "%s", msg)
	}
	return err
}

// runnerBudget converts the manifest's budget for the ledger, where zero means unset. Every set
// limit stays set: USD is floored to micro-USD but never below 1, time keeps its fractions, and a
// value too large for int64 is clamped instead of wrapping to a negative.
func runnerBudget(b state.Budget) runner.Budget {
	var out runner.Budget
	if b.MaxTokens != nil {
		out.MaxTokens = max(*b.MaxTokens, 1)
	}
	if b.MaxUSD != nil {
		out.MaxMicroUSD = clampInt64(math.Floor(*b.MaxUSD * 1e6))
	}
	if b.MaxMinutes != nil {
		out.MaxTime = time.Duration(clampInt64(*b.MaxMinutes * float64(time.Minute)))
	}
	return out
}

// clampInt64 returns v as an int64 in [1, MaxInt64]. NaN counts as too small.
func clampInt64(v float64) int64 {
	switch {
	case !(v >= 1):
		return 1
	case v >= math.MaxInt64: // float64(MaxInt64) is 2^63, which int64 cannot hold
		return math.MaxInt64
	}
	return int64(v)
}

// rejectedFile is where a pass's rejected final answer is kept, for status to name.
func rejectedFile(dir, pn string) string { return filepath.Join(dir, "rejected-"+pn+".txt") }

// extractedOrWhole is the envelope a reply holds, or the reply itself when it holds none, so the
// pass check names the failure.
func extractedOrWhole(text string) string {
	if e, err := runner.ExtractEnvelope(text); err == nil {
		return e
	}
	return text
}

var jsonEscapes = regexp.MustCompile(`(?:\\u[0-9a-fA-F]{4})+|\\["\\/bfnrt]`)

// keepRejected stores the final answer of a rejected pass, mode 600, so the operator can see why it
// was refused. JSON string escapes are decoded first and the learned scrubber runs on the decoded
// text, so a secret written as \uXXXX is cut out too. A text the scrubber cannot make safe is
// replaced by its size and sha256. The file is written to a fresh temp file and renamed, so a
// symlink in its place is replaced, never followed. A later accepted answer removes the file.
func keepRejected(rdir, pn, text string, rejected bool, sc *redact.Scrubber) error {
	f := rejectedFile(rdir, pn)
	if !rejected {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			// ponytail: log only; returning this rolled the sealed pass back
			fmt.Fprintf(os.Stderr, "crosslens: could not remove %s: %v\n", f, err)
		}
		return nil
	}
	if fi, err := os.Lstat(rdir); err != nil || !fi.IsDir() {
		return fmt.Errorf("the runner state directory is not a plain directory")
	}
	// Decode until nothing changes, so a doubled escape cannot leave an escape layer behind. A text
	// that still changes after the bound is withheld below.
	decoded := text
	for i := 0; i < 8; i++ {
		next := jsonEscapes.ReplaceAllStringFunc(decoded, func(m string) string {
			var s string
			if json.Unmarshal([]byte(`"`+m+`"`), &s) != nil {
				return m
			}
			return s
		})
		if next == decoded {
			break
		}
		decoded = next
	}
	clean, _ := sc.String(decoded)
	if sc.Leaks(clean) || jsonEscapes.MatchString(clean) {
		clean = fmt.Sprintf("answer withheld, it could not be made safe: %d bytes, sha256 %x\n", len(text), sha256.Sum256([]byte(text)))
	}
	tmp, err := os.CreateTemp(rdir, ".rejected-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(clean); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f)
}
