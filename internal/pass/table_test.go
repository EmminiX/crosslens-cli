package pass

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/redact"
)

// Lines: "splits raw bytes at \n and keeps every other byte, so a span is the exact bytes of the
// file. A final newline does not start another line."
func TestLinesTable(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []byte
		want [][]byte
	}{
		{"normal", []byte("one\ntwo\n"), [][]byte{[]byte("one\n"), []byte("two\n")}},
		{"empty", []byte{}, nil},
		{"no_trailing_newline", []byte("one\ntwo"), [][]byte{[]byte("one\n"), []byte("two")}},
		{"single_line", []byte("one\n"), [][]byte{[]byte("one\n")}},
		{"only_newline", []byte("\n"), [][]byte{[]byte("\n")}},
		{"boundary_multiple_newlines", []byte("\n\n"), [][]byte{[]byte("\n"), []byte("\n")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Lines(c.in); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Lines(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// NormalisePath: "uses forward slashes and Unicode NFC."
func TestNormalisePathTable(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"normal", "svc/a.py", "svc/a.py"},
		{"empty", "", ""},
		{"backslashes", `svc\sub\file.go`, "svc/sub/file.go"},
		{"unicode_nfc", "cafe\u0301.py", "caf\u00e9.py"},
		{"boundary_mixed", "pkg\\cafe\u0301\\test.go", "pkg/caf\u00e9/test.go"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := NormalisePath(c.in); got != c.want {
				t.Errorf("NormalisePath(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// NormaliseAnchor: "trims the anchor and collapses each inner run of white space to one space."
func TestNormaliseAnchorTable(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"normal", "record = models.get(x)", "record = models.get(x)"},
		{"empty", "", ""},
		{"whitespace_trimmed", "  record = x  ", "record = x"},
		{"inner_whitespace_collapsed", "record \t\n = \t models.get(x)", "record = models.get(x)"},
		{"unicode_nfc", "cafe\u0301 = 1", "caf\u00e9 = 1"},
		{"boundary_all_whitespace", " \t\r\n ", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := NormaliseAnchor(c.in); got != c.want {
				t.Errorf("NormaliseAnchor(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// Fingerprint: "SHA-256 over control family, the normalised path of the first span and its
// normalised anchor (spec 8.2 and 8.5)."
func TestFingerprintTable(t *testing.T) {
	base := Fingerprint("authorization", "svc/objects.py", "record = x")
	for _, c := range []struct {
		name, family, path, anchor string
		wantSame                   bool
	}{
		{"identical", "authorization", "svc/objects.py", "record = x", true},
		{"anchor_whitespace", "authorization", "svc/objects.py", "  record   =   x  ", true},
		{"path_separator", "authorization", `svc\objects.py`, "record = x", true},
		{"different_path", "authorization", "svc/cafe\u0301.py", "record = x", false}, // base path is svc/objects.py
		{"different_family", "injection", "svc/objects.py", "record = x", false},
		{"different_anchor", "authorization", "svc/objects.py", "record = y", false},
		{"boundary_empty", "", "", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Fingerprint(c.family, c.path, c.anchor)
			if (got == base) != c.wantSame {
				t.Errorf("Fingerprint(%s, %s, %s) = %s, wantSame %v against base %s", c.family, c.path, c.anchor, got, c.wantSame, base)
			}
		})
	}
	// NFC invariance on identical path parts
	if f1, f2 := Fingerprint("auth", "cafe\u0301.py", "x"), Fingerprint("auth", "caf\u00e9.py", "x"); f1 != f2 {
		t.Errorf("NFC path invariance failed: %s != %s", f1, f2)
	}
}

// NewCanary: "returns a fresh canary token. It identifies one pass"
func TestNewCanaryTable(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 5; i++ {
		c := NewCanary()
		if !strings.HasPrefix(c, "CANARY-") {
			t.Errorf("canary %q missing prefix", c)
		}
		if len(c) != 31 {
			t.Errorf("canary %q len %d, want 31", c, len(c))
		}
		if seen[c] {
			t.Errorf("canary %q repeated", c)
		}
		seen[c] = true
	}
}

// PathError: "the refusal for an inventory path that holds a token shape"
func TestPathErrorTable(t *testing.T) {
	for _, c := range []struct {
		name     string
		count    int
		wantExit int
		wantCode string
	}{
		{"one_path", 1, 3, "path-redacted"},
		{"multiple_paths", 5, 3, "path-redacted"},
		{"boundary_zero", 0, 3, "path-redacted"},
	} {
		t.Run(c.name, func(t *testing.T) {
			pe := &PathError{Count: c.count}
			if pe.ExitCode() != c.wantExit || pe.ErrCode() != c.wantCode {
				t.Errorf("PathError{%d}: exit %d code %s", c.count, pe.ExitCode(), pe.ErrCode())
			}
			wantMsg := fmt.Sprintf("%d selected path(s)", c.count)
			if !strings.Contains(pe.Error(), wantMsg) {
				t.Errorf("PathError.Error() = %q, want %q", pe.Error(), wantMsg)
			}
		})
	}
}

// ParseCoverageLog: strict decode, schema must be crosslens.coverage-log/1, pass must be A or B.
func TestParseCoverageLogTable(t *testing.T) {
	for _, c := range []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"valid_pass_A", `{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"A"}`, false},
		{"valid_pass_B", `{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"B"}`, false},
		{"empty", ``, true},
		{"trailing_data", `{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"A"} {}`, true},
		{"unknown_field", `{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"A","x":1}`, true},
		{"invalid_pass", `{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"C"}`, true},
		{"bad_schema", `{"schema":"other/1","run":"r","snapshot":"s","pass":"A"}`, true},
		{"boundary_missing_run", `{"schema":"crosslens.coverage-log/1","run":"","snapshot":"s","pass":"A"}`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseCoverageLog([]byte(c.raw))
			if (err != nil) != c.wantErr {
				t.Errorf("ParseCoverageLog(%q) err = %v, wantErr %v", c.raw, err, c.wantErr)
			}
		})
	}
}

// CoverageUnion: merges overlapping or adjacent intervals [StartLine, EndLine] for path.
func TestCoverageUnionTable(t *testing.T) {
	mkLog := func(rs ...CoverageRecord) *CoverageLog {
		return &CoverageLog{Schema: "crosslens.coverage-log/1", Run: "r", Snapshot: "s", Pass: "A", Records: rs}
	}
	for _, c := range []struct {
		name string
		log  *CoverageLog
		path string
		want [][2]int
	}{
		{"normal_disjoint", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 2}, CoverageRecord{Path: "a.py", StartLine: 5, EndLine: 6}), "a.py", [][2]int{{1, 2}, {5, 6}}},
		{"overlapping", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 5}, CoverageRecord{Path: "a.py", StartLine: 3, EndLine: 8}), "a.py", [][2]int{{1, 8}}},
		{"adjacent", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 3}, CoverageRecord{Path: "a.py", StartLine: 4, EndLine: 6}), "a.py", [][2]int{{1, 6}}},
		{"contained", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 10}, CoverageRecord{Path: "a.py", StartLine: 2, EndLine: 5}), "a.py", [][2]int{{1, 10}}},
		{"other_path_ignored", mkLog(CoverageRecord{Path: "b.py", StartLine: 1, EndLine: 5}), "a.py", nil},
		{"empty_records", mkLog(), "a.py", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := CoverageUnion(c.log, c.path); !reflect.DeepEqual(got, c.want) {
				t.Errorf("CoverageUnion = %v, want %v", got, c.want)
			}
		})
	}
}

