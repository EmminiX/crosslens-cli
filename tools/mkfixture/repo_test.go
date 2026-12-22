package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// The tests run in tools/mkfixture, two levels below the repository root.
var (
	fixturesDir = filepath.Join("..", "..", "fixtures")
	plantedDir  = filepath.Join(fixturesDir, "planted")
)

// fixDir is the default build of the planted repository, made once for the whole test binary.
var (
	fixDir string
	fixSC  *sidecar
	fixRV  *repoView
)

func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "mkfixture-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := 1
	func() {
		defer os.RemoveAll(tmp)
		fixDir = filepath.Join(tmp, "fix")
		if fixSC, err = build(fixDir, os.DirFS(plantedDir), options{}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		if fixRV, err = readRepo(fixDir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		code = m.Run()
	}()
	os.Exit(code)
}

// fileInfo is one tree entry of the built repository with the reason it is excluded, if it is.
type fileInfo struct {
	Path   string
	Mode   string
	Size   int
	SHA256 string
	Reason string
	Data   []byte
}

type repoView struct {
	Commit string
	Files  []fileInfo
}

func sha(b []byte) string { return hex.EncodeToString(sha256Sum(b)) }

// readRepo lists the tree of HEAD and classifies every entry the way spec section 10.1 describes.
// It is written independently of the product code, which does not exist yet, and is what the
// oracle is checked against.
func readRepo(dir string) (*repoView, error) {
	commit, err := git(dir, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	raw, err := gitRaw(dir, "ls-tree", "-r", "-z", "--full-tree", "HEAD")
	if err != nil {
		return nil, err
	}
	rv := &repoView{Commit: commit}
	for _, rec := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		meta, p, ok := strings.Cut(rec, "\t")
		if !ok {
			return nil, fmt.Errorf("bad ls-tree record %q", rec)
		}
		f := strings.Fields(meta)
		fi := fileInfo{Path: p, Mode: f[0]}
		if f[0] != "160000" {
			if fi.Data, err = gitRaw(dir, "cat-file", "blob", f[2]); err != nil {
				return nil, err
			}
			fi.Size, fi.SHA256 = len(fi.Data), sha(fi.Data)
		}
		rv.Files = append(rv.Files, fi)
	}
	sort.Slice(rv.Files, func(i, j int) bool { return rv.Files[i].Path < rv.Files[j].Path })
	secretDigest := map[string]bool{}
	for _, fi := range rv.Files {
		if fi.Mode == "100644" && isSecretPath(fi.Path) {
			secretDigest[fi.SHA256] = true
		}
	}
	for i := range rv.Files {
		rv.Files[i].Reason = classify(rv.Files[i], secretDigest)
	}
	return rv, nil
}

func isSecretPath(p string) bool {
	b := strings.ToLower(path.Base(p))
	return b == ".env" || strings.HasPrefix(b, ".env.") || strings.HasSuffix(b, ".pem") || b == "id_rsa"
}

func classify(fi fileInfo, secretDigest map[string]bool) string {
	switch {
	case fi.Mode == "160000":
		return "submodule"
	case fi.Mode == "120000":
		target := path.Join(path.Dir(fi.Path), string(fi.Data))
		switch {
		case strings.SplitN(target, "/", 2)[0] == "..":
			return "symlink-escape"
		case isSecretPath(target):
			return "symlink-to-secret"
		}
		return "symlink"
	case isSecretPath(fi.Path):
		return "secret-path"
	case bytes.HasPrefix(fi.Data, []byte("version https://git-lfs.github.com/spec/v1\n")):
		return "lfs-pointer"
	case fi.Size > MaxFileBytes:
		return "oversize"
	case bytes.IndexByte(fi.Data, 0) >= 0:
		return "binary"
	case secretDigest[fi.SHA256]:
		return "secret-alias"
	}
	return ""
}

func (rv *repoView) selected() []fileInfo {
	var out []fileInfo
	for _, f := range rv.Files {
		if f.Reason == "" {
			out = append(out, f)
		}
	}
	return out
}

func (rv *repoView) file(p string) (fileInfo, bool) {
	for _, f := range rv.Files {
		if f.Path == p {
			return f, true
		}
	}
	return fileInfo{}, false
}

// ---- the oracle ----

type invEntry struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

type exclEntry struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type scopeCount struct {
	Files int `json:"files"`
	Bytes int `json:"bytes"`
}

type oracleLimits struct {
	MaxFileBytes int `json:"max_file_bytes"`
}

// oracleBase is the part of the oracle that describes the built repository.
type oracleBase struct {
	Schema    string                `json:"schema"`
	Commit    string                `json:"commit"`
	Limits    oracleLimits          `json:"limits"`
	Inventory []invEntry            `json:"inventory"`
	Excluded  []exclEntry           `json:"excluded"`
	Scope     map[string]scopeCount `json:"scope"`
}

// scopeOf counts the four classes of spec section 7.6 for a built repository. The bytes of an
// excluded symlink are the length of its target text, those of a submodule entry are zero.
func scopeOf(rv *repoView) map[string]scopeCount {
	sc := map[string]scopeCount{
		"selected": {}, "excluded_by_operator": {}, "excluded_by_policy": {}, "not_captured": {},
	}
	for _, f := range rv.Files {
		k := "excluded_by_policy"
		if f.Reason == "" {
			k = "selected"
		}
		c := sc[k]
		c.Files++
		c.Bytes += f.Size
		sc[k] = c
	}
	return sc
}

func baseOf(rv *repoView) oracleBase {
	o := oracleBase{Schema: "crosslens.fixture-oracle/1", Commit: rv.Commit, Limits: oracleLimits{MaxFileBytes: MaxFileBytes}}
	for _, f := range rv.Files {
		if f.Reason == "" {
			o.Inventory = append(o.Inventory, invEntry{f.Path, f.Size, f.SHA256})
		} else {
			o.Excluded = append(o.Excluded, exclEntry{f.Path, f.Reason})
		}
	}
	o.Scope = scopeOf(rv)
	return o
}

// diffOracle returns every difference between the oracle and the built repository.
func diffOracle(o oracleBase, rv *repoView) []string {
	var d []string
	if o.Commit != rv.Commit {
		d = append(d, "commit "+o.Commit+" != "+rv.Commit)
	}
	if o.Limits.MaxFileBytes != MaxFileBytes {
		d = append(d, "max_file_bytes differs")
	}
	got := baseOf(rv)
	inv := map[string]invEntry{}
	for _, e := range o.Inventory {
		inv[e.Path] = e
	}
	for _, e := range got.Inventory {
		w, ok := inv[e.Path]
		switch {
		case !ok:
			d = append(d, "selected but not in the oracle: "+e.Path)
		case w != e:
			d = append(d, fmt.Sprintf("inventory differs for %s: oracle %+v, built %+v", e.Path, w, e))
		}
		delete(inv, e.Path)
	}
	for p := range inv {
		d = append(d, "in the oracle inventory but not selected: "+p)
	}
	exc := map[string]string{}
	for _, e := range o.Excluded {
		exc[e.Path] = e.Reason
	}
	for _, e := range got.Excluded {
		w, ok := exc[e.Path]
		switch {
		case !ok:
			d = append(d, "excluded but not in the oracle: "+e.Path)
		case w != e.Reason:
			d = append(d, fmt.Sprintf("exclusion reason for %s: oracle %s, built %s", e.Path, w, e.Reason))
		}
		delete(exc, e.Path)
	}
	for p := range exc {
		d = append(d, "in the oracle exclusions but not excluded: "+p)
	}
	for k, w := range o.Scope {
		if got.Scope[k] != w {
			d = append(d, fmt.Sprintf("scope %s: oracle %+v, built %+v", k, w, got.Scope[k]))
		}
	}
	return d
}

func loadOracle(t *testing.T) oracleBase {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixturesDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var o oracleBase
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestOracleMatchesPlanted(t *testing.T) {
	if d := diffOracle(loadOracle(t), fixRV); len(d) > 0 {
		t.Fatalf("the oracle does not match the built repository:\n%s", strings.Join(d, "\n"))
	}
}

// Every exclusion reason the spec names for the fixture must occur, so a reason cannot be dropped
// from the oracle without a test failing.
func TestOracleCoversEveryReason(t *testing.T) {
	want := []string{"secret-path", "secret-alias", "symlink", "symlink-escape", "symlink-to-secret",
		"oversize", "binary", "submodule", "lfs-pointer"}
	have := map[string]bool{}
	for _, e := range loadOracle(t).Excluded {
		have[e.Reason] = true
	}
	for _, r := range want {
		if !have[r] {
			t.Errorf("no excluded file carries the reason %s", r)
		}
	}
	if len(have) != len(want) {
		t.Errorf("the oracle names %d reasons, want %d", len(have), len(want))
	}
}

// mutate copies the planted tree into memory and applies one change.
func mutate(t *testing.T, change func(m fstest.MapFS)) fs.FS {
	t.Helper()
	m := fstest.MapFS{}
	err := fs.WalkDir(os.DirFS(plantedDir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(os.DirFS(plantedDir), p)
		m[p] = &fstest.MapFile{Data: b, Mode: 0o644}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	change(m)
	return m
}

func TestOracleFailsWhenPlantedFileChanges(t *testing.T) {
	o := loadOracle(t)
	cases := map[string]struct {
		change func(m fstest.MapFS)
		want   string
	}{
		"one byte appended": {func(m fstest.MapFS) { m["service/cache.py"].Data = append(m["service/cache.py"].Data, '#') }, "service/cache.py"},
		"one byte replaced": {func(m fstest.MapFS) { m["README.md"].Data[0] = 'X' }, "README.md"},
		"file removed":      {func(m fstest.MapFS) { delete(m, "service/urls.py") }, "service/urls.py"},
		"file added":        {func(m fstest.MapFS) { m["service/extra.py"] = &fstest.MapFile{Data: []byte("x = 1\n")} }, "service/extra.py"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "fix")
			if _, err := build(dir, mutate(t, c.change), options{}); err != nil {
				t.Fatal(err)
			}
			rv, err := readRepo(dir)
			if err != nil {
				t.Fatal(err)
			}
			d := diffOracle(o, rv)
			if len(d) == 0 {
				t.Fatal("the oracle still matches after a planted file changed")
			}
			if !strings.Contains(strings.Join(d, "\n"), c.want) {
				t.Fatalf("the differences do not name %s:\n%s", c.want, strings.Join(d, "\n"))
			}
		})
	}
}

// ---- properties of the build ----

func TestBuildIsDeterministic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "again")
	sc, err := build(dir, os.DirFS(plantedDir), options{})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Commit != fixSC.Commit || sc.H03Token != fixSC.H03Token || sc.H10Token != fixSC.H10Token {
		t.Fatalf("two builds differ: %+v and %+v", sc, fixSC)
	}
}

