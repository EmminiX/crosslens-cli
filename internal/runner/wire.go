package runner

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type ToolDef struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type ToolCall struct {
	ID   string
	Name string
	Args json.RawMessage
}

type ToolResult struct {
	CallID  string
	Content string
	IsError bool
}

// Message is one turn. An assistant turn has Text and Calls, a user turn has Text or Results.
type Message struct {
	Role    string
	Text    string
	Calls   []ToolCall
	Results []ToolResult
}

// Turn is everything one request carries. MaxOutput is the provider's output limit, always set.
type Turn struct {
	Model     string
	System    string
	Messages  []Message
	Tools     []ToolDef
	MaxOutput int
	Effort    string // "" leaves the provider's default; only an adapter with SupportsEffort sends it
}

const (
	StopEnd    = "end"
	StopTools  = "tools"
	StopLength = "length"
)

type Reply struct {
	ModelID string // as returned by the provider, "" when absent
	Text    string
	Calls   []ToolCall
	Usage   *Usage // nil when the provider reported none
	Stop    string
}

// Adapter is one provider's wire format. It does no I/O.
type Adapter interface {
	Name() string
	URL() string
	Host() string
	KeyEnv() string // the environment variable that holds the key
	Header(key string) http.Header
	Encode(Turn) ([]byte, error)
	Decode(body []byte) (Reply, error)
}

// Providers lists the two certified adapters in the order of spec Q6: the first and the second slot.
var Providers = []string{"anthropic", "openai"}

// NewAdapter returns the adapter of a certified provider.
func NewAdapter(name string) (Adapter, error) {
	switch name {
	case Providers[0]:
		return anthropic{}, nil
	case Providers[1]:
		return openai{}, nil
	}
	return nil, fmt.Errorf("unknown provider %q, certified: %s", name, strings.Join(Providers, ", "))
}

// objectArgs checks that tool arguments are one JSON object, whichever wire shape carried them.
func objectArgs(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, fmt.Errorf("tool arguments are not a JSON object")
	}
	return raw, nil
}

// Identity is the model identity of one pass: what the operator configured and what the
// provider returned (spec section 9, rule 5).
type Identity struct {
	Provider   string
	Configured string
	Returned   string
}

const unconfirmed = "model identity declared by the operator, not confirmed by the provider"

func (i Identity) Confirmed() bool { return i.Returned != "" }

// Wording is the fixed identity sentence of the report for this pass. Both ids are printed.
func (i Identity) Wording() string {
	if !i.Confirmed() {
		return unconfirmed
	}
	return fmt.Sprintf("model %s returned by %s, configured as %s", i.Returned, i.Provider, i.Configured)
}

// T3Sentence is the tier sentence of spec section 9 for two runner passes. "Same model" and
// "different models" are judged on the returned ids only, never on what was configured. A missing
// returned id is always stated, also when the providers differ (spec 9 rule 5).
func T3Sentence(a, b Identity) string {
	const base = "Two passes with mechanically isolated capabilities. "
	switch {
	case a.Provider != b.Provider && (!a.Confirmed() || !b.Confirmed()):
		return base + "Different providers. M" + unconfirmed[1:] + "."
	case a.Provider != b.Provider:
		return base + "Different providers."
	case !a.Confirmed() || !b.Confirmed():
		return base + "M" + unconfirmed[1:] + "."
	case a.Returned == b.Returned:
		return base + "Same model."
	}
	return base + "Different models, same provider."
}
