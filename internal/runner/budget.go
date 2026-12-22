package runner

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Usage is what a provider reported for one response.
type Usage struct{ Input, Output int64 }

// Budget belongs to the run and is set at prepare (spec section 10.3). A zero field is unset.
type Budget struct {
	MaxTokens   int64
	MaxMicroUSD int64
	MaxTime     time.Duration
}

// CheckRunnable refuses a budget the runner cannot use: a time limit alone bounds no spending.
func (b Budget) CheckRunnable() error {
	if b.MaxTokens <= 0 && b.MaxMicroUSD <= 0 {
		return ErrNoBudget
	}
	return nil
}

// Caps are the fixed per-run caps of spec section 10.3. Requests count every request sent for
// a pass, retries included. Rounds count model turns.
type Caps struct {
	RequestsPerPass   int
	RoundsPerPass     int
	RetriesPerRequest int
	CritiqueRounds    int
}

// DefaultCaps are the proposed values; the spec fixes the kinds of cap, not the numbers.
var DefaultCaps = Caps{RequestsPerPass: 600, RoundsPerPass: 500, RetriesPerRequest: 2, CritiqueRounds: 200}

// Request is what is about to be sent: the worst case is reserved before it leaves.
type Request struct {
	Provider, Model, Pass    string
	Round, Attempt           int
	InputTokens, OutputLimit int
}

