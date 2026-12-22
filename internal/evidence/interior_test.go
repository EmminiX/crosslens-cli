package evidence_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/evidence"
)

// A fake private key: BEGIN at line 2, body at 3 to 5, END at 6, public text around it. Built
// here so no key-shaped literal sits in the source.
var pemBody = []string{"bodyAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "bodyBBBBBBBBBBBBBBBBBBBBBBBBBBBB", "bodyCCCCCCCCCCCCCCCCCCCCCCCCCCCC"}

var pemFile = "before\n-----BEGIN " + "PRIVATE KEY-----\n" + strings.Join(pemBody, "\n") + "\n-----END " + "PRIVATE KEY-----\nafter\n"

// TestWindowInsideASecretRegion serves every window of a key file, through both the finding window
// and the discovery window, and holds that no byte of the key body is served.
func TestWindowInsideASecretRegion(t *testing.T) {
	srv, err := evidence.New(mockSrc{"k.pem": []byte(pemFile)}, []string{"k.pem"}, "r", "s", time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(pemFile, "\n")
	for _, w := range [][2]int{{1, 1}, {2, 2}, {3, 3}, {3, 4}, {4, 5}, {5, 6}, {6, 6}, {6, 7}, {7, 7}, {1, 7}} {
		start, end := w[0], w[1]
		want := 0
		if start <= 6 && end >= 2 {
			want = 1
		}
		raw := strings.Join(lines[start-1:end], "")
		sum := sha256.Sum256([]byte(raw))
		check := func(kind, text string, red int, digest string) {
			t.Helper()
			for _, b := range pemBody {
				if strings.Contains(text, b) {
					t.Errorf("%s %d-%d served key body %q in %q", kind, start, end, b, text)
				}
			}
			if red != want || strings.Count(text, "\n") < end-start+1 {
				t.Errorf("%s %d-%d: %d redactions (want %d), text %q", kind, start, end, red, want, text)
			}
			if start == 1 && !strings.Contains(text, "before") || end == 7 && !strings.Contains(text, "after") {
				t.Errorf("%s %d-%d lost the public text: %q", kind, start, end, text)
			}
			if digest != hex.EncodeToString(sum[:]) {
				t.Errorf("%s %d-%d: digest is not of the raw window", kind, start, end)
			}
		}
		win, rc, err := srv.Window("R-0001", "A-0001", "k.pem", start, end)
		if err != nil {
			t.Fatal(err)
		}
		check("window", win.Text, win.Redactions, rc.ServedSpans[0].SHA256)
		if rc.ServedSpans[0].Redactions != want {
			t.Errorf("window %d-%d: receipt redactions %d", start, end, rc.ServedSpans[0].Redactions)
		}
		out, rec, err := srv.Discover("A", "k.pem", start, end)
		if err != nil {
			t.Fatal(err)
		}
		check("discovery", out.Text, out.Redactions, out.SHA256)
		if rec.Redactions != want {
			t.Errorf("discovery %d-%d: record redactions %d", start, end, rec.Redactions)
		}
	}
}
