package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/EmminiX/crosslens-cli/internal/pass"
)

// MaxWindowBytes bounds the raw bytes one discovery window may serve, so a single very long line cannot return unbounded repository content despite the line-count cap.
const MaxWindowBytes = 1 << 20

type DiscoveryOutput struct {
	Observation string `json:"observation"`
	Path        string `json:"path"`
	StartLine   int    `json:"start_line"`
	EndLine     int    `json:"end_line"`
	TotalLines  int    `json:"total_lines"`
	Text        string `json:"text"`
	Redactions  int    `json:"redactions"`
	SHA256      string `json:"sha256"`
}

func (s *Server) Discover(pn, path string, start, end int) (DiscoveryOutput, pass.CoverageRecord, error) {
	if pn != "A" && pn != "B" {
		return DiscoveryOutput{}, pass.CoverageRecord{}, refuse("bad-pass", "pass must be A or B")
	}
	raw, ok := s.raw[path]
	if !ok {
		if _, err := s.src.Read(path); err != nil {
			return DiscoveryOutput{}, pass.CoverageRecord{}, err
		}
		return DiscoveryOutput{}, pass.CoverageRecord{}, refuse("not-in-inventory", "not in inventory")
	}
	ls, total := s.lines[path], len(s.lines[path])
	fd := "sha256:" + hex.EncodeToString(sha256Sum(raw))
	if total == 0 {
		if start != 1 {
			return DiscoveryOutput{}, pass.CoverageRecord{}, refuse("empty-start", "start must be 1")
		}
		ed := hex.EncodeToString(sha256Sum(nil))
		return DiscoveryOutput{Observation: "empty file", Path: path, StartLine: 1, TotalLines: 0, SHA256: ed},
			pass.CoverageRecord{Path: path, Digest: fd, StartLine: 1, WindowDigest: ed}, nil
	}
	if end > total {
		end = total
	}
	if start > total {
		return DiscoveryOutput{}, pass.CoverageRecord{}, refuse("start-beyond-eof", "start beyond EOF")
	}
	if start < 1 || end < start {
		return DiscoveryOutput{}, pass.CoverageRecord{}, refuse("range", "invalid range")
	}
	if end-start+1 > MaxWindowLines {
		return DiscoveryOutput{}, pass.CoverageRecord{}, refuse("too-large", "max %d lines", MaxWindowLines)
	}
	var off int
	for _, l := range ls[:start-1] {
		off += len(l)
	}
	var win []byte
	for _, l := range ls[start-1 : end] {
		if len(win)+len(l) > MaxWindowBytes {
			return DiscoveryOutput{}, pass.CoverageRecord{}, refuse("too-large", "max %d bytes per window", MaxWindowBytes)
		}
		win = append(win, l...)
	}
	n := len(win)
	red := 0
	for _, r := range s.regions[path] {
		if off < r.End && r.Start < off+n {
			red++
		}
	}
	text := string(slices.Concat(s.shown[path][start-1 : end]...))
	wd := hex.EncodeToString(sha256Sum(win))
	return DiscoveryOutput{Path: path, StartLine: start, EndLine: end, TotalLines: total, Text: text, Redactions: red, SHA256: wd},
		pass.CoverageRecord{Path: path, Digest: fd, TotalLines: total, StartLine: start, EndLine: end, WindowDigest: wd, Redactions: red}, nil
}

func sha256Sum(b []byte) []byte { s := sha256.Sum256(b); return s[:] }