type record struct {
	Op       string `json:"op"` // "reserve" or "settle"
	ID       int    `json:"id"`
	Pass     string `json:"pass,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Round    int    `json:"round,omitempty"`
	Attempt  int    `json:"attempt,omitempty"`
	In       int64  `json:"in"`
	Out      int64  `json:"out"`
	Micro    int64  `json:"micro_usd"`
	Unpriced bool   `json:"unpriced,omitempty"` // reserve: no price row, and no USD cap to refuse on
	Used     bool   `json:"used,omitempty"`     // settle carried provider usage
	Millis   int64  `json:"millis,omitempty"`   // reserve: unix milli the reservation was written; settle: elapsed ms
}

type charge struct {
	pass, provider, model string
	in, out, micro        int64
	started               int64 // unix milli; 0 when the reserve record did not carry one
	unpriced              bool
}

// Ledger is the run's budget ledger: an append-only file. A reservation is on disk before its
// request is sent, and only a provider-reported usage figure ever lowers it, so a failed,
// cancelled or killed request stays charged and a restart cannot reset the budget.
type Ledger struct {
	mu      sync.Mutex
	f       *os.File
	budget  Budget
	caps    Caps
	prices  *Prices
	charges map[int]*charge
	settled map[int]bool
	nextID  int
	millis  int64
}

func OpenLedger(path string, b Budget, c Caps, p *Prices) (*Ledger, error) {
	if p == nil {
		return nil, errors.New("budget ledger: a price table is required")
	}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	// A last line without its newline was torn by a crash before the request could be sent.
	if whole := completeLines(data); len(whole) != len(data) {
		data = whole
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
	}
	l := &Ledger{budget: b, caps: c, prices: p}
	if err := l.replay(path, data); err != nil {
		return nil, err
	}
	l.f, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return l, nil
}

// completeLines is data up to its last newline.
func completeLines(data []byte) []byte { return data[:bytes.LastIndexByte(data, '\n')+1] }

// replay applies every line of data, which must end at a newline, and refuses a corrupt one.
func (l *Ledger) replay(path string, data []byte) error {
	l.charges, l.settled = map[int]*charge{}, map[int]bool{}
	for n, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var r record
		if err := json.Unmarshal(line, &r); err != nil || !l.valid(r) {
			return fmt.Errorf("budget ledger %s: line %d is corrupt", path, n+1)
		}
		l.apply(r)
	}
	return nil
}

// valid says whether a record can follow the ones already applied: a reservation takes the next
// id and carries its names and non-negative figures, a settlement closes an open reservation once.
func (l *Ledger) valid(r record) bool {
	if r.In < 0 || r.Out < 0 || r.Micro < 0 || r.Millis < 0 {
		return false
	}
	switch r.Op {
	case "reserve":
		return r.ID == l.nextID+1 && r.Pass != "" && r.Provider != "" && r.Model != "" && r.Round >= 1 && r.Attempt >= 0
	case "settle":
		return l.charges[r.ID] != nil && !l.settled[r.ID]
	}
	return false
}

func (l *Ledger) apply(r record) {
	switch r.Op {
	case "reserve":
		// A priced reservation with a positive output limit always costs at least one micro-USD.
		unpriced := r.Unpriced || (r.Out > 0 && r.Micro == 0)
		l.charges[r.ID] = &charge{pass: r.Pass, provider: r.Provider, model: r.Model, in: r.In, out: r.Out, micro: r.Micro, started: r.Millis, unpriced: unpriced}
		l.nextID = max(l.nextID, r.ID)
	case "settle":
		l.settled[r.ID] = true
		if c := l.charges[r.ID]; c != nil && r.Used {
			c.in, c.out, c.micro = r.In, r.Out, r.Micro
		}
		l.millis += r.Millis
	}
}

// timeUsed is settled time plus the age of every reservation still open. A request
// interrupted before settlement can spend at most the CLI request timeout.
// ponytail: wall clock, not the request timeout. Reserve the timeout too if one call
// must be refused before it can run past MaxTime.
func (l *Ledger) timeUsed(now time.Time) time.Duration {
	d := time.Duration(l.millis) * time.Millisecond
	for id, c := range l.charges {
		if l.settled[id] || c.started <= 0 {
			continue
		}
		if e := now.Sub(time.UnixMilli(c.started)); e > 0 {
			d += min(e, defaultTimeout)
		}
	}
	return d
}

func (l *Ledger) write(r record) error {
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if _, err := l.f.Write(append(line, '\n')); err != nil {
		return err
	}
	return l.f.Sync()
}

// Charged returns tokens and micro-USD. microUSD is -1 when any charge has no recorded
// price: that total is not zero, and it is not a sum a caller can print as dollars.
func (l *Ledger) Charged() (tokens, microUSD int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	unpriced := false
	for _, c := range l.charges {
		tokens += c.in + c.out
		microUSD += c.micro
		unpriced = unpriced || c.unpriced
	}
	if unpriced {
		microUSD = -1
	}
	return
}

// Reserve checks every cap and budget against the worst case of the request, writes the
// reservation, and returns its id. A request that does not fit is not recorded and must not be sent.
func (l *Ledger) Reserve(r Request) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rounds := l.caps.RoundsPerPass
	if r.Pass == "critique" {
		rounds = l.caps.CritiqueRounds
	}
	requests, tokens, micro := 0, int64(0), int64(0)
	for _, c := range l.charges {
		tokens += c.in + c.out
		micro += c.micro
		if c.pass == r.Pass {
			requests++
		}
	}
	if r.Pass == "" || r.Provider == "" || r.Model == "" || r.Round < 1 || r.Attempt < 0 || r.InputTokens < 0 {
		return 0, ErrBadRequest
	}
	in, out := int64(r.InputTokens), int64(r.OutputLimit)
	var cost int64
	var unpriced bool
	if price, err := l.prices.Lookup(r.Provider, r.Model); err == nil {
		cost = price.Cost(in, out)
	} else if l.budget.MaxMicroUSD > 0 {
		return 0, err
	} else {
		unpriced = true
	}
	switch {
	case r.OutputLimit <= 0:
		return 0, ErrNoOutputLimit
	case r.Attempt > l.caps.RetriesPerRequest:
		return 0, ErrRetryCap
	case r.Round > rounds:
		return 0, ErrRoundCap
	case requests >= l.caps.RequestsPerPass:
		return 0, ErrRequestCap
	case l.budget.MaxTime > 0 && l.timeUsed(time.Now()) >= l.budget.MaxTime:
		return 0, ErrBudgetMinutes
	case l.budget.MaxTokens > 0 && tokens+in+out > l.budget.MaxTokens:
		return 0, ErrBudgetTokens
	case l.budget.MaxMicroUSD > 0 && micro+cost > l.budget.MaxMicroUSD:
		return 0, ErrBudgetUSD
	}
	id := l.nextID + 1
	rec := record{Op: "reserve", ID: id, Pass: r.Pass, Provider: r.Provider, Model: r.Model, Round: r.Round, Attempt: r.Attempt, In: in, Out: out, Micro: cost, Unpriced: unpriced, Millis: time.Now().UnixMilli()}
	if err := l.write(rec); err != nil {
		return 0, err
	}
	l.apply(rec)
	return id, nil
}

// Settle ends a request. With provider usage the reservation is replaced by it. With none
// (nil), the full reservation stays charged: a failed or unmetered request is never free.
func (l *Ledger) Settle(id int, u *Usage, elapsed time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.charges[id]
	if c == nil || l.settled[id] {
		return fmt.Errorf("settle of unknown or settled reservation %d", id)
	}
	rec := record{Op: "settle", ID: id, Millis: max(elapsed.Milliseconds(), 0)}
	// Provider usage is untrusted: a negative figure would free the reservation, so it counts as none.
	if u != nil && u.Input >= 0 && u.Output >= 0 {
		rec.Used, rec.In, rec.Out = true, u.Input, u.Output
		if price, err := l.prices.Lookup(c.provider, c.model); err == nil {
			rec.Micro = price.Cost(u.Input, u.Output)
		}
	}
	if err := l.write(rec); err != nil {
		return err
	}
	l.apply(rec)
	return nil
}

func (l *Ledger) Close() error { return l.f.Close() }

// ProviderModel names a provider and model that were charged.
type ProviderModel struct{ Provider, Model string }

// LedgerTotals reads a ledger without opening it for writing, by the same record rules as
// OpenLedger. A missing file is zero and is not created; a torn last line is skipped and left
// in place. The models are the distinct pairs that were charged, sorted.
func LedgerTotals(path string) (tokens, microUSD int64, models []ProviderModel, err error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return 0, 0, nil, err
	}
	var l Ledger
	if err := l.replay(path, completeLines(data)); err != nil {
		return 0, 0, nil, err
	}
	for _, c := range l.charges {
		if pm := (ProviderModel{c.provider, c.model}); !slices.Contains(models, pm) {
			models = append(models, pm)
		}
	}
	slices.SortFunc(models, func(a, b ProviderModel) int {
		return cmp.Or(strings.Compare(a.Provider, b.Provider), strings.Compare(a.Model, b.Model))
	})
	tokens, microUSD = l.Charged()
	return tokens, microUSD, models, nil
}
