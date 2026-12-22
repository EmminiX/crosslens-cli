package evidence_test

import (
	"strings"
	"testing"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/evidence"
)

func TestDiscoveryWindow(t *testing.T) {
	srv, _ := server(t)
	t.Run("chunk_and_eof", func(t *testing.T) {
		out, rec, err := srv.Discover("A", "svc/login.py", 1, 2)
		if err != nil || out.StartLine != 1 || out.EndLine != 2 || out.TotalLines != 3 {
			t.Fatalf("chunk: %v", err)
		}
		if !strings.Contains(out.Text, "@route") || rec.Path != "svc/login.py" {
			t.Error("content")
		}
		out, rec, err = srv.Discover("A", "svc/login.py", 2, 99)
		if err != nil || out.EndLine != 3 || rec.EndLine != 3 {
			t.Errorf("eof clip: end=%d", out.EndLine)
		}
	})

	t.Run("empty", func(t *testing.T) {
		esrv, err := evidence.New(mockSrc{"e.txt": nil}, []string{"e.txt"}, "r", "s", time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		out, rec, err := esrv.Discover("B", "e.txt", 1, 400)
		if err != nil || out.TotalLines != 0 || out.StartLine != 1 || out.EndLine != 0 || out.Observation != "empty file" {
			t.Errorf("empty: %v", out)
		}
		if rec.TotalLines != 0 || rec.StartLine != 1 || rec.EndLine != 0 {
			t.Error("rec")
		}
		if _, _, err := esrv.Discover("B", "e.txt", 2, 400); err == nil {
			t.Error("start 2")
		}
	})
	t.Run("bounds", func(t *testing.T) {
		for _, tc := range []struct {
			p    string
			s, e int
		}{
			{"svc/login.py", 99, 100}, {"svc/login.py", 0, 1}, {"svc/login.py", 2, 1},
		} {
			if _, _, err := srv.Discover("A", tc.p, tc.s, tc.e); err == nil {
				t.Errorf("accepted %s %d-%d", tc.p, tc.s, tc.e)
			}
		}
		if _, _, err := srv.Discover("X", "svc/login.py", 1, 1); err == nil {
			t.Error("bad pass")
		}
	})
	t.Run("secret_and_escape", func(t *testing.T) {
		out, rec, err := srv.Discover("A", "svc/z.py", 1, 2)
		if err != nil || strings.Contains(out.Text, crossPW) || out.Redactions != 1 || rec.Redactions != 1 {
			t.Errorf("leak=%v red=%d", strings.Contains(out.Text, crossPW), out.Redactions)
		}
		for _, p := range []string{"config/current.settings", ".env"} {
			if _, _, err := srv.Discover("B", p, 1, 1); err == nil {
				t.Errorf("escape %q", p)
			}
		}
	})

	t.Run("learned_redaction", func(t *testing.T) {
		out, rec, _ := srv.Discover("A", "svc/z.py", 1, 2)
		if strings.Contains(out.Text, crossPW) || rec.Redactions != 1 {
			t.Error("z.py")
		}
		out2, rec2, _ := srv.Discover("A", "svc/a.py", 1, 1)
		if strings.Contains(out2.Text, crossPW) || rec2.Redactions != 1 {
			t.Error("a.py")
		}
	})

	t.Run("byte_bound", func(t *testing.T) {
		now := time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC)
		big := []byte(strings.Repeat("x", 2<<20))
		srv2, _ := evidence.New(mockSrc{"big.txt": big}, []string{"big.txt"}, "r", "s", now)
		if _, _, err := srv2.Discover("A", "big.txt", 1, 1); err == nil {
			t.Error("2 MiB accepted")
		}
		edge := []byte(strings.Repeat("x", evidence.MaxWindowBytes))
		srv3, _ := evidence.New(mockSrc{"edge.txt": edge}, []string{"edge.txt"}, "r", "s", now)
		if _, _, err := srv3.Discover("A", "edge.txt", 1, 1); err != nil {
			t.Errorf("edge: %v", err)
		}
	})
}

type mockSrc map[string][]byte

func (m mockSrc) Read(p string) ([]byte, error) { return m[p], nil }
