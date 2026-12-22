package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestReleaseCompiler(t *testing.T) {
	// Keep the launch patch and the two container entry points in sync.
	const patch = "1.26.12"
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if !strings.Contains(read("go.mod"), "\ngo "+patch+"\n") {
		t.Error("go.mod does not require the patched release compiler")
	}
	for _, name := range []string{"README.md", "docs/release-notes/v0.1.0-draft.md"} {
		if !strings.Contains(read(name), "Go "+patch+" or later") {
			t.Errorf("%s recommends a different Go version", name)
		}
	}
	var image string
	for _, name := range []string{"tools/release/build.sh", "tools/release/run.sh"} {
		_, after, ok := strings.Cut(read(name), "\nIMAGE=golang:"+patch+"-bookworm@sha256:")
		pin, _, _ := strings.Cut(after, "\n")
		if _, err := hex.DecodeString(pin); !ok || err != nil || len(pin) != 64 || (image != "" && pin != image) {
			t.Errorf("%s must use the same pinned image for Go %s", name, patch)
		}
		image = pin
	}
}

func TestArchiveName(t *testing.T) {
	tests := []struct{ version, npmTarget, want string }{
		{"0.1.0-dev", "darwin-arm64", "crosslens-0.1.0-dev-darwin-arm64.tar.gz"},
		{"0.1.0-dev", "linux-x64", "crosslens-0.1.0-dev-linux-x64.tar.gz"},
		{"0.1.0-dev", "win32-x64", "crosslens-0.1.0-dev-win32-x64.zip"},
		{"1.2.3", "darwin-x64", "crosslens-1.2.3-darwin-x64.tar.gz"},
	}
	for _, tc := range tests {
		got := archiveName(tc.version, tc.npmTarget)
		if got != tc.want {
			t.Errorf("archiveName(%q, %q) = %q, want %q", tc.version, tc.npmTarget, got, tc.want)
		}
	}
}

func TestRunCreatesArchives(t *testing.T) {
	// Build a fake BINDIR.
	bindir := t.TempDir()
	outdir := filepath.Join(t.TempDir(), "out")

	// Determine the current commit for git show.
	commit, _ := requireGit(t)

	sde := time.Now().Unix()
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: sde,
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	// Write fake binaries.
	fakeBin := []byte("fake crosslens binary for testing\n")
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tg.bin), fakeBin, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	code := run([]string{bindir, outdir})
	if code != 0 {
		t.Fatalf("run exited with %d", code)
	}

	// Verify all 5 archives exist.
	for _, tg := range targets {
		name := archiveName(bi.Version, tg.npm)
		path := filepath.Join(outdir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("archive %s not found", name)
		}
	}

	// Verify SHA256SUMS exists and has 5 entries.
	sumsData, err := os.ReadFile(filepath.Join(outdir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(sumsData)), "\n")
	if len(lines) != 5 {
		t.Errorf("SHA256SUMS has %d lines, want 5", len(lines))
	}

	// Verify provenance.json.
	provData, err := os.ReadFile(filepath.Join(outdir, "provenance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prov provenance
	if err := json.Unmarshal(provData, &prov); err != nil {
		t.Fatal(err)
	}
	if prov.Version != bi.Version {
		t.Errorf("provenance version = %q, want %q", prov.Version, bi.Version)
	}
	if prov.Commit != bi.Commit {
		t.Errorf("provenance commit = %q, want %q", prov.Commit, bi.Commit)
	}
	if len(prov.Artifacts) != 5 {
		t.Errorf("provenance has %d artifacts, want 5", len(prov.Artifacts))
	}
	// Artifacts sorted by target.
	for i := 1; i < len(prov.Artifacts); i++ {
		if prov.Artifacts[i-1].Target >= prov.Artifacts[i].Target {
			t.Errorf("artifacts not sorted: %q >= %q", prov.Artifacts[i-1].Target, prov.Artifacts[i].Target)
		}
	}
}

func TestTarGzArchiveContents(t *testing.T) {
	bindir := t.TempDir()
	outdir := filepath.Join(t.TempDir(), "out")

	commit, _ := requireGit(t)

	sde := time.Now().Unix()
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: sde,
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	fakeBin := []byte("fake binary for tar test\n")
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), fakeBin, 0o755)
	}

	code := run([]string{bindir, outdir})
	if code != 0 {
		t.Fatalf("run exited with %d", code)
	}

	// Inspect linux-x64 tar.gz.
	tgz := filepath.Join(outdir, "crosslens-0.1.0-dev-linux-x64.tar.gz")
	f, err := os.Open(tgz)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	gr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gr.Close()

	// gzip header: no name, no time.
	if gr.Name != "" {
		t.Errorf("gzip name = %q, want empty", gr.Name)
	}
	if !gr.ModTime.IsZero() {
		t.Errorf("gzip mod time = %v, want zero", gr.ModTime)
	}

	tr := tar.NewReader(gr)

	wantNames := []string{
		"LICENSE",
		"NOTICE",
		"README.md",
		"SECURITY.md",
		"THIRD_PARTY.md",
		"THIRD_PARTY_NOTICES",
		"crosslens",
		"third_party/cloudflare/security-audit-skill/LICENSE",
		"third_party/github.com/santhosh-tekuri/jsonschema/v6/LICENSE",
		"third_party/golang.org/x/text/LICENSE",
		"third_party/lexend/LICENSE",
		"third_party/literata/LICENSE",
		"third_party/schemas/LICENSE.md",
	}
	sort.Strings(wantNames)

	var gotNames []string
	mtime := time.Unix(sde, 0)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		gotNames = append(gotNames, hdr.Name)

		if hdr.Uid != 0 {
			t.Errorf("tar entry %s: uid = %d, want 0", hdr.Name, hdr.Uid)
		}
		if hdr.Gid != 0 {
			t.Errorf("tar entry %s: gid = %d, want 0", hdr.Name, hdr.Gid)
		}
		if hdr.Uname != "" {
			t.Errorf("tar entry %s: uname = %q, want empty", hdr.Name, hdr.Uname)
		}
		if hdr.Gname != "" {
			t.Errorf("tar entry %s: gname = %q, want empty", hdr.Name, hdr.Gname)
		}
		if !hdr.ModTime.Equal(mtime) {
			t.Errorf("tar entry %s: modtime = %v, want %v", hdr.Name, hdr.ModTime, mtime)
		}
		if len(hdr.PAXRecords) > 0 {
			t.Errorf("tar entry %s: has PAX records: %v", hdr.Name, hdr.PAXRecords)
		}
		if hdr.Name == "crosslens" {
			if hdr.Mode != 0o755 {
				t.Errorf("crosslens mode = %o, want 0755", hdr.Mode)
			}
		} else if hdr.Mode != 0o644 {
			t.Errorf("tar entry %s: mode = %o, want 0644", hdr.Name, hdr.Mode)
		}
	}

	if len(gotNames) != len(wantNames) {
		t.Errorf("got %d tar entries, want %d", len(gotNames), len(wantNames))
	}
	for i := range gotNames {
		if gotNames[i] != wantNames[i] {
			t.Errorf("tar entry %d: %q, want %q", i, gotNames[i], wantNames[i])
		}
	}
}