// CoverageFull: reports whether log fully covers [1, totalLines] for path without gaps.
func TestCoverageFullTable(t *testing.T) {
	mkLog := func(rs ...CoverageRecord) *CoverageLog {
		return &CoverageLog{Schema: "crosslens.coverage-log/1", Run: "r", Snapshot: "s", Pass: "A", Records: rs}
	}
	for _, c := range []struct {
		name       string
		log        *CoverageLog
		path       string
		totalLines int
		want       bool
	}{
		{"full_single", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 10}), "a.py", 10, true},
		{"full_adjacent", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 4}, CoverageRecord{Path: "a.py", StartLine: 5, EndLine: 10}), "a.py", 10, true},
		{"gap", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 4}, CoverageRecord{Path: "a.py", StartLine: 6, EndLine: 10}), "a.py", 10, false},
		{"start_gap", mkLog(CoverageRecord{Path: "a.py", StartLine: 2, EndLine: 10}), "a.py", 10, false},
		{"end_gap", mkLog(CoverageRecord{Path: "a.py", StartLine: 1, EndLine: 9}), "a.py", 10, false},
		{"zero_lines_present", mkLog(CoverageRecord{Path: "empty.py", StartLine: 1, EndLine: 0}), "empty.py", 0, true},
		{"zero_lines_absent", mkLog(), "empty.py", 0, false},
		{"empty_records_nonzero", mkLog(), "a.py", 10, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := CoverageFull(c.log, c.path, c.totalLines); got != c.want {
				t.Errorf("CoverageFull(%s, %d) = %v, want %v", c.path, c.totalLines, got, c.want)
			}
		})
	}
}

