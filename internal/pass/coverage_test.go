package pass_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
)

func s256(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestCoverageCore(t *testing.T) {
	run, snap := "run-1", "sha256:"+strings.Repeat("a", 64)
	inv := []string{"a.py", "b.py", "empty.py"}
	files := map[string][]byte{"a.py": []byte("line1\nline2\nline3\n"), "b.py": []byte("x\n"), "empty.py": {}}
	mk := func(rid, pid string, rs []pass.CoverageRecord) *pass.CoverageLog {
		return &pass.CoverageLog{Schema: "crosslens.coverage-log/1", Run: rid, Snapshot: snap, Pass: pid, Records: rs}
	}

	t.Run("gap", func(t *testing.T) {
		log := mk(run, "A", []pass.CoverageRecord{
			{ID: "C-A-0001", Path: "a.py", Digest: "sha256:" + s256(files["a.py"]), TotalLines: 3, StartLine: 1, EndLine: 1, WindowDigest: s256([]byte("line1\n")), Redactions: 0},
			{ID: "C-A-0002", Path: "a.py", Digest: "sha256:" + s256(files["a.py"]), TotalLines: 3, StartLine: 3, EndLine: 3, WindowDigest: s256([]byte("line3\n")), Redactions: 0},
		})
		if pass.CoverageFull(log, "a.py", 3) {
			t.Error("gap: not full")
		}
		if u := pass.CoverageUnion(log, "a.py"); len(u) != 2 || u[0] != [2]int{1, 1} || u[1] != [2]int{3, 3} {
			t.Errorf("gap union: %v", u)
		}
	})

	t.Run("overlap", func(t *testing.T) {
		log := mk(run, "A", []pass.CoverageRecord{
			{ID: "C-A-0001", Path: "a.py", Digest: "sha256:" + s256(files["a.py"]), TotalLines: 3, StartLine: 1, EndLine: 2, WindowDigest: s256([]byte("line1\nline2\n")), Redactions: 0},
			{ID: "C-A-0002", Path: "a.py", Digest: "sha256:" + s256(files["a.py"]), TotalLines: 3, StartLine: 2, EndLine: 3, WindowDigest: s256([]byte("line2\nline3\n")), Redactions: 0},
		})
		if len(pass.CoverageUnion(log, "a.py")) != 1 || !pass.CoverageFull(log, "a.py", 3) {
			t.Error("overlap")
		}
	})

	t.Run("wrong_binding", func(t *testing.T) {
		for _, tc := range []struct{ rid, sid, pid, want string }{
			{"run-9", snap, "A", "run"},
			{run, "sha256:" + strings.Repeat("b", 64), "A", "snap"},
			{run, snap, "B", "pass"},
		} {
			if errs := pass.ValidateCoverageLog(&pass.CoverageLog{Schema: "crosslens.coverage-log/1", Run: tc.rid, Snapshot: tc.sid, Pass: tc.pid}, run, snap, "A", inv, files); len(errs) != 1 || !strings.Contains(errs[0].Error(), tc.want) {
				t.Errorf("%s: %v", tc.want, errs)
			}
		}
	})

	t.Run("parse_strict", func(t *testing.T) {
		for _, raw := range []string{
			`{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"A","extra":1}`,
			`{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"A"} {}`,
		} {
			if _, err := pass.ParseCoverageLog([]byte(raw)); err == nil {
				t.Errorf("accepted %s", raw)
			}
		}
	})

	t.Run("bad_digest", func(t *testing.T) {
		log := mk(run, "A", []pass.CoverageRecord{
			{ID: "C-A-0001", Path: "a.py", Digest: "sha256:" + strings.Repeat("ff", 32), TotalLines: 3, StartLine: 1, EndLine: 3, WindowDigest: s256(files["a.py"]), Redactions: 0},
		})
		if errs := pass.ValidateCoverageLog(log, run, snap, "A", inv, files); len(errs) != 1 || !strings.Contains(errs[0].Error(), "digest") {
			t.Errorf("bad_digest: %v", errs)
		}
	})

	t.Run("empty", func(t *testing.T) {
		log := mk(run, "B", []pass.CoverageRecord{
			{ID: "C-B-0001", Path: "empty.py", Digest: "sha256:" + s256(files["empty.py"]), TotalLines: 0, StartLine: 1, EndLine: 0, WindowDigest: s256(nil), Redactions: 0},
		})
		if !pass.CoverageFull(log, "empty.py", 0) || len(pass.ValidateCoverageLog(log, run, snap, "B", inv, files)) != 0 {
			t.Error("empty")
		}
	})

	ok := pass.CoverageRecord{ID: "C-A-0001", Path: "a.py", Digest: "sha256:" + s256(files["a.py"]), TotalLines: 3, StartLine: 1, EndLine: 1, WindowDigest: s256([]byte("line1\n"))}

	t.Run("valid", func(t *testing.T) {
		raw, err := json.Marshal(mk(run, "A", []pass.CoverageRecord{ok}))
		if err != nil {
			t.Fatal(err)
		}
		got, err := pass.ParseCoverageLog(raw)
		if err != nil {
			t.Fatal(err)
		}
		if errs := pass.ValidateCoverageLog(got, run, snap, "A", inv, files); len(errs) != 0 {
			t.Fatalf("valid: %v", errs)
		}
	})

	t.Run("parse_header", func(t *testing.T) {
		for _, raw := range []string{
			`{"schema":"nope","run":"r","snapshot":"s","pass":"A"}`,
			`{"schema":"crosslens.coverage-log/1","run":"","snapshot":"s","pass":"A"}`,
			`{"schema":"crosslens.coverage-log/1","run":"r","snapshot":"s","pass":"C"}`,
		} {
			if _, err := pass.ParseCoverageLog([]byte(raw)); err == nil {
				t.Errorf("accepted %s", raw)
			}
		}
	})

	t.Run("tamper", func(t *testing.T) {
		gone, badN, past, badW := ok, ok, ok, ok
		gone.Path = "no.py"
		badN.TotalLines = 2
		past.EndLine = 4
		badW.WindowDigest = s256([]byte("no"))
		empty := pass.CoverageRecord{ID: "C-B-0001", Path: "empty.py", Digest: "sha256:" + s256(files["empty.py"]), TotalLines: 0, StartLine: 1, EndLine: 1, WindowDigest: s256(nil)}
		miss := map[string][]byte{"b.py": files["b.py"], "empty.py": files["empty.py"]}
		for _, c := range []struct {
			rec  pass.CoverageRecord
			fs   map[string][]byte
			want string
		}{
			{gone, files, "not in inv"},
			{ok, miss, "unavailable"},
			{badN, files, "total_lines"},
			{empty, files, "empty"},
			{past, files, "range"},
			{badW, files, "win digest"},
		} {
			errs := pass.ValidateCoverageLog(mk(run, "A", []pass.CoverageRecord{c.rec}), run, snap, "A", inv, c.fs)
			if len(errs) != 1 || !strings.Contains(errs[0].Error(), c.want) {
				t.Errorf("%s: %v", c.want, errs)
			}
		}
	})
}
