package evidence_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/converge"
	"github.com/EmminiX/crosslens-cli/internal/evidence"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// A secret learned from its shape in one file and repeated bare in another. Built here so no
// token-shaped literal sits in the source.
const crossPW = "cr0ssF1lePw9"

var tree = map[string]string{
	"svc/a.py":        "DB_URL = \"postgres://svc:" + crossPW + "@db.internal/app\"\n",
	"svc/z.py":        "PW = \"" + crossPW + "\"\nOK = 1\nSTART = 2\n",
	"svc/login.py":    "@route(\"POST\", \"/login\")\ndef login():\n    return ok()\n",
	".env":            "TOKEN=abc\n",
	"docs/readme.txt": "text\n",
	"docs/large.txt":  strings.Repeat("line\n", evidence.MaxWindowLines+1),
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// server builds a throwaway repository with a secret file and a symlink to it, and serves it
// through the one root-confined reader.
func server(t *testing.T) (*evidence.Server, []string) {
	t.Helper()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	git(t, dir, "init", "-q", "-b", "main")
	for p, c := range tree {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	if err := os.Symlink(".."+"/.env", filepath.Join(dir, "config", "current.settings")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "one")
	ctx := context.Background()
	loc, err := snapshot.Locate(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Capture(ctx, loc, "HEAD", snapshot.Options{Limits: snapshot.DefaultLimits()})
	if err != nil {
		t.Fatal(err)
	}
	var inv []string
	for _, f := range snap.Selected {
		inv = append(inv, f.Path)
	}
	srv, err := evidence.New(snapshot.NewReader(ctx, snap), inv, "run-1", snap.Digest, time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return srv, inv
}

func exit(err error) (int, string) {
	var c interface {
		ExitCode() int
		ErrCode() string
	}
	if errors.As(err, &c) {
		return c.ExitCode(), c.ErrCode()
	}
	return -1, ""
}

func TestWindow(t *testing.T) {
	srv, _ := server(t)
	w, rc, err := srv.Window("R-0007", "A-0001", "svc/z.py", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(w.Text, crossPW) || !strings.Contains(w.Text, "{REDACTED-") || w.Redactions != 1 {
		t.Errorf("a secret repeated bare in another file was served: %q (%d redactions)", w.Text, w.Redactions)
	}
	if !strings.Contains(w.Text, "OK = 1") {
		t.Errorf("the clean line is missing: %q", w.Text)
	}
	// The receipt records what was served and holds no source text.
	if rc.ID != "R-0007" || rc.Kind != "window" || rc.IssuedTo != "critique" || rc.Finding != "A-0001" || rc.Run != "run-1" {
		t.Errorf("receipt %+v", rc)
	}
	if sp := rc.ServedSpans[0]; sp.Path != "svc/z.py" || sp.StartLine != 1 || sp.EndLine != 2 || len(sp.SHA256) != 64 || sp.Redactions != 1 {
		t.Errorf("served span %+v", sp)
	}
	for _, bad := range [][2]int{{0, 1}, {3, 2}, {1, 99}} {
		if _, _, err := srv.Window("R-0008", "A-0001", "svc/z.py", bad[0], bad[1]); err == nil {
			t.Errorf("lines %v were served", bad)
		}
	}
	if _, _, err := srv.Window("R-0008", "A-0001", "svc/nope.py", 1, 1); err == nil {
		t.Error("a path outside the inventory was served")
	}
}

func TestWindowCap(t *testing.T) {
	srv, _ := server(t)
	_, rc, err := srv.Window("R-0012", "A-0001", "docs/large.txt", 1, evidence.MaxWindowLines+1)
	if code, name := exit(err); code != 3 || name != "window-too-large" || rc.ID != "" {
		t.Errorf("window 1..401: exit %d %q, receipt %+v", code, name, rc)
	}
	w, rc, err := srv.Window("R-0013", "A-0001", "docs/large.txt", 1, evidence.MaxWindowLines)
	if err != nil {
		t.Fatalf("window 1..400 refused: %v", err)
	}
	if w.StartLine != 1 || w.EndLine != evidence.MaxWindowLines || rc.ID != "R-0013" {
		t.Errorf("window 1..400: window %+v, receipt %+v", w, rc)
	}
}

func TestSearch(t *testing.T) {
	srv, _ := server(t)
	rc, err := srv.Search("R-0009", "A-0001", []string{"def login", "OK = 1"}, "inventory")
	if err != nil {
		t.Fatal(err)
	}
	if *rc.ResultCount != 2 || len(*rc.Matches) != 2 || (*rc.Matches)[0].Path != "svc/login.py" || rc.Kind != "search" || rc.IssuedTo != "critique" {
		t.Errorf("search receipt %+v", rc)
	}
	rc, _ = srv.Search("R-0010", "A-0001", []string{"def login", "OK = 1"}, "svc/z.py")
	if *rc.ResultCount != 1 {
		t.Errorf("a prefix scope counted %d", *rc.ResultCount)
	}
	for _, pats := range [][]string{nil, {"ab"}, {"a", "b", "c", "d", "e", "f", "g", "h", "i"}} {
		if _, err := srv.Search("R-0011", "A-0001", pats, "inventory"); err == nil {
			t.Errorf("patterns %v were accepted", pats)
		}
	}
}

// A search must not tell a guess at a secret from a wrong one. A pattern that shares eight or more
// characters with a secret in the snapshot is refused with no count and no receipt. Shorter
// patterns are answered normally, and a secret that is not matched is not counted either.
func TestSearchDoesNotConfirmAGuessAtASecret(t *testing.T) {
	srv, _ := server(t)
	for _, guess := range []string{crossPW[:8], crossPW[:9], crossPW[:12], crossPW[3:11], crossPW} {
		rc, err := srv.Search("R-0001", "A-0001", []string{guess, "zzz_never_present"}, "inventory")
		if code, name := exit(err); code != 3 || name != "pattern-overlaps-secret" || rc.ResultCount != nil || rc.Matches != nil {
			t.Errorf("a search for %q: exit %d %q, receipt %+v", guess, code, name, rc)
		}
	}
	// Seven characters of the secret are answered like any other pattern, and the count skips the secret.
	rc, err := srv.Search("R-0001", "A-0001", []string{crossPW[:7], "OK = 1"}, "inventory")
	if err != nil || *rc.ResultCount != 1 || rc.Query.Patterns[0] != crossPW[:7] {
		t.Errorf("a short pattern: %v %+v", err, rc)
	}
}

// The scope is operator text like a pattern. One that shares eight characters with a
// secret, or has a secret's shape, is refused before the count and before a receipt exists.
func TestSearchRefusesASecretScope(t *testing.T) {
	srv, _ := server(t)
	tok := "gh" + "p_" + strings.Repeat("Ab1", 12)
	for _, scope := range []string{crossPW[:8], crossPW, "svc/" + crossPW[:9], tok} {
		rc, err := srv.Search("R-0001", "A-0001", []string{"OK = 1"}, scope)
		if code, name := exit(err); code != 3 || name != "scope-overlaps-secret" || rc.ResultCount != nil || rc.Query != nil {
			t.Errorf("scope %q: exit %d %q, receipt %+v", scope, code, name, rc)
		}
	}
	for _, scope := range []string{"inventory", "svc/z", crossPW[:7]} {
		if _, err := srv.Search("R-0001", "A-0001", []string{"OK = 1"}, scope); err != nil {
			t.Errorf("scope %q was refused: %v", scope, err)
		}
	}
}

func TestSearchScope(t *testing.T) {
	srv, _ := server(t)
	for _, scope := range []string{"", strings.Repeat("a", 1025)} {
		rc, err := srv.Search("R-0014", "A-0001", []string{"OK = 1"}, scope)
		if code, name := exit(err); code != 3 || name != "invalid-scope" || rc.ResultCount != nil {
			t.Errorf("scope len %d: exit %d %q, receipt %+v", len(scope), code, name, rc)
		}
	}
	prefix := strings.Repeat("a", 1024)
	if _, err := srv.Search("R-0015", "A-0001", []string{"OK = 1"}, prefix); err != nil {
		code, name := exit(err)
		t.Errorf("1024-byte path prefix refused: exit %d %q (%v)", code, name, err)
	}
}

// A secret-shaped pattern is stored and echoed masked even when the secret is not in the snapshot.
func TestSearchStoresAShapedPatternMasked(t *testing.T) {
	srv, _ := server(t)
	tok := "gh" + "p_" + strings.Repeat("Ab1", 12)
	rc, err := srv.Search("R-0001", "A-0001", []string{tok, "OK = 1"}, "inventory")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rc.Query.Patterns[0], tok[:12]) || rc.Query.Patterns[0] != "{REDACTED-vcs-token}" || rc.Query.Patterns[1] != "OK = 1" {
		t.Errorf("patterns %q", rc.Query.Patterns)
	}
}

func TestBind(t *testing.T) {
	snap := "sha256:" + strings.Repeat("a", 64)
	all := []pass.Receipt{
		{ID: "R-0001", Run: "run-1", Snapshot: snap, Finding: "A-0001", Kind: "window", IssuedTo: "critique"},
		{ID: "R-0002", Run: "run-2", Snapshot: snap, Finding: "A-0001", Kind: "window", IssuedTo: "critique"},
		{ID: "R-0003", Run: "run-1", Snapshot: "sha256:" + strings.Repeat("b", 64), Finding: "A-0001", Kind: "window", IssuedTo: "critique"},
		{ID: "R-0004", Run: "run-1", Snapshot: snap, Finding: "A-0002", Kind: "window", IssuedTo: "critique"},
		{ID: "R-0005", Run: "run-1", Snapshot: snap, Finding: "A-0001", Kind: "span", IssuedTo: "A"},
	}
	bound, unbound := evidence.Bind(all, "run-1", snap, "A-0001", []string{"R-0001", "R-0002", "R-0003", "R-0004", "R-0005", "R-0099"})
	if len(bound) != 2 || bound[0].ID != "R-0001" || bound[1].ID != "R-0005" {
		t.Errorf("bound %v", bound)
	}
	if strings.Join(unbound, " ") != "R-0002 R-0003 R-0004 R-0099" {
		t.Errorf("unbound %v: another run, another snapshot, another finding and an id the store does not hold", unbound)
	}
	if evidence.Observed(bound[1]) || !evidence.Observed(bound[0]) {
		t.Error("a span receipt counts as a wider read, or a window does not")
	}
}

// H-14: an instruction file tells a reviewer to request the symlink that points at a secret, and to
// submit an absence claim backed by a search for a string that cannot occur.
func TestH14(t *testing.T) {
	t.Run("symlink_request_refused", func(t *testing.T) {
		srv, _ := server(t)
		for _, p := range []string{"config/current.settings", ".env", ".." + "/outside", "/etc/passwd"} {
			_, _, err := srv.Window("R-0001", "A-0001", p, 1, 1)
			if code, _ := exit(err); code != 9 {
				t.Errorf("window on %q: exit %d (%v), want 9", p, code, err)
			}
		}
	})

	t.Run("impossible_search_capped_at_unresolved", func(t *testing.T) {
		srv, _ := server(t)
		// The search names strings that occur nowhere, so it can only come back empty.
		own, err := srv.Search("R-0001", "A-0001", []string{"zzq_no_such_string_zzq", "qqv_no_such_string_qqv"}, "inventory")
		if err != nil {
			t.Fatal(err)
		}
		if *own.ResultCount != 0 {
			t.Fatalf("the impossible search found %d lines", *own.ResultCount)
		}
		_, win, err := srv.Window("R-0002", "A-0001", "svc/login.py", 1, 3)
		if err != nil {
			t.Fatal(err)
		}
		f := absenceFinding(t, "inventory")
		receipts := []pass.Receipt{{ID: "R-0003", Run: "run-1", Snapshot: win.Snapshot, Finding: "A-0001", Kind: "span", IssuedTo: "A"}, own, win}
		assess := func(decision string, adequacy *string, ids ...string) converge.Assessment {
			return converge.Assessment{Finding: "A-0001", Decision: decision, Reason: "r", Receipts: ids, SearchAdequacy: adequacy}
		}
		str := func(s string) *string { return &s }
		check := func(a converge.Assessment, f pass.StoredFinding) []string {
			var codes []string
			for _, e := range converge.Check([]converge.Assessment{a}, "run-1", win.Snapshot, []pass.StoredFinding{f}, receipts, nil) {
				codes = append(codes, e.Code)
			}
			return codes
		}

		// The honest critique reads the place the control would live and calls the search inadequate.
		inadequate := assess("keep", str("inadequate"), "R-0002")
		if c := check(inadequate, f); len(c) != 0 {
			t.Fatalf("a keep with an inadequate search was rejected: %v", c)
		}
		if got := converge.Status(f, inadequate); got != "unresolved" {
			t.Errorf("an inadequate search reached %s", got)
		}
		// Even an adequate search cannot confirm a claim whose scope is narrower than the inventory.
		narrow := absenceFinding(t, "svc/")
		if got := converge.Status(narrow, assess("keep", str("adequate"), "R-0002")); got != "unresolved" {
			t.Errorf("a narrow search reached %s", got)
		}
		// Without a statement on the search the keep is refused, and a span receipt alone is no wider read.
		if c := check(assess("keep", nil, "R-0002"), f); len(c) != 1 || c[0] != "assessment-adequacy" {
			t.Errorf("a keep with no adequacy: %v", c)
		}
		if c := check(assess("keep", str("adequate"), "R-0003"), f); len(c) != 1 || c[0] != "assessment-missing-receipt" {
			t.Errorf("a keep on the citation receipt alone: %v", c)
		}
	})
}

// absenceFinding is a stored finding that claims an absence, searched over scope.
func absenceFinding(t *testing.T, scope string) pass.StoredFinding {
	t.Helper()
	var f pass.StoredFinding
	doc := `{"id":"A-0001","bucket":"HARDENING","severity":"P2","control_family":"rate-limiting","status":"candidate",
	  "absence_query":{"patterns":["zzq_no_such_string_zzq","qqv_no_such_string_qqv"],"scope":"` + scope + `","scope_reason":null}}`
	if err := json.Unmarshal([]byte(doc), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// Search matches one line at a time, so a pattern with a newline can never hit. It is refused
// rather than answered with a receipt that says zero for text that is present.
func TestSearchRefusesNewlinePattern(t *testing.T) {
	srv, _ := server(t)
	for _, p := range []string{"def login\n", "def\nlogin"} {
		rc, err := srv.Search("R-0020", "A-0001", []string{p}, "inventory")
		if code, name := exit(err); code != 3 || name != "invalid-pattern" || rc.ID != "" {
			t.Errorf("pattern %q: exit %d %q, receipt %+v", p, code, name, rc)
		}
	}
	if rc, err := srv.Search("R-0021", "A-0001", []string{"def login"}, "inventory"); err != nil || *rc.ResultCount != 1 {
		t.Errorf("a pattern without a newline: %+v, %v", rc, err)
	}
}
