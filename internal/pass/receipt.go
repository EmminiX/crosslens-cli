package pass

// ServedSpan is a span the tool checked or served: a digest and a location, never source text.
type ServedSpan struct {
	Path       string `json:"path"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	SHA256     string `json:"sha256"`
	Redactions int    `json:"redactions"`
}

// Query is the search a receipt records.
type Query struct {
	Patterns []string `json:"patterns"`
	Scope    string   `json:"scope"`
}

// Match is one location of a search hit.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// Receipt is crosslens.receipt/1. It records what the tool did and nothing else (spec 8.2). Query
// and ResultCount are null for a span receipt, and Matches is absent from it.
type Receipt struct {
	Schema      string       `json:"schema"`
	ID          string       `json:"id"`
	Run         string       `json:"run"`
	Snapshot    string       `json:"snapshot"`
	IssuedTo    string       `json:"issued_to"`
	Finding     string       `json:"finding"`
	Kind        string       `json:"kind"`
	ServedSpans []ServedSpan `json:"served_spans"`
	Query       *Query       `json:"query"`
	ResultCount *int         `json:"result_count"`
	Matches     *[]Match     `json:"matches,omitempty"`
	CreatedAt   string       `json:"created_at"`
}