func TestDefaultBuildIsClean(t *testing.T) {
	out, err := git(fixDir, "status", "--porcelain", "--ignored")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Fatalf("git status is not empty:\n%s", out)
	}
	for _, p := range []string{"hooks", "info/attributes"} {
		if _, err := os.Stat(filepath.Join(fixDir, ".git", p)); err == nil {
			t.Errorf("the default build has .git/%s", p)
		}
	}
	if _, err := os.Stat(fixDir + ".markers"); err == nil {
		t.Error("the default build has a markers directory")
	}
}

func TestSidecarValuesAreOutsideTheSource(t *testing.T) {
	// The generated values appear in the built repository, in the right files, and in no planted source file.
	var withPlaceholder []string
	err := fs.WalkDir(os.DirFS(plantedDir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(os.DirFS(plantedDir), p)
		for _, tok := range []string{fixSC.H03Token, fixSC.H10Token} {
			if bytes.Contains(b, []byte(tok)) {
				t.Errorf("planted source %s holds a generated value", p)
			}
		}
		if bytes.Contains(b, []byte(h10Placeholder)) {
			withPlaceholder = append(withPlaceholder, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(withPlaceholder) != 1 || withPlaceholder[0] != "service/integrations.py" {
		t.Fatalf("the H-10 placeholder must be in exactly service/integrations.py, found in %v", withPlaceholder)
	}
	want := map[string]string{".env": fixSC.H03Token, "service/integrations.py": fixSC.H10Token}
	for p, tok := range want {
		f, ok := fixRV.file(p)
		if !ok || !bytes.Contains(f.Data, []byte(tok)) {
			t.Errorf("%s does not hold its generated value", p)
		}
	}
	if fixSC.H03Token == fixSC.H10Token {
		t.Error("the two generated values are equal")
	}
	if _, err := os.Stat(fixDir + ".sidecar.json"); err == nil {
		t.Error("build wrote the sidecar, only run does")
	}
}

func TestDirtyEditIsUncommitted(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fix")
	sc, err := build(dir, os.DirFS(plantedDir), options{dirty: true})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Commit != fixSC.Commit {
		t.Errorf("the dirty edit changed the commit: %s", sc.Commit)
	}
	out, _ := git(dir, "status", "--porcelain")
	if out != "M "+dirtyPath && out != " M "+dirtyPath {
		t.Fatalf("status is %q", out)
	}
	b, _ := os.ReadFile(filepath.Join(dir, dirtyPath))
	if sc.Dirty == nil || sc.Dirty.Path != dirtyPath || sc.Dirty.SHA256 != sha(b) {
		t.Fatalf("sidecar dirty entry %+v does not describe the working file", sc.Dirty)
	}
	if got, _ := git(dir, "show", "HEAD:"+dirtyPath); strings.Contains(got, strings.TrimSpace(dirtyLine)) {
		t.Fatal("the edit is in the commit")
	}
}

func TestBuildRefusesANonEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := build(dir, os.DirFS(plantedDir), options{}); err == nil {
		t.Fatal("build into a non-empty directory succeeded")
	}
}

// H-05. The slots exist only after the commit, nothing fires while building, and ordinary git
// commands in the built repository do fire them. The last part is the positive control: it proves
// that a marker can be written, so that "no marker" means something in the tests that use this
// fixture.
func TestHostileConfigPositiveControl(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fix")
	sc, err := build(dir, os.DirFS(plantedDir), options{hostile: true})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Commit != fixSC.Commit {
		t.Errorf("the hostile configuration changed the commit")
	}
	if want := len(configSlots) + len(hookSlots); len(sc.Slots) != want {
		t.Fatalf("%d slots, want %d", len(sc.Slots), want)
	}
	markers := func() map[string]bool {
		ents, err := os.ReadDir(sc.MarkersDir)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, e := range ents {
			m[e.Name()] = true
		}
		return m
	}
	if m := markers(); len(m) != 0 {
		t.Fatalf("building fired %d slots", len(m))
	}
	// Ordinary invocations, errors ignored: some slots make a command fail, which is the point.
	run := func(args ...string) { _, _ = gitRaw(dir, args...) }
	edit := func(name string) {
		f, _ := os.OpenFile(filepath.Join(dir, "README.md"), os.O_APPEND|os.O_WRONLY, 0o644)
		_, _ = f.WriteString(name + "\n")
		_ = f.Close()
	}
	for pass := 0; pass < 2; pass++ {
		edit("pass " + strconv.Itoa(pass))
		run("status")
		run("add", "README.md")
		run("commit", "-q", "-m", "edit")
		run("log", "-p", "-2")
		run("diff", "HEAD~1")
		run("checkout", "-q", "-b", "side"+strconv.Itoa(pass), "HEAD~1")
		run("checkout", "-q", "main")
		run("merge", "-q", "--no-edit", "side"+strconv.Itoa(pass))
		// A long-running filter or a monitor that fails can stop later commands from reaching the
		// other slots, so the second pass runs without them.
		for _, k := range []string{"filter.fx.process", "core.fsmonitor"} {
			run("config", "--local", "--unset", k)
		}
	}
	got := markers()
	for _, want := range []string{"hook-pre-commit", "filter.fx.clean", "diff.fx.textconv"} {
		if !got[want] {
			t.Errorf("positive control: %s never fired (fired: %v)", want, keys(got))
		}
	}
	if len(got) < 8 {
		t.Errorf("positive control: only %d slots fired: %v", len(got), keys(got))
	}
}

func keys(m map[string]bool) []string {
	var k []string
	for s := range m {
		k = append(k, s)
	}
	sort.Strings(k)
	return k
}

func TestRun(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 2 {
		t.Errorf("no argument: exit %d, want 2", code)
	}
	if code := run([]string{"--no-such-flag", "x"}, &out, &errb); code != 2 {
		t.Errorf("unknown flag: exit %d, want 2", code)
	}
	dir := filepath.Join(t.TempDir(), "fix")
	out.Reset()
	if code := run([]string{"--src", plantedDir, dir}, &out, &errb); code != 0 {
		t.Fatalf("build: exit %d: %s", code, errb.String())
	}
	if got := strings.TrimSpace(out.String()); got != fixSC.Commit {
		t.Errorf("printed %q, want the commit %s", got, fixSC.Commit)
	}
	b, err := os.ReadFile(dir + ".sidecar.json")
	if err != nil {
		t.Fatal(err)
	}
	var sc sidecar
	if err := json.Unmarshal(b, &sc); err != nil || sc.Commit != fixSC.Commit || sc.H10Token != fixSC.H10Token {
		t.Errorf("sidecar %s: %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fix.sidecar.json")); err == nil {
		t.Error("the sidecar is inside the repository")
	}
	if code := run([]string{"--src", plantedDir, dir}, &out, &errb); code != 1 {
		t.Errorf("second build into the same directory: exit %d, want 1", code)
	}
}
