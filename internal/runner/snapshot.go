package runner

// Snapshot is what the broker needs from the snapshot package: the inventory, the raw bytes of
// an inventory path, and the reason a path was excluded. The snapshot package owns the one
// root-confined reader, so the broker never touches the file system itself.
type Snapshot interface {
	// Paths lists the inventory, sorted.
	Paths() []string
	// Read returns the raw bytes of an inventory path.
	Read(path string) ([]byte, error)
	// Excluded returns the exclusion reason of a path that was captured but not selected
	// (secret-path, secret-alias, symlink, symlink-to-secret, symlink-escape, binary, ...),
	// or "" when the path has no exclusion record.
	Excluded(path string) string
}

// Redactor is the sanitisation step of spec section 10.2. It returns the text with each
// high-confidence token replaced by a marker, and the number of replacements. It must keep the
// number of newlines, so served line numbers stay true.
type Redactor func(text []byte) (out []byte, redactions int)

// ServedSpan is one served window, as a receipt records it.
type ServedSpan struct {
	Path       string
	StartLine  int
	EndLine    int
	SHA256     string
	Redactions int
}

// Match is one search hit location. Receipts hold locations, never text.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// Query is an executed search.
type Query struct {
	Patterns []string
	Scope    string
}

// Receipt is the part of a tool observation that the broker produces. The evidence package owns
// the stored form and the ids. Run, Snapshot and IssuedTo are bound by the broker.
type Receipt struct {
	ID          string
	Run         string
	Snapshot    string
	IssuedTo    string
	Finding     string
	Kind        string // "window" or "search"
	Spans       []ServedSpan
	Query       *Query
	ResultCount int
	Matches     []Match
}

// ReceiptStore is the smallest interface the broker needs from the evidence package.
type ReceiptStore interface {
	Issue(Receipt) (id string, err error)
	Lookup(id string) (Receipt, bool)
}

// Binding says what a broker's receipts are valid for.
type Binding struct {
	Run      string
	Snapshot string // "sha256:<digest>"
	IssuedTo string // "A", "B" or "critique"
}