// Search: "runs the fixed-string search of spec 8.4 over the raw bytes of the scope, which is
// inventory or a path prefix. The count is the number of lines holding at least one pattern."
func TestSearchTable(t *testing.T) {
	files := map[string][]string{
		"svc/a.py":    {"def foo():\n", "    return 1\n"},
		"svc/b.py":    {"def bar():\n", "    return 2\n"},
		"cmd/main.go": {"package main\n"},
	}
	loadFile := func(p string) ([][]byte, []redact.Region, error) {
		lines, ok := files[p]
		if !ok {
			return nil, nil, fmt.Errorf("file not found: %s", p)
		}
		var ls [][]byte
		for _, l := range lines {
			ls = append(ls, []byte(l))
		}
		return ls, nil, nil
	}
	inventory := []string{"cmd/main.go", "svc/a.py", "svc/b.py"}

	for _, c := range []struct {
		name      string
		patterns  []string
		scope     string
		wantCount int
		wantErr   bool
	}{
		{"inventory_scope", []string{"def"}, "inventory", 2, false},
		{"directory_scope", []string{"def"}, "svc", 2, false},
		{"directory_scope_trailing_slash", []string{"def"}, "svc/", 2, false},
		{"single_file_scope", []string{"def"}, "svc/a.py", 1, false},
		{"out_of_scope", []string{"def"}, "cmd", 0, false},
		{"no_match", []string{"nomatch"}, "inventory", 0, false},
		{"pattern_with_newline", []string{"def\n"}, "inventory", 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			count, _, err := Search(inventory, c.patterns, c.scope, loadFile)
			if (err != nil) != c.wantErr {
				t.Fatalf("Search err = %v, wantErr %v", err, c.wantErr)
			}
			if !c.wantErr && count != c.wantCount {
				t.Errorf("Search count = %d, want %d", count, c.wantCount)
			}
		})
	}
}

// ContaminatedReader: "streams r in chunks and reports whether it holds the other pass's canary or
// one of its ids."
func TestContaminatedReaderTable(t *testing.T) {
	other := &Other{Canary: "CANARY-0123456789ab", FindingIDs: []string{"A-0001"}, ReceiptIDs: []string{"R-0001"}}
	for _, c := range []struct {
		name    string
		doc     string
		other   *Other
		wantHit bool
	}{
		{"clean", "clean stream with ordinary text", other, false},
		{"canary", "text with CANARY-0123456789ab token", other, true},
		{"finding_id", "text mentioning A-0001 in finding", other, true},
		{"receipt_id", "proof R-0001 confirmed", other, true},
		{"boundary_word_not_token", "text mentioning XA-0001 is clean", other, false},
		{"boundary_empty", "", other, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			hit, err := ContaminatedReader(strings.NewReader(c.doc), c.other)
			if err != nil {
				t.Fatalf("ContaminatedReader err = %v", err)
			}
			if hit != c.wantHit {
				t.Errorf("ContaminatedReader = %v, want %v", hit, c.wantHit)
			}
		})
	}
}