func TestZipArchiveContents(t *testing.T) {
	bindir := t.TempDir()
	outdir := filepath.Join(t.TempDir(), "out")

	commit, _ := requireGit(t)

	sde := time.Now().Unix()
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: sde,
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	fakeBin := []byte("fake binary for zip test\n")
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), fakeBin, 0o755)
	}

	code := run([]string{bindir, outdir})
	if code != 0 {
		t.Fatalf("run exited with %d", code)
	}

	// Inspect win32-x64 zip.
	zp := filepath.Join(outdir, "crosslens-0.1.0-dev-win32-x64.zip")
	zr, err := zip.OpenReader(zp)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	wantNames := []string{
		"LICENSE",
		"NOTICE",
		"README.md",
		"SECURITY.md",
		"THIRD_PARTY.md",
		"THIRD_PARTY_NOTICES",
		"crosslens.exe",
		"third_party/cloudflare/security-audit-skill/LICENSE",
		"third_party/github.com/santhosh-tekuri/jsonschema/v6/LICENSE",
		"third_party/golang.org/x/text/LICENSE",
		"third_party/lexend/LICENSE",
		"third_party/literata/LICENSE",
		"third_party/schemas/LICENSE.md",
	}
	sort.Strings(wantNames)

	var gotNames []string
	mtime := time.Unix(sde, 0)
	for _, f := range zr.File {
		gotNames = append(gotNames, f.Name)
		if !f.Modified.Equal(mtime) {
			t.Errorf("zip entry %s: modified = %v, want %v", f.Name, f.Modified, mtime)
		}
		mode := f.Mode()
		if f.Name == "crosslens.exe" {
			if mode.Perm() != 0o755 {
				t.Errorf("crosslens.exe mode = %o, want 0755", mode.Perm())
			}
		} else if mode.Perm() != 0o644 {
			t.Errorf("zip entry %s: mode = %o, want 0644", f.Name, mode.Perm())
		}
	}

	if len(gotNames) != len(wantNames) {
		t.Errorf("got %d zip entries, want %d", len(gotNames), len(wantNames))
	}
	for i := range gotNames {
		if gotNames[i] != wantNames[i] {
			t.Errorf("zip entry %d: %q, want %q", i, gotNames[i], wantNames[i])
		}
	}
}

