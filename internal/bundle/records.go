package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The three derived statuses of spec 6.2. A record never stores one.
const (
	StatusVerified        = "verified"
	StatusInstallVerified = "install-verified"
	StatusUnverified      = "unverified"
)

// Record is a compatibility record, either schema. Checks is keyed W1 to W4 or A1 to A4.
type Record struct {
	Schema               string           `json:"schema"`
	Surface              string           `json:"surface"`
	Platform             string           `json:"platform"`
	SurfaceVersion       string           `json:"surface_version"`
	CrosslensVersion     string           `json:"crosslens_version"`
	Date                 string           `json:"date"`
	Run                  string           `json:"run"`
	AuthorRole           string           `json:"author_role"`
	EvidenceReviewerRole string           `json:"evidence_reviewer_role"`
	Evidence             []Evidence       `json:"evidence"`
	Checks               map[string]Check `json:"checks"`
}

// Evidence names one stored file and its SHA-256.
type Evidence struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
}

// Check is one of W1 to W4 or A1 to A4. The counts are present on W4 and A4 only.
type Check struct {
	Passed          bool `json:"passed"`
	PlantedP1       *int `json:"planted_p1"`
	DecoysConfirmed *int `json:"decoys_confirmed"`
}

// ParseRecord reads a record that the schema has already accepted.
func ParseRecord(data []byte) (Record, error) {
	var r Record
	return r, json.Unmarshal(data, &r)
}

// SeriesOf is the major.minor of a version, "0.1" for "0.1.7-dev".
func SeriesOf(version string) string {
	v, ok := ParseVersion(version)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d.%d", v[0], v[1])
}

// independent reports whether the evidence reviewer is named and is not the author's role.
func (r Record) independent() bool {
	rev := strings.ToLower(strings.TrimSpace(r.EvidenceReviewerRole))
	return rev != "" && rev != strings.ToLower(strings.TrimSpace(r.AuthorRole))
}

// Derive is the status of a surface on a platform for one crosslens minor version. A record for
// another minor version is ignored (spec 6.2). The build has already replayed the evidence of every
// record that ships; this reads only the checks and the reviewer rule, and fails closed.
func Derive(records []Record, surface, platform, series string) string {
	st, _ := Applying(records, surface, platform, series)
	return st
}

// Applying is Derive that also returns the record the status comes from, nil when unverified.
func Applying(records []Record, surface, platform, series string) (string, *Record) {
	status, from := StatusUnverified, (*Record)(nil)
	for i, r := range records {
		if r.Surface != surface || r.Platform != platform || SeriesOf(r.CrosslensVersion) != series || !r.independent() || len(r.Evidence) == 0 {
			continue
		}
		first, rest := "W", []string{"W2", "W3", "W4"}
		if r.Schema == "crosslens.compat.api/1" {
			first, rest = "A", []string{"A2", "A3", "A4"}
		}
		if !r.Checks[first+"1"].Passed {
			continue
		}
		all := true
		for _, k := range rest {
			all = all && r.Checks[k].Passed
		}
		if all {
			return StatusVerified, &records[i]
		}
		if r.Schema != "crosslens.compat.api/1" {
			status, from = StatusInstallVerified, &records[i]
		}
	}
	return status, from
}

func asError(err error, target **Error) bool { return errors.As(err, target) }

func versionString(v Version) string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }
