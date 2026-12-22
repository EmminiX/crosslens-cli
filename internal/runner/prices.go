package runner

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"
)

// Price is the dated price of one certified model, in micro-USD per million tokens. Prices are
// facts from the provider's own page on the recorded date. They are never guessed.
type Price struct {
	Provider              string `json:"provider"`
	Model                 string `json:"model"`
	InputMicroUSDPerMTok  int64  `json:"input_micro_usd_per_mtok"`
	OutputMicroUSDPerMTok int64  `json:"output_micro_usd_per_mtok"`
	RecordedOn            string `json:"recorded_on"`
	Source                string `json:"source"` // the provider page the figures were read from
	Note                  string `json:"note,omitempty"`
}

// Cost is the cost of in input and out output tokens in micro-USD, rounded up so a reservation
// never under-counts.
func (p Price) Cost(in, out int64) int64 {
	return (in*p.InputMicroUSDPerMTok + out*p.OutputMicroUSDPerMTok + 999_999) / 1_000_000
}

type Prices struct{ byKey map[[2]string]Price }

//go:embed prices.json
var shippedPrices []byte

// DefaultPrices loads the table shipped in the binary.
func DefaultPrices() (*Prices, error) { return LoadPrices(shippedPrices) }

func LoadPrices(data []byte) (*Prices, error) {
	var doc struct {
		Models []Price `json:"models"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&doc); err != nil {
		return nil, fmt.Errorf("price table: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("price table: data after the document")
	}
	p := &Prices{byKey: map[[2]string]Price{}}
	for _, m := range doc.Models {
		k := [2]string{m.Provider, m.Model}
		if _, err := time.Parse("2006-01-02", m.RecordedOn); err != nil {
			return nil, fmt.Errorf("price table: %s/%s: recorded_on must be a date", m.Provider, m.Model)
		}
		if m.Source == "" {
			return nil, fmt.Errorf("price table: %s/%s: source page is required", m.Provider, m.Model)
		}
		if m.Provider == "" || m.Model == "" || m.InputMicroUSDPerMTok <= 0 || m.OutputMicroUSDPerMTok <= 0 {
			return nil, fmt.Errorf("price table: %s/%s: names and prices are required", m.Provider, m.Model)
		}
		if _, dup := p.byKey[k]; dup {
			return nil, fmt.Errorf("price table: %s/%s listed twice", m.Provider, m.Model)
		}
		p.byKey[k] = m
	}
	return p, nil
}

// Models lists the table, sorted by provider then model.
func (p *Prices) Models() []Price {
	var out []Price
	for _, m := range p.byKey {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Provider+"/"+out[i].Model < out[j].Provider+"/"+out[j].Model
	})
	return out
}

// Lookup refuses a model with no recorded price (spec section 10.3, exit 3).
func (p *Prices) Lookup(provider, model string) (Price, error) {
	if m, ok := p.byKey[[2]string{provider, model}]; ok {
		return m, nil
	}
	return Price{}, ErrUnpriced
}