func TestSHA256SUMSVerify(t *testing.T) {
	bindir := t.TempDir()
	outdir := filepath.Join(t.TempDir(), "out")

	commit, _ := requireGit(t)

	sde := time.Now().Unix()
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: sde,
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	fakeBin := []byte("fake binary for sums test\n")
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), fakeBin, 0o755)
	}

	code := run([]string{bindir, outdir})
	if code != 0 {
		t.Fatalf("run exited with %d", code)
	}

	// Verify each line of SHA256SUMS matches the file.
	sumsData, err := os.ReadFile(filepath.Join(outdir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(sumsData)), "\n") {
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 {
			t.Errorf("SHA256SUMS malformed line: %q", line)
			continue
		}
		wantHash := parts[0]
		filename := parts[1]
		data, err := os.ReadFile(filepath.Join(outdir, filename))
		if err != nil {
			t.Errorf("SHA256SUMS file %s not found", filename)
			continue
		}
		h := sha256.Sum256(data)
		gotHash := hex.EncodeToString(h[:])
		if gotHash != wantHash {
			t.Errorf("%s: SHA256SUMS hash %s, file hash %s", filename, wantHash, gotHash)
		}
	}
}

func TestBinarySHA256InProvenance(t *testing.T) {
	bindir := t.TempDir()
	outdir := filepath.Join(t.TempDir(), "out")

	commit, _ := requireGit(t)

	sde := time.Now().Unix()
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: sde,
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	// Write unique binary per target so we can check each.
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), []byte("binary-"+tg.npm+"\n"), 0o755)
	}

	code := run([]string{bindir, outdir})
	if code != 0 {
		t.Fatalf("run exited with %d", code)
	}

	provData, err := os.ReadFile(filepath.Join(outdir, "provenance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prov provenance
	if err := json.Unmarshal(provData, &prov); err != nil {
		t.Fatal(err)
	}

	for _, a := range prov.Artifacts {
		// Re-read the binary from bindir and check its hash.
		var binName string
		for _, tg := range targets {
			if tg.npm == a.Target {
				binName = tg.bin
				break
			}
		}
		binData, err := os.ReadFile(filepath.Join(bindir, a.Target, binName))
		if err != nil {
			t.Fatal(err)
		}
		wantHash := sha256Sum(binData)
		if a.BinarySHA256 != wantHash {
			t.Errorf("%s: binary_sha256 = %s, want %s", a.Target, a.BinarySHA256, wantHash)
		}
		// Also check archive_sha256 matches the actual archive file.
		archiveData, err := os.ReadFile(filepath.Join(outdir, a.Archive))
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(archiveData)
		wantArchiveHash := hex.EncodeToString(h[:])
		if a.ArchiveSHA256 != wantArchiveHash {
			t.Errorf("%s: archive_sha256 = %s, want %s", a.Target, a.ArchiveSHA256, wantArchiveHash)
		}
	}
}

func TestRunRejectsOutputInsideRepository(t *testing.T) {
	// Test that dist.sh rejects an outdir inside the repository.
	// This test invokes dist.sh itself, which contains the containment guard.
	commit, repoRoot := requireGit(t)

	// Create a fake BINDIR outside the repository.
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
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: time.Now().Unix(),
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	// dist.sh must exist at the expected repo-relative path.
	distSh := filepath.Join(repoRoot, "tools", "release", "dist.sh")
	if _, err := os.Stat(distSh); os.IsNotExist(err) {
		t.Skipf("dist.sh not found at %s", distSh)
	}

	tests := []struct {
		name   string
		outdir string
		wantRC int
	}{
		{"relative inside repo", "test-relative-out", 2},
		{"absolute inside repo", filepath.Join(repoRoot, "test-abs-out"), 2},
		{"dot-segment inside repo", filepath.Join(repoRoot, "sub", "..", "test-dot-out"), 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outPath := tc.outdir
			if !filepath.IsAbs(tc.outdir) {
				outPath = filepath.Join(repoRoot, tc.outdir)
			}
			// Clean up any leftover from previous runs.
			os.RemoveAll(outPath)

			cmd := exec.Command("bash", distSh, bindir, tc.outdir)
			cmd.Env = append(os.Environ(),
				"CROSSLENS_SIGN_KEY=dummy",
				"CROSSLENS_SIGN_PUB=dummy",
			)
			out, _ := cmd.CombinedOutput()
			rc := cmd.ProcessState.ExitCode()

			if rc != tc.wantRC {
				t.Errorf("dist.sh %s: exit %d, want %d\noutput: %s", tc.name, rc, tc.wantRC, string(out))
			}

			// Verify no files were written to the repository.
			if _, err := os.Stat(outPath); err == nil {
				entries, _ := os.ReadDir(outPath)
				if len(entries) > 0 {
					t.Errorf("dist.sh wrote %d files inside the repository at %s", len(entries), outPath)
				}
			}
			os.RemoveAll(outPath)
		})
	}
}

