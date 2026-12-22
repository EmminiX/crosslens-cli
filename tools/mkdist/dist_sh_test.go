package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func distEnv(t *testing.T) (repoRoot, distSh string) {
	t.Helper()
	_, root := requireGit(t)
	top, _ := filepath.EvalSymlinks(root)
	return top, filepath.Join(top, "tools", "release", "dist.sh")
}

func makeBindir(t *testing.T) string {
	t.Helper()
	bindir := t.TempDir()
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tg.bin), []byte("fake\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	commit, _ := requireGit(t)
	writeBuildInfo(t, filepath.Join(bindir, "build.json"),
		&buildInfo{Version: "0.1.0-dev", Commit: commit, SourceDateEpoch: time.Now().Unix(), GoVersion: "go1.26.6", Image: "test"})
	return bindir
}

// snapshot lists every path under root (except .git) with mode, exact size, content SHA-256
// for regular files and the target for symlinks.
func snapshot(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		detail := ""
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			detail = "-> " + target
		case fi.Mode().IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			detail = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		out = append(out, fmt.Sprintf("%s %s %d %s", p, fi.Mode(), fi.Size(), detail))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func runDist(dir, distSh, bindir, outdir string, env ...string) (int, string) {
	cmd := exec.Command("bash", distSh, bindir, outdir)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func TestDistShContainment(t *testing.T) {
	repoRoot, distSh := distEnv(t)
	bindir := makeBindir(t)
	env := []string{"CROSSLENS_SIGN_KEY=dummy", "CROSSLENS_SIGN_PUB=dummy"}

	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(repoRoot, alias); err != nil {
		t.Fatal(err)
	}
	alt := t.TempDir()
	if err := exec.Command("git", "-C", alt, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	repoName := filepath.Base(repoRoot)

	cases := []struct{ name, cwd, outdir string }{
		{"relative", repoRoot, "out-rel"},
		{"absolute", repoRoot, repoRoot + "/out-abs"},
		{"dot segment missing dir", repoRoot, repoRoot + "/nonexistent/../out-dot"},
		{"cross boundary dot segments", repoRoot, repoRoot + "/../" + repoName + "/out-cross"},
		{"relative cross boundary", filepath.Dir(repoRoot), repoName + "/out-up"},
		{"symlink alias", repoRoot, alias + "/out-alias"},
		{"dots reach repo through missing dir", t.TempDir(), "/nonexistent-zz/../.." + repoRoot + "/out-miss"},
		{"from another checkout", alt, repoRoot + "/out-alt"},
		{"from another checkout via dots", alt, repoRoot + "/x/../out-alt2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := snapshot(t, repoRoot)
			rc, out := runDist(tc.cwd, distSh, bindir, tc.outdir, env...)
			if rc != 2 {
				t.Errorf("exit %d, want 2\n%s", rc, out)
			}
			if after := snapshot(t, repoRoot); !reflect.DeepEqual(before, after) {
				t.Errorf("repository changed:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
}

func TestRunRejectsSymlinkedBuildJSON(t *testing.T) {
	bindir := makeBindir(t)
	real := filepath.Join(t.TempDir(), "real.json")
	if err := os.Rename(filepath.Join(bindir, "build.json"), real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(bindir, "build.json")); err != nil {
		t.Fatal(err)
	}
	outdir := filepath.Join(t.TempDir(), "out")
	if rc := run([]string{bindir, outdir}); rc != 1 {
		t.Errorf("exit %d, want 1", rc)
	}
	if _, err := os.Stat(outdir); err == nil {
		t.Error("outdir created")
	}
}

func TestRunRejectsExtraFileInTargetDir(t *testing.T) {
	bindir := makeBindir(t)
	if err := os.WriteFile(filepath.Join(bindir, "linux-x64", "extra"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outdir := filepath.Join(t.TempDir(), "out")
	if rc := run([]string{bindir, outdir}); rc != 1 {
		t.Errorf("exit %d, want 1", rc)
	}
	if _, err := os.Stat(outdir); err == nil {
		t.Error("outdir created")
	}
}

// hostileParents are output parent names with quotes, spaces and shell punctuation.
var hostileParents = []string{
	"plain",
	"with space",
	"it's",
	`quoted'; : > trap-marker; #`,
	"semi;colon && $(touch trap-marker) `touch trap-marker`",
}

func minisignKeys(t *testing.T, dir, name string) (pub, key string) {
	t.Helper()
	pub, key = filepath.Join(dir, name+".pub"), filepath.Join(dir, name+".key")
	if out, err := exec.Command("minisign", "-G", "-W", "-p", pub, "-s", key).CombinedOutput(); err != nil {
		t.Fatalf("minisign -G: %v %s", err, out)
	}
	return
}

func minisignPasswordKeys(t *testing.T, dir, name, password string) (pub, key string) {
	t.Helper()
	pub, key = filepath.Join(dir, name+".pub"), filepath.Join(dir, name+".key")
	cmd := exec.Command("minisign", "-G", "-p", pub, "-s", key)
	cmd.Stdin = strings.NewReader(password + "\n" + password + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("minisign -G password key: %v %s", err, out)
	}
	return
}

func requireMinisign(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("minisign"); err != nil {
		t.Skip("minisign not installed")
	}
}

func testPin(t *testing.T, pub string) string {
	t.Helper()
	b, err := os.ReadFile(pub)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("CROSSLENS_SIGN_PUB_SHA256=%x", sha256.Sum256(b))
}

func TestDistReproducibleSignatures(t *testing.T) {
	requireMinisign(t)
	_, distSh := distEnv(t)
	w, bindir := t.TempDir(), makeBindir(t)
	pub, key := minisignKeys(t, w, "test")
	var first []string
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(w, name)
		rc, out := runDist(w, distSh, bindir, dir, "CROSSLENS_SIGN_KEY="+key,
			"CROSSLENS_SIGN_PUB="+pub, testPin(t, pub))
		if rc != 0 {
			t.Fatalf("exit %d: %s", rc, out)
		}
		for _, file := range []string{"SHA256SUMS", "provenance.json"} {
			data, err := os.ReadFile(filepath.Join(dir, file+".minisig"))
			if err != nil || !strings.Contains(string(data), "\ntrusted comment: crosslens "+file+"\n") {
				t.Errorf("missing reproducible trusted comment for %s", file)
			}
		}
		current := snapshot(t, dir)
		for i, entry := range current {
			current[i] = strings.TrimPrefix(entry, dir)
		}
		if first == nil {
			first = current
		} else if !reflect.DeepEqual(first, current) {
			t.Error("identical inputs produced different signed releases")
		}
	}
}

func TestDistRejectsUntrustedFingerprint(t *testing.T) {
	requireMinisign(t)
	root, distSh := distEnv(t)
	dir, bindir := t.TempDir(), makeBindir(t)
	pub := filepath.Join(dir, "test.pub")
	provenance := filepath.Join(dir, "provenance.json")
	for _, file := range []string{pub, provenance, provenance + ".minisig"} {
		if err := os.WriteFile(file, []byte("fixture\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, pin := range []string{"", strings.Repeat("0", 64), "malformed"} {
		for _, command := range [][]string{
			{distSh, bindir, filepath.Join(dir, "dist")},
			{filepath.Join(root, "npm", "pack.sh"), bindir, filepath.Join(dir, "npm"), provenance, pub},
		} {
			cmd := exec.Command("bash", command...)
			cmd.Env = append(os.Environ(), "CROSSLENS_SIGN_KEY=missing", "CROSSLENS_SIGN_PUB="+pub,
				"CROSSLENS_SIGN_PUB_SHA256="+pin)
			if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "fingerprint refused") {
				t.Errorf("%s must check the independent fingerprint before signing or packing: %s", command[0], out)
			}
			if _, err := os.Lstat(command[2]); !os.IsNotExist(err) {
				t.Error("untrusted input left output")
			}
		}
	}
}

// hostileParent makes a parent directory with a hostile name and returns it.
func hostileParent(t *testing.T, name string) string {
	t.Helper()
	parent := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	return parent
}

// noInjection fails when the injected marker exists in the cwd or the parent.
func noInjection(t *testing.T, cwd, parent string) {
	t.Helper()
	for _, d := range []string{cwd, parent} {
		if _, err := os.Lstat(filepath.Join(d, "trap-marker")); err == nil {
			t.Errorf("injected command ran: trap-marker in %s", d)
		}
	}
}

func TestDistShFailureLeavesNothing(t *testing.T) {
	_, distSh := distEnv(t)
	requireMinisign(t)
	w := t.TempDir()
	pubA, keyA := minisignKeys(t, w, "a")
	pubB, _ := minisignKeys(t, w, "b")
	bindir := makeBindir(t)

	cases := []struct {
		name     string
		key, pub string
		wantRC   int
	}{
		{"sign failure", filepath.Join(w, "missing.key"), pubA, 3},
		{"verify failure", keyA, pubB, 5},
	}
	for _, tc := range cases {
		for _, pn := range hostileParents {
			t.Run(tc.name+"/"+pn, func(t *testing.T) {
				parent := hostileParent(t, pn)
				cwd := t.TempDir()
				rc, out := runDist(cwd, distSh, bindir, filepath.Join(parent, "out"),
					"CROSSLENS_SIGN_KEY="+tc.key, "CROSSLENS_SIGN_PUB="+tc.pub, testPin(t, tc.pub))
				if rc != tc.wantRC {
					t.Errorf("exit %d, want %d\n%s", rc, tc.wantRC, out)
				}
				if left, _ := os.ReadDir(parent); len(left) != 0 {
					names := []string{}
					for _, e := range left {
						names = append(names, e.Name())
					}
					t.Errorf("leftovers in parent: %s", strings.Join(names, ", "))
				}
				noInjection(t, cwd, parent)
			})
		}
	}
}

func TestDistShSuccessPublishesSignedOutput(t *testing.T) {
	_, distSh := distEnv(t)
	requireMinisign(t)
	pub, key := minisignKeys(t, t.TempDir(), "t")
	for _, pn := range hostileParents {
		t.Run(pn, func(t *testing.T) {
			parent := hostileParent(t, pn)
			cwd := t.TempDir()
			rc, out := runDist(cwd, distSh, makeBindir(t), filepath.Join(parent, "out"),
				"CROSSLENS_SIGN_KEY="+key, "CROSSLENS_SIGN_PUB="+pub, testPin(t, pub))
			if rc != 0 {
				t.Fatalf("exit %d, want 0\n%s", rc, out)
			}
			if left, _ := os.ReadDir(parent); len(left) != 1 || left[0].Name() != "out" {
				t.Errorf("parent should hold only out, got %v", left)
			}
			noInjection(t, cwd, parent)
			if err := exec.Command("minisign", "-Vqm", filepath.Join(parent, "out", "SHA256SUMS"), "-p", pub).Run(); err != nil {
				t.Errorf("signature does not verify: %v", err)
			}
		})
	}
}

func TestDistShSuccessPublishesSignedOutputWithPasswordFile(t *testing.T) {
	_, distSh := distEnv(t)
	requireMinisign(t)
	dir := t.TempDir()
	pub, key := minisignPasswordKeys(t, dir, "password", "test-password")
	passwordFile := filepath.Join(dir, "password.txt")
	if err := os.WriteFile(passwordFile, []byte("test-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	parent := hostileParent(t, "password key")
	rc, out := runDist(t.TempDir(), distSh, makeBindir(t), filepath.Join(parent, "out"),
		"CROSSLENS_SIGN_KEY="+key,
		"CROSSLENS_SIGN_PUB="+pub,
		testPin(t, pub),
		"CROSSLENS_SIGN_PASSWORD_FILE="+passwordFile)
	if rc != 0 {
		t.Fatalf("exit %d, want 0\n%s", rc, out)
	}
	if err := exec.Command("minisign", "-Vqm", filepath.Join(parent, "out", "SHA256SUMS"), "-p", pub).Run(); err != nil {
		t.Errorf("signature does not verify: %v", err)
	}
}

// Do not assume the system binary directories exclude minisign.
func pathWithoutSigner(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"basename", "dirname", "stat"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDistShRejectsPasswordFileWithoutMode600(t *testing.T) {
	_, distSh := distEnv(t)
	passwordFile := filepath.Join(t.TempDir(), "password.txt")
	if err := os.WriteFile(passwordFile, []byte("test-password\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rc, out := runDist(t.TempDir(), distSh, makeBindir(t), filepath.Join(t.TempDir(), "out"),
		"CROSSLENS_SIGN_KEY=dummy",
		"CROSSLENS_SIGN_PUB=dummy",
		"CROSSLENS_SIGN_PASSWORD_FILE="+passwordFile,
		"PATH="+pathWithoutSigner(t))
	if rc != 3 {
		t.Fatalf("exit %d, want 3\n%s", rc, out)
	}
	if !strings.Contains(out, "CROSSLENS_SIGN_PASSWORD_FILE must have mode 600") {
		t.Errorf("missing mode error: %s", out)
	}
}

func TestDistShAcceptsMode600BeforeMinisignLookup(t *testing.T) {
	_, distSh := distEnv(t)
	passwordFile := filepath.Join(t.TempDir(), "password.txt")
	if err := os.WriteFile(passwordFile, []byte("test-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rc, out := runDist(t.TempDir(), distSh, makeBindir(t), filepath.Join(t.TempDir(), "out"),
		"CROSSLENS_SIGN_KEY=dummy",
		"CROSSLENS_SIGN_PUB=dummy",
		"CROSSLENS_SIGN_PASSWORD_FILE="+passwordFile,
		"PATH="+pathWithoutSigner(t))
	if rc != 3 {
		t.Fatalf("exit %d, want 3\n%s", rc, out)
	}
	if !strings.Contains(out, "minisign not found") {
		t.Errorf("mode-600 file did not reach minisign lookup: %s", out)
	}
}

func TestDistShAcceptsMode600WithGNUStat(t *testing.T) {
	_, distSh := distEnv(t)
	passwordFile := filepath.Join(t.TempDir(), "password.txt")
	if err := os.WriteFile(passwordFile, []byte("test-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	statDir := t.TempDir()
	statPath := filepath.Join(statDir, "stat")
	const gnuStat = `#!/bin/sh
if [ "$1" = "-c" ] && [ "$2" = "%a" ]; then
  printf '600\n'
  exit 0
fi
if [ "$1" = "-f" ]; then
  printf 'GNU filesystem status\n'
  exit 1
fi
exit 1
`
	if err := os.WriteFile(statPath, []byte(gnuStat), 0o755); err != nil {
		t.Fatal(err)
	}

	rc, out := runDist(t.TempDir(), distSh, makeBindir(t), filepath.Join(t.TempDir(), "out"),
		"CROSSLENS_SIGN_KEY=dummy",
		"CROSSLENS_SIGN_PUB=dummy",
		"CROSSLENS_SIGN_PASSWORD_FILE="+passwordFile,
		"PATH="+statDir+":"+pathWithoutSigner(t))
	if rc != 3 {
		t.Fatalf("exit %d, want 3\n%s", rc, out)
	}
	if !strings.Contains(out, "minisign not found") {
		t.Errorf("mode-600 GNU stat file did not reach minisign lookup: %s", out)
	}
}

func TestSnapshotDetectsChanges(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "f")
	if err := os.WriteFile(f, []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("t1", filepath.Join(root, "l")); err != nil {
		t.Fatal(err)
	}
	base := snapshot(t, root)
	if !reflect.DeepEqual(base, snapshot(t, root)) {
		t.Fatal("snapshot not stable")
	}
	if err := os.WriteFile(f, []byte("bbbb"), 0o644); err != nil { // same size, same mode
		t.Fatal(err)
	}
	if reflect.DeepEqual(base, snapshot(t, root)) {
		t.Error("same-size overwrite not detected")
	}
	if err := os.WriteFile(f, []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("t2", filepath.Join(root, "l")); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(base, snapshot(t, root)) {
		t.Error("symlink retarget not detected")
	}
}

func TestSnapshotWorktreeGitFile(t *testing.T) {
	root := t.TempDir()
	gitFile := filepath.Join(root, ".git")
	if err := os.WriteFile(gitFile, []byte("gitdir: disposable\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(root, "tracked-file")
	if err := os.WriteFile(f, []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "tracked-link")
	if err := os.Symlink("target1", link); err != nil {
		t.Fatal(err)
	}

	base := snapshot(t, root)

	foundFile := false
	foundLink := false
	for _, entry := range base {
		if strings.HasPrefix(entry, f+" ") {
			foundFile = true
		}
		if strings.HasPrefix(entry, link+" ") {
			foundLink = true
		}
		if strings.HasPrefix(entry, gitFile+" ") {
			t.Errorf(".git file should not appear in snapshot, found %s", entry)
		}
	}
	if !foundFile {
		t.Errorf("tracked file %s missing from snapshot: %v", f, base)
	}
	if !foundLink {
		t.Errorf("tracked link %s missing from snapshot: %v", link, base)
	}

	if err := os.WriteFile(f, []byte("bbbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(base, snapshot(t, root)) {
		t.Error("same-size overwrite not detected with worktree .git file")
	}

	if err := os.WriteFile(f, []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target2", link); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(base, snapshot(t, root)) {
		t.Error("symlink retarget not detected with worktree .git file")
	}
}

func TestSnapshotActualWorktree(t *testing.T) {
	root, dist := distEnv(t)
	entries := snapshot(t, root)
	foundDist := false
	for _, entry := range entries {
		if strings.HasPrefix(entry, dist+" ") {
			foundDist = true
			break
		}
	}
	if !foundDist {
		t.Fatalf("actual worktree snapshot (entries=%d) does not include %s", len(entries), dist)
	}
}
