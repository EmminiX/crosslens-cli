package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/EmminiX/crosslens-cli/internal/schema"
)

// Score is the part of the scoring tool's output that a record claims (spec 6.2, check 2).
type Score struct {
	PlantedP1       int      `json:"planted_p1"`
	PlantedP1Total  int      `json:"planted_p1_total"`
	DecoysConfirmed int      `json:"decoys_confirmed"`
	Problems        []string `json:"problems"`
}

// Scorer runs the scoring tool on a stored report against the oracle.
type Scorer func(report []byte) (Score, error)

const maxEvidenceBytes = 16 << 20

// VerifyRecord applies the four build checks of spec 6.2 to one record file and returns every
// problem, each starting with a stable code. root is the repository root, where the record's
// evidence paths resolve; os.Root keeps a link in the evidence tree from leaving it. file is the
// record's path relative to the records directory, for the name rule.
func VerifyRecord(root *os.Root, file string, data []byte, score Scorer) []string {
	errs, err := schema.ValidateRecord(data)
	if err != nil {
		return []string{"internal: " + err.Error()}
	}
	if len(errs) > 0 {
		return []string{fmt.Sprintf("record-schema: %s breaks its schema: %v", file, errs)}
	}
	r, err := ParseRecord(data)
	if err != nil {
		return []string{"record-schema: " + err.Error()}
	}
	var out []string
	add := func(code, format string, a ...any) { out = append(out, code+": "+file+": "+fmt.Sprintf(format, a...)) }
	if want := r.Surface + "-" + r.Platform + ".json"; file != want {
		add("record-name", "file name must be %s", want)
	}
	if !r.independent() {
		add("reviewer", "the evidence reviewer role %q is missing or equals the author role %q", r.EvidenceReviewerRole, r.AuthorRole)
	}

	// Check 1: every evidence digest, recomputed from the stored file.
	dir := "compat/evidence/" + r.Surface + "-" + r.Platform + "/"
	files := map[string][]byte{} // by kind
	for _, e := range r.Evidence {
		if !strings.HasPrefix(e.Path, dir) || path.Clean(e.Path) != e.Path {
			add("evidence-path", "%s is not directly under %s", e.Path, dir)
			continue
		}
		b, err := readEvidence(root, e.Path)
		if err != nil {
			add("evidence-missing", "%s: %v", e.Path, err)
			continue
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != e.SHA256 {
			add("evidence-digest", "%s does not match its recorded sha256", e.Path)
			continue
		}
		files[e.Kind] = b
	}

	// Checks 2 and 3 apply to the live checks: W3 and W4 of a harness, A4 of the API.
	last := r.Checks["W4"]
	if r.Schema == "crosslens.compat.api/1" {
		last = r.Checks["A4"]
	}
	report, hasReport := files["report"]
	if hasReport {
		if errs, err := schema.ValidateReport(report); err != nil || len(errs) > 0 {
			add("report-schema", "the stored report does not validate: %v %v", errs, err)
		}
		s, err := score(report)
		switch {
		case err != nil:
			add("score-mismatch", "the scoring tool could not score the stored report: %v", err)
		case last.PlantedP1 == nil || last.DecoysConfirmed == nil:
			add("score-mismatch", "the record has no planted_p1 and decoys_confirmed to compare")
		default:
			if s.PlantedP1 != *last.PlantedP1 || s.DecoysConfirmed != *last.DecoysConfirmed {
				add("score-mismatch", "the stored report scores planted_p1 %d and decoys_confirmed %d, the record claims %d and %d",
					s.PlantedP1, s.DecoysConfirmed, *last.PlantedP1, *last.DecoysConfirmed)
			}
			if want := len(s.Problems) == 0 && s.PlantedP1 == s.PlantedP1Total && s.DecoysConfirmed == 0; last.Passed != want {
				add("score-mismatch", "the record says passed=%v, the scoring tool says %v", last.Passed, want)
			}
			if so, ok := files["scorer-output"]; ok {
				var stored Score
				if json.Unmarshal(so, &stored) != nil || stored.PlantedP1 != s.PlantedP1 || stored.DecoysConfirmed != s.DecoysConfirmed {
					add("score-mismatch", "the stored scorer output differs from a fresh run")
				}
			}
		}
	} else if last.Passed {
		add("score-mismatch", "the record claims the scoring check passed and stores no report")
	}
	if tr, ok := files["transcript"]; ok && hasReport {
		var rep struct {
			Run string `json:"run"`
		}
		if json.Unmarshal(report, &rep) != nil || rep.Run != r.Run {
			add("run-id", "the stored report is for run %q, the record names %q", rep.Run, r.Run)
		}
		if !runInText(tr, r.Run) {
			add("run-id", "the run id %q does not appear in the transcript", r.Run)
		}
	} else if last.Passed {
		add("run-id", "the record claims the live checks passed and stores no transcript and report to tie to one run")
	}
	return out
}

func runInText(text []byte, run string) bool {
	return regexp.MustCompile(`(^|[^A-Za-z0-9._-])` + regexp.QuoteMeta(run) + `($|[^A-Za-z0-9._-])`).Match(text)
}

func readEvidence(root *os.Root, p string) ([]byte, error) {
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxEvidenceBytes+1))
	if err == nil && len(b) > maxEvidenceBytes {
		err = fmt.Errorf("larger than %d bytes", maxEvidenceBytes)
	}
	return b, err
}
