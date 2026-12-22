package run

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// File names of the two documents prepare commits as revision 1.
const (
	ManifestFile = "manifest.json"
	StateFile    = "state.json"
)

// Budget is set at prepare and cannot change afterwards (spec section 10.3). A nil field was not set.
type Budget struct {
	MaxTokens  *int64   `json:"max_tokens,omitempty"`
	MaxUSD     *float64 `json:"max_usd,omitempty"`
	MaxMinutes *float64 `json:"max_minutes,omitempty"`
}

// Manifest is what prepare pins: the snapshot with its inventory, and the run's declaration. It
// holds no secret value. It is never rewritten.
type Manifest struct {
	Schema       string            `json:"schema"`
	Tool         string            `json:"tool_version"`
	Run          string            `json:"run"`
	CreatedAt    string            `json:"created_at"`
	Tier         string            `json:"requested_tier"`
	CoverageMode string            `json:"coverage_mode,omitempty"`
	Passes       []string          `json:"passes"`
	Lenses       map[string]string `json:"lenses"`
	Budget       Budget            `json:"budget"`
	Policy       string            `json:"policy_digest"`
	snapshot.Snapshot
}

// Coverage returns the declared coverage mode, including the legacy default.
func (m Manifest) Coverage() string {
	if m.CoverageMode == "" {
		return "declared"
	}
	return m.CoverageMode
}

// PassState is one pass in the run's mutable state.
type PassState struct {
	State string `json:"state"`
	// Reason is why a pass failed. Rejections counts rejected submissions toward the cap, Packets
	// the packets issued, Envelope the SHA-256 of the sealed envelope's bytes.
	Reason     string `json:"reason,omitempty"`
	Rejections int    `json:"rejections,omitempty"`
	Packets    int    `json:"packets_issued,omitempty"`
	Envelope   string `json:"envelope_sha256,omitempty"`
}

// State is the run's mutable state. Later stages add to it through revisions.
type State struct {
	Schema    string               `json:"schema"`
	RunStatus string               `json:"run_status"`
	Passes    map[string]PassState `json:"passes"`
	// Critiques holds the SHA-256 of each critique file accepted, so a byte-identical resubmit is
	// answered without a new revision. WithoutCritique records the operator's explicit downgrade
	// to the T0 rules (spec 7.1). CritiqueLimit is the runner limit kind a critique failed on, so
	// the run reports the ceiling though no pass failed.
	Critiques       []string `json:"critiques,omitempty"`
	WithoutCritique bool     `json:"without_critique,omitempty"`
	CritiqueLimit   string   `json:"critique_limit,omitempty"`
}

// Prepare creates the run: the manifest and the initial state, as revision 1.
func Prepare(stateDir string, m *Manifest) (*Run, error) {
	m.Schema = "crosslens.manifest/1"
	st := State{Schema: "crosslens.state/1", RunStatus: "prepared", Passes: map[string]PassState{}}
	for _, p := range m.Passes {
		st.Passes[p] = PassState{State: "open"}
	}
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	sb, _ := json.MarshalIndent(st, "", "  ")
	return Create(stateDir, m.Run, map[string][]byte{ManifestFile: mb, StateFile: sb})
}

// Loaded is a run as one read sees it.
type Loaded struct {
	Manifest Manifest
	State    State
	Revision int
}

// Roots returns the audited repository's root and git directory as the manifest names them, read
// without taking the lock and without recovery, so a caller can refuse a run directory that sits
// inside the repository before anything is written there. The values are not yet verified: Load
// checks the manifest against its commit line.
func (r *Run) Roots() ([]string, error) {
	f, err := os.Open(filepath.Join(r.Dir, ManifestFile))
	if err != nil {
		return nil, fail(exitState, "state-corrupt", "the run has no readable %s", ManifestFile)
	}
	defer f.Close()
	var m struct {
		Repo   string `json:"repo"`
		GitDir string `json:"git_dir"`
	}
	if err := json.NewDecoder(io.LimitReader(f, 64<<20)).Decode(&m); err != nil || m.Repo == "" || m.GitDir == "" {
		return nil, fail(exitState, "state-corrupt", "%s does not name the audited repository", ManifestFile)
	}
	return []string{m.Repo, m.GitDir}, nil
}

// Load reads and verifies the manifest and the state of a run.
func (r *Run) Load() (Loaded, error) {
	var l Loaded
	err := r.View(func(tx *Tx) error {
		for name, into := range map[string]any{ManifestFile: &l.Manifest, StateFile: &l.State} {
			b, err := tx.Read(name)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(b, into); err != nil {
				return fail(exitState, "state-corrupt", "%s is not valid: %v", name, err)
			}
		}
		l.Revision = tx.Revision()
		return nil
	})
	return l, err
}