func TestRunRejectsInvalidBindir(t *testing.T) {
	// Extra file in BINDIR.
	bindir := t.TempDir()
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), []byte("fake\n"), 0o755)
	}
	commit, _ := requireGit(t)
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: time.Now().Unix(),
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	// Extra file.
	if err := os.WriteFile(filepath.Join(bindir, "EXTRA"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := run([]string{bindir, filepath.Join(t.TempDir(), "out")}); c != 1 {
		t.Errorf("extra file in BINDIR: exit %d, want 1", c)
	}
}

func TestRunRejectsSymlinkBinary(t *testing.T) {
	bindir := t.TempDir()
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), []byte("fake\n"), 0o755)
	}
	commit, _ := requireGit(t)
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: time.Now().Unix(),
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	// Replace darwin-arm64 binary with a symlink.
	binPath := filepath.Join(bindir, "darwin-arm64", "crosslens")
	if err := os.Rename(binPath, binPath+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("crosslens.real", binPath); err != nil {
		t.Fatal(err)
	}

	if c := run([]string{bindir, filepath.Join(t.TempDir(), "out")}); c != 1 {
		t.Errorf("symlink binary in BINDIR: exit %d, want 1", c)
	}
}

func TestRunRejectsExistingOutdir(t *testing.T) {
	bindir := t.TempDir()
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), []byte("fake\n"), 0o755)
	}
	commit, _ := requireGit(t)
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: time.Now().Unix(),
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	// Pre-create outdir.
	outdir := filepath.Join(t.TempDir(), "existing")
	if err := os.MkdirAll(outdir, 0o755); err != nil {
		t.Fatal(err)
	}

	if c := run([]string{bindir, outdir}); c != 2 {
		t.Errorf("existing outdir: exit %d, want 2", c)
	}
}

func TestRunPreflightPreventsPartialOutput(t *testing.T) {
	// If a binary is missing, no output files should be created.
	bindir := t.TempDir()
	for _, tg := range targets {
		dir := filepath.Join(bindir, tg.npm)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tg.bin), []byte("fake\n"), 0o755)
	}
	// Remove one binary.
	os.Remove(filepath.Join(bindir, "win32-x64", "crosslens.exe"))

	commit, _ := requireGit(t)
	bi := buildInfo{
		Version:         "0.1.0-dev",
		Commit:          commit,
		SourceDateEpoch: time.Now().Unix(),
		GoVersion:       "go1.26.6",
		Image:           "test",
	}
	writeBuildInfo(t, filepath.Join(bindir, "build.json"), &bi)

	outdir := filepath.Join(t.TempDir(), "should-not-exist")
	rc := run([]string{bindir, outdir})
	if rc == 0 {
		t.Errorf("missing binary: exit 0, want non-zero")
	}

	// Verify outdir was not created (no partial output).
	if _, err := os.Stat(outdir); err == nil {
		entries, _ := os.ReadDir(outdir)
		t.Errorf("missing binary left %d files in outdir", len(entries))
	}
}

func TestRunUsageErrors(t *testing.T) {
	if c := run([]string{}); c != 2 {
		t.Errorf("no args: exit %d, want 2", c)
	}
	if c := run([]string{"a"}); c != 2 {
		t.Errorf("one arg: exit %d, want 2", c)
	}
	if c := run([]string{"a", "b", "c"}); c != 2 {
		t.Errorf("three args: exit %d, want 2", c)
	}
}

// Helpers

// requireGit skips t when the tree is not a git checkout (a source tarball,
// for example) and returns the current commit and repository root for tests
// that need them.
func requireGit(t *testing.T) (commit, repoRoot string) {
	t.Helper()
	repoRoot, err := runGitCmd("rev-parse", "--show-toplevel")
	if err != nil {
		t.Skipf("not in a git repository: %v", err)
	}
	commit, err = currentCommit()
	if err != nil {
		t.Skipf("not in a git repository: %v", err)
	}
	return commit, repoRoot
}

func currentCommit() (string, error) {
	cmd := exec.Command("git", "rev-parse", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func runGitCmd(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func writeBuildInfo(t *testing.T, path string, bi *buildInfo) {
	t.Helper()
	data, err := json.Marshal(bi)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNOTICEIncluded(t *testing.T) {
	// Verify NOTICE appears in the textFiles list that mkdist packages into every archive.
	for _, tf := range textFiles {
		if tf == "NOTICE" {
			return
		}
	}
	t.Fatal("NOTICE is missing from textFiles: every archive must carry NOTICE")
}
