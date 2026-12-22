package pass

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

type CoverageRecord struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	Digest       string `json:"digest"`
	TotalLines   int    `json:"total_lines"`
	StartLine    int    `json:"start_line"`
	EndLine      int    `json:"end_line"`
	WindowDigest string `json:"window_digest"`
	Redactions   int    `json:"redactions"`
}
type CoverageLog struct {
	Schema   string           `json:"schema"`
	Run      string           `json:"run"`
	Snapshot string           `json:"snapshot"`
	Pass     string           `json:"pass"`
	Records  []CoverageRecord `json:"records"`
}

func ParseCoverageLog(raw []byte) (*CoverageLog, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var l CoverageLog
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("coverage log: %w", err)
	}
	if err := dec.Decode(&json.RawMessage{}); err != io.EOF {
		return nil, fmt.Errorf("coverage log: trailing data")
	}
	if l.Schema != "crosslens.coverage-log/1" || l.Run == "" || l.Snapshot == "" || l.Pass == "" {
		return nil, fmt.Errorf("coverage log: bad header")
	}
	if l.Pass != "A" && l.Pass != "B" {
		return nil, fmt.Errorf("coverage log: pass must be A or B")
	}
	return &l, nil
}

func ValidateCoverageLog(log *CoverageLog, run, snap, pass string, inventory []string, files map[string][]byte) []error {
	var errs []error
	for _, c := range []struct{ g, w, m string }{{log.Run, run, "run"}, {log.Snapshot, snap, "snap"}, {log.Pass, pass, "pass"}} {
		if c.g != c.w {
			errs = append(errs, fmt.Errorf("%s mismatch", c.m))
		}
	}
	inv := map[string]bool{}
	for _, p := range inventory {
		inv[p] = true
	}
	for i, r := range log.Records {
		if !inv[r.Path] {
			errs = append(errs, fmt.Errorf("rec %d: not in inv", i))
			continue
		}
		raw := files[r.Path]
		if raw == nil {
			errs = append(errs, fmt.Errorf("rec %d: unavailable", i))
			continue
		}
		if r.Digest != "sha256:"+hex.EncodeToString(sha256Sum(raw)) {
			errs = append(errs, fmt.Errorf("rec %d: digest", i))
		}
		ls := Lines(raw)
		if r.TotalLines != len(ls) {
			errs = append(errs, fmt.Errorf("rec %d: total_lines", i))
			continue
		}
		if r.TotalLines == 0 {
			if r.StartLine != 1 || r.EndLine != 0 || r.WindowDigest != hex.EncodeToString(sha256Sum(nil)) {
				errs = append(errs, fmt.Errorf("rec %d: empty", i))
			}
			continue
		}
		if r.StartLine < 1 || r.EndLine < r.StartLine || r.EndLine > r.TotalLines {
			errs = append(errs, fmt.Errorf("rec %d: range", i))
			continue
		}
		var win []byte
		for _, l := range ls[r.StartLine-1 : r.EndLine] {
			win = append(win, l...)
		}
		if r.WindowDigest != hex.EncodeToString(sha256Sum(win)) {
			errs = append(errs, fmt.Errorf("rec %d: win digest", i))
		}
	}
	return errs
}

func CoverageUnion(log *CoverageLog, path string) [][2]int {
	var ivs [][2]int
	for _, r := range log.Records {
		if r.Path == path {
			ivs = append(ivs, [2]int{r.StartLine, r.EndLine})
		}
	}
	if len(ivs) == 0 {
		return nil
	}
	sort.Slice(ivs, func(i, j int) bool { return ivs[i][0] < ivs[j][0] })
	m := [][2]int{ivs[0]}
	for _, iv := range ivs[1:] {
		l := &m[len(m)-1]
		if iv[0] <= l[1]+1 {
			if iv[1] > l[1] {
				l[1] = iv[1]
			}
		} else {
			m = append(m, iv)
		}
	}
	return m
}

func CoverageFull(log *CoverageLog, path string, totalLines int) bool {
	if totalLines == 0 {
		for _, r := range log.Records {
			if r.Path == path {
				return true
			}
		}
		return false
	}
	u := CoverageUnion(log, path)
	if len(u) == 0 || u[0][0] != 1 || u[len(u)-1][1] != totalLines {
		return false
	}
	for i := 1; i < len(u); i++ {
		if u[i][0] > u[i-1][1]+1 {
			return false
		}
	}
	return true
}

func sha256Sum(b []byte) []byte { s := sha256.Sum256(b); return s[:] }
