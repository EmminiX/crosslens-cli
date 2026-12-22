package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// scrubGitEnv removes the variables git sets for a hook (GIT_INDEX_FILE, GIT_DIR and the rest). A
// test run from a hook would otherwise rewrite the real index, not its own.
func scrubGitEnv() {
	out, _ := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	for _, v := range strings.Fields(string(out)) {
		os.Unsetenv(v)
	}
}

func gitIn(t *testing.T, args ...string) {
	t.Helper()
	scrubGitEnv()
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func gitAs(t *testing.T, name, email string, args ...string) {
	gitWithIdentities(t, name, email, name, email, args...)
}

func gitWithIdentities(t *testing.T, authorName, authorEmail, committerName, committerEmail string, args ...string) {
	t.Helper()
	scrubGitEnv()
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME="+authorName, "GIT_AUTHOR_EMAIL="+authorEmail,
		"GIT_COMMITTER_NAME="+committerName, "GIT_COMMITTER_EMAIL="+committerEmail)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// repo makes a git repository in a temp dir, enters it and points the deny list at one made-up term.
func repo(t *testing.T) string {
	t.Helper()
	scrubGitEnv()
	dir := t.TempDir()
	t.Chdir(dir)
	gitIn(t, "init", "-q")
	list := filepath.Join(t.TempDir(), "deny.txt")
	writeFile(t, list, "# list\n"+term+"\n")
	t.Setenv("CROSSLENS_DENYLIST", list)
	return dir
}

func do(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	rc := run(args, &out, &errb)
	return rc, out.String(), errb.String()
}

func TestDenylistMissingOrEmptyIsExit3(t *testing.T) {
	repo(t)
	empty := filepath.Join(t.TempDir(), "empty.txt")
	writeFile(t, empty, "# only a comment\n\n")
	for name, val := range map[string]string{"unset": "", "missing": "/nonexistent/list.txt", "empty": empty} {
		t.Setenv("CROSSLENS_DENYLIST", val)
		if rc, _, _ := do("--tree"); rc != 3 {
			t.Errorf("%s deny list: want exit 3, got %d", name, rc)
		}
		if rc, _, _ := do("--selftest"); rc != 3 {
			t.Errorf("%s deny list, selftest: want exit 3, got %d", name, rc)
		}
	}
	if rc, _, errs := do("--public-only", "--tree"); rc != 0 || !strings.Contains(errs, "NOT the release check") {
		t.Errorf("public-only: want exit 0 and the warning, got %d %q", rc, errs)
	}
}

func TestTreeScansTheIndexNotTheDisk(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "ok.md"), "clean\n")
	gitIn(t, "add", "ok.md")
	rc, out, _ := do("--json", "--tree")
	var rep report
	json.Unmarshal([]byte(out), &rep)
	if rc != 0 || rep.Hits != 0 || rep.Scanned != 1 || rep.Denylist != 1 {
		t.Fatalf("clean tree: rc %d %+v", rc, rep)
	}
	writeFile(t, filepath.Join(dir, "bad.md"), "x\n"+term+"\n")
	gitIn(t, "add", "bad.md")
	writeFile(t, filepath.Join(dir, "bad.md"), "scrubbed on disk after staging\n")
	rc, out, _ = do("--tree")
	if rc != 1 || !strings.Contains(out, "bad.md:2: denylist entry 2") || strings.Contains(out, term) {
		t.Fatalf("planted staged violation: rc %d out %q", rc, out)
	}
}

func TestHistoryFindsDeletedFilesAndMessages(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "a.md"), term+"\n")
	gitIn(t, "add", "a.md")
	gitIn(t, "commit", "-q", "-m", "first")
	gitIn(t, "rm", "-q", "a.md")
	gitIn(t, "commit", "-q", "-m", "second")
	if rc, _, _ := do("--tree"); rc != 0 {
		t.Fatalf("the tree is clean after the delete, got rc %d", rc)
	}
	if rc, out, _ := do("--history"); rc != 1 || !strings.Contains(out, "a.md:1: denylist") {
		t.Fatalf("history must still find the deleted blob: rc %d %q", rc, out)
	}
	gitIn(t, "commit", "-q", "--allow-empty", "-m", "about "+term)
	_, out, _ := do("--history")
	if !strings.Contains(out, "commit ") {
		t.Fatalf("history must scan commit messages: %q", out)
	}
}

func TestHistoryScansTagMessagesAndRefNames(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "a.md"), "clean\n")
	gitIn(t, "add", "a.md")
	gitIn(t, "commit", "-q", "-m", "first")

	// Create a branch whose name carries the planted term.
	gitIn(t, "branch", "feature-"+term)

	// Create an annotated tag whose message carries the planted term.
	writeFile(t, filepath.Join(dir, "b.md"), "another\n")
	gitIn(t, "add", "b.md")
	gitIn(t, "commit", "-q", "-m", "second")
	gitIn(t, "tag", "-a", "v1.0", "-m", "release "+term)

	rc, out, _ := do("--history")
	if rc != 1 {
		t.Fatalf("history with planted term in ref name and tag message: want exit 1, got %d\n%s", rc, out)
	}
	// The ref name carries the term, so its path is redacted; the hit is a line-0 name scan.
	if !strings.Contains(out, ":0: denylist") {
		t.Errorf("branch name not caught (want a line-0 denylist hit): %q", out)
	}
	// The annotated tag message is scanned as a tag path.
	if !strings.Contains(out, "tag ") || !strings.Contains(out, "denylist") {
		t.Errorf("tag message not caught: %q", out)
	}
	for _, leak := range []string{term[:7], term[7:]} {
		if strings.Contains(out, leak) {
			t.Errorf("output leaks the term %q: %q", leak, out)
		}
	}
}

func TestHistoryCleanRepoPasses(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "a.md"), "clean\n")
	gitIn(t, "add", "a.md")
	gitIn(t, "commit", "-q", "-m", "first")
	if rc, out, _ := do("--history"); rc != 0 {
		t.Fatalf("clean history: rc %d %q", rc, out)
	}
}

func TestHistoryReleaseAuthorOwnerExemption(t *testing.T) {
	const (
		owner        = "Release Owner"
		releaseEmail = "157380621+owner@users.noreply.github.com"
		release      = owner + " <" + releaseEmail + ">"
	)
	commit := func(t *testing.T, name, email, message string) {
		t.Helper()
		dir := repo(t)
		list := filepath.Join(t.TempDir(), "deny.txt")
		writeFile(t, list, "owner:"+owner+"\n")
		t.Setenv("CROSSLENS_DENYLIST", list)
		writeFile(t, filepath.Join(dir, "clean.md"), "clean\n")
		gitIn(t, "add", "clean.md")
		gitAs(t, name, email, "commit", "-q", "-m", message)
	}
	t.Run("release author metadata passes", func(t *testing.T) {
		commit(t, owner, releaseEmail, "clean")
		t.Setenv("CROSSLENS_RELEASE_AUTHOR", release)
		if rc, out, _ := do("--history"); rc != 0 {
			t.Fatalf("release author metadata: rc %d %q", rc, out)
		} else {
			t.Logf("raw history output: %q", out)
		}
	})
	t.Run("release author message still hits", func(t *testing.T) {
		commit(t, owner, releaseEmail, "about "+owner)
		t.Setenv("CROSSLENS_RELEASE_AUTHOR", release)
		if rc, out, _ := do("--history"); rc != 1 || !strings.Contains(out, "commit ") {
			t.Fatalf("release author message: rc %d %q", rc, out)
		} else {
			t.Logf("raw history output: %q", out)
		}
	})
	t.Run("different author still hits", func(t *testing.T) {
		commit(t, owner, "other@example.com", "clean")
		t.Setenv("CROSSLENS_RELEASE_AUTHOR", release)
		if rc, out, _ := do("--history"); rc != 1 || !strings.Contains(out, "commit ") {
			t.Fatalf("different author: rc %d %q", rc, out)
		} else {
			t.Logf("raw history output: %q", out)
		}
	})
	t.Run("different committer still hits", func(t *testing.T) {
		dir := repo(t)
		list := filepath.Join(t.TempDir(), "deny.txt")
		writeFile(t, list, "owner:"+owner+"\n")
		t.Setenv("CROSSLENS_DENYLIST", list)
		t.Setenv("CROSSLENS_RELEASE_AUTHOR", release)
		writeFile(t, filepath.Join(dir, "clean.md"), "clean\n")
		gitIn(t, "add", "clean.md")
		gitWithIdentities(t, owner, releaseEmail, owner, "other@example.com", "commit", "-q", "-m", "clean")
		if rc, out, _ := do("--history"); rc != 1 || !strings.Contains(out, "commit ") {
			t.Fatalf("different committer: rc %d %q", rc, out)
		}
	})
	t.Run("release author address still hits", func(t *testing.T) {
		const addressOwner = "owner-address"
		email := addressOwner + "@users.noreply.github.com"
		dir := repo(t)
		list := filepath.Join(t.TempDir(), "deny.txt")
		writeFile(t, list, "owner:"+addressOwner+"\n")
		t.Setenv("CROSSLENS_DENYLIST", list)
		t.Setenv("CROSSLENS_RELEASE_AUTHOR", owner+" <"+email+">")
		writeFile(t, filepath.Join(dir, "clean.md"), "clean\n")
		gitIn(t, "add", "clean.md")
		gitAs(t, owner, email, "commit", "-q", "-m", "clean")
		if rc, out, _ := do("--history"); rc != 1 || strings.Count(out, "denylist entry") != 2 {
			t.Fatalf("release author address: rc %d %q", rc, out)
		}
	})
	t.Run("unset release author still hits", func(t *testing.T) {
		commit(t, owner, releaseEmail, "clean")
		t.Setenv("CROSSLENS_RELEASE_AUTHOR", "")
		if rc, out, _ := do("--history"); rc != 1 || !strings.Contains(out, "commit ") {
			t.Fatalf("unset release author: rc %d %q", rc, out)
		} else {
			t.Logf("raw history output: %q", out)
		}
	})
}

func TestArchiveEntriesAndBinaryStrings(t *testing.T) {
	repo(t)
	dist := t.TempDir()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	body := append([]byte{0x7f, 'E', 'L', 'F', 0xff, 0x00, 0x01}, []byte("build "+term+" path")...)
	tw.WriteHeader(&tar.Header{Name: "pkg/crosslens", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	tw.Write(body)
	tw.Close()
	zw.Close()
	writeFile(t, filepath.Join(dist, "x.tar.gz"), buf.String())
	if rc, out, _ := do("--archives", dist); rc != 1 || !strings.Contains(out, "pkg/crosslens:2: denylist") {
		t.Fatalf("a term inside a binary in an archive must be found: rc %d %q", rc, out)
	}
}

func TestArchiveMembersUseOneScanner(t *testing.T) {
	repo(t)
	dist := t.TempDir()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	homePrefix := string(rune(0x7e)) + string(rune(0x2f))
	body := append([]byte{0x7f, 'E', 'L', 'F', 0x00}, []byte("unicode "+string(rune(0x2014))+" "+homePrefix+"release-work/src")...)
	for _, entry := range []struct {
		name string
		body []byte
	}{
		{"pkg/crosslens", body},
		{"pkg/README.md", []byte("clean text\n")},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0o644, Size: int64(len(entry.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dist, "x.tar.gz"), buf.String())
	rc, out, _ := do("--json", "--archives", dist)
	var rep report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if rc != 1 || rep.BinaryMembers != 1 || rep.TextMembers != 1 || rep.Hits != 1 {
		t.Fatalf("archive member routing: rc %d report %+v", rc, rep)
	}
	hit := rep.HitList[0]
	if hit.File != "pkg/crosslens" || hit.Class != "home-path" || !hit.Binary {
		t.Fatalf("binary member hit: %+v", hit)
	}
}

func TestArchiveMemberClassifiesBinaryContent(t *testing.T) {
	distributionFile := func(t *testing.T, body []byte) string {
		t.Helper()
		dist := t.TempDir()
		writeFile(t, filepath.Join(dist, "pkg/member"), string(body))
		return dist
	}
	check := func(t *testing.T, body []byte, wantRC, wantBinary, wantText, wantHits int, wantClass string, wantHitBinary bool) {
		t.Helper()
		repo(t)
		rc, out, _ := do("--json", "--archives", distributionFile(t, body))
		var rep report
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatal(err)
		}
		if rc != wantRC || rep.BinaryMembers != wantBinary || rep.TextMembers != wantText || rep.Hits != wantHits {
			t.Fatalf("archive report: rc %d report %+v", rc, rep)
		}
		if wantHits > 0 && (len(rep.HitList) != 1 || rep.HitList[0].Class != wantClass || rep.HitList[0].Binary != wantHitBinary) {
			t.Fatalf("archive hit: %+v", rep.HitList)
		}
	}

	binaryPrefix := []byte{0x7f, 'E', 'L', 'F', 0x00}
	dashEscape := string(rune(0x5c)) + "u2014"
	homePrefix := string(rune(0x7e)) + string(rune(0x2f))
	t.Run("binary em dash is ignored", func(t *testing.T) {
		check(t, append(binaryPrefix, []byte("unicode "+dashEscape+" table")...), 0, 1, 0, 0, "", false)
	})
	t.Run("binary denylist term is retained", func(t *testing.T) {
		check(t, append(binaryPrefix, []byte("build "+term)...), 1, 1, 0, 1, "denylist", true)
	})
	t.Run("binary home path is retained", func(t *testing.T) {
		check(t, append(binaryPrefix, []byte(homePrefix+"release-work/src")...), 1, 1, 0, 1, "home-path", true)
	})
	for platform, path := range map[string]string{
		"macos":   "/Us" + "ers/someone/build",
		"linux":   "/ho" + "me/someone/build",
		"windows": "C:" + "\\Users\\someone\\build",
	} {
		t.Run("binary absolute path "+platform, func(t *testing.T) {
			check(t, append(binaryPrefix, []byte(path)...), 1, 1, 0, 1, "abs-path", true)
		})
	}
	t.Run("binary dot home path is retained", func(t *testing.T) {
		check(t, append(binaryPrefix, []byte(homePrefix+".ssh/id_rsa")...), 1, 1, 0, 1, "home-path", true)
	})
	t.Run("binary short path segments are retained", func(t *testing.T) {
		check(t, append(binaryPrefix, []byte(homePrefix+"go/pkg/mod/x")...), 1, 1, 0, 1, "home-path", true)
	})
	t.Run("binary path after punctuation is retained", func(t *testing.T) {
		check(t, append(binaryPrefix, []byte("PATH=/bin:"+homePrefix+"go/pkg/mod/x")...), 1, 1, 0, 1, "home-path", true)
	})
	t.Run("text em dash is retained", func(t *testing.T) {
		check(t, []byte("release notes "+dashEscape+" text"), 1, 0, 1, 1, "em-dash", false)
	})
}

func TestAllowlistTreeOffList(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nok.md\ndocs/**\nrelease/allowlist.txt\n[archives]\ncrosslens\n")
	writeFile(t, filepath.Join(dir, "ok.md"), "x\n")
	writeFile(t, filepath.Join(dir, "docs/a/b.md"), "x\n")
	gitIn(t, "add", ".")
	if rc, _, _ := do("--allowlist", "release/allowlist.txt", "--tree"); rc != 0 {
		t.Fatalf("every path is on the list, got rc %d", rc)
	}
	writeFile(t, filepath.Join(dir, ".agent/x.md"), "x\n")
	gitIn(t, "add", ".")
	rc, out, _ := do("--allowlist", "release/allowlist.txt", "--json", "--tree")
	var rep allowReport
	json.Unmarshal([]byte(out), &rep)
	if rc != 1 || rep.OffList != 1 || rep.Paths[0] != ".agent/x.md" {
		t.Fatalf("planted off-list path: rc %d %+v", rc, rep)
	}
}

func TestAllowlistArchiveEntries(t *testing.T) {
	up := string([]byte{46, 46})
	shipped, err := os.ReadFile(filepath.Join(up, up, "release", "allowlist.txt"))
	if err != nil {
		t.Fatal(err)
	}
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[archives]\n**/LICENSE\n")
	dist := t.TempDir()
	writeFile(t, filepath.Join(dist, "x.tar"), string(tarOf(t,
		reg("third_party/schemas/LICENSE.md", "license\n"),
		reg("third_party/schemas/off-list.txt", "clean\n"),
	)))
	rc, out, _ := do("--allowlist", "release/allowlist.txt", "--json", "--archives", dist)
	var rep allowReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if rc != 1 || rep.Scanned != 2 || rep.OffList != 2 {
		t.Fatalf("old archive policy: rc %d report %+v", rc, rep)
	}
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), string(shipped))
	rc, out, _ = do("--allowlist", "release/allowlist.txt", "--json", "--archives", dist)
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if rc != 1 || rep.Scanned != 2 || rep.OffList != 1 || len(rep.Paths) != 1 || rep.Paths[0] != "third_party/schemas/off-list.txt" {
		t.Fatalf("archive policy distinction: rc %d report %+v", rc, rep)
	}
}

func TestRepackedArchiveKeepsOwnerAndAllowlistPaths(t *testing.T) {
	dir := repo(t)
	owner := "Release" + " Owner"
	deny := filepath.Join(t.TempDir(), "deny.txt")
	writeFile(t, deny, "owner:"+owner+"\n")
	t.Setenv("CROSSLENS_DENYLIST", deny)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[archives]\nREADME.md\n[owner]\nREADME.md\n")
	dist := t.TempDir()
	writeFile(t, filepath.Join(dist, "x.tar"), string(tarOf(t,
		reg("./README.md", owner+"\n"),
		reg("./notes.txt", "clean\n"),
	)))
	rc, out, _ := do("--json", "--archives", dist)
	var scan report
	if err := json.Unmarshal([]byte(out), &scan); err != nil {
		t.Fatal(err)
	}
	if rc != 0 || scan.Hits != 0 {
		t.Fatalf("repacked scan: rc %d report %+v", rc, scan)
	}
	rc, out, _ = do("--allowlist", "release/allowlist.txt", "--json", "--archives", dist)
	var allowed allowReport
	if err := json.Unmarshal([]byte(out), &allowed); err != nil {
		t.Fatal(err)
	}
	if rc != 1 || allowed.OffList != 1 || len(allowed.Paths) != 1 || allowed.Paths[0] != "notes.txt" {
		t.Fatalf("repacked allowlist: rc %d report %+v", rc, allowed)
	}
}

func TestRepackedArchiveKeepsUnsafePathsLiteral(t *testing.T) {
	dir := repo(t)
	owner := "Release" + " Owner"
	deny := filepath.Join(t.TempDir(), "deny.txt")
	writeFile(t, deny, "owner:"+owner+"\n")
	t.Setenv("CROSSLENS_DENYLIST", deny)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[archives]\nREADME.md\n[owner]\nREADME.md\n")
	up := string([]byte{46, 46})
	unsafe := []string{up + "/README.md", "./" + up + "/README.md", "/README.md", "x/" + up + "/README.md", "docs/./README.md"}
	for _, name := range unsafe {
		dist := t.TempDir()
		writeFile(t, filepath.Join(dist, "x.tar"), string(tarOf(t, reg(name, owner+"\n"))))
		rc, out, _ := do("--json", "--archives", dist)
		var scan report
		if err := json.Unmarshal([]byte(out), &scan); err != nil {
			t.Fatal(err)
		}
		if name == "docs/./README.md" {
			if rc != 1 || len(scan.HitList) != 1 || scan.HitList[0].Entry != 1 {
				t.Fatalf("%q lost its owner check: rc %d report %+v", name, rc, scan)
			}
		} else if rc != 1 || len(scan.HitList) != 1 || scan.HitList[0].Class != "unsafe-path" || scan.HitList[0].File != strings.TrimPrefix(name, "./") {
			t.Fatalf("%q was not refused as an unsafe path: rc %d report %+v", name, rc, scan)
		}
		rc, out, _ = do("--allowlist", "release/allowlist.txt", "--json", "--archives", dist)
		var allowed allowReport
		if err := json.Unmarshal([]byte(out), &allowed); err != nil {
			t.Fatal(err)
		}
		if rc != 1 || allowed.OffList != 1 {
			t.Fatalf("%q matched the exact archive policy: rc %d report %+v", name, rc, allowed)
		}
	}
}

func TestArchiveUnsafeMemberNamesAreRefusedBeforeAllowlist(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[archives]\n**/README.md\n")
	up := string([]byte{46, 46})
	for _, name := range []string{up + "/README.md", "/README.md"} {
		dist := t.TempDir()
		writeFile(t, filepath.Join(dist, "x.tar"), string(tarOf(t, reg(name, "clean\n"))))
		rc, out, _ := do("--json", "--archives", dist)
		var rep report
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatal(err)
		}
		if rc != 1 || len(rep.HitList) != 1 || rep.HitList[0].Class != "unsafe-path" || rep.HitList[0].File != name {
			t.Fatalf("%q: rc %d report %+v", name, rc, rep)
		}
		rc, _, _ = do("--allowlist", "release/allowlist.txt", "--archives", dist)
		if rc != 1 {
			t.Fatalf("%q matched the archive allowlist", name)
		}
	}
}

func TestArchiveContainerPaddingIsScanned(t *testing.T) {
	repo(t)
	b := tarOf(t, reg("README.md", "clean"))
	copy(b[512+len("clean"):], term)
	rc, out := scanArchive(t, "x.tar", b)
	if rc != 1 || !strings.Contains(out, "denylist") {
		t.Fatalf("tar padding: rc %d output %q", rc, out)
	}
}

func TestArchiveContainersCoverUnparsedBytes(t *testing.T) {
	repo(t)
	rechecksum := func(b []byte) {
		for i := 148; i < 156; i++ {
			b[i] = ' '
		}
		var sum int
		for _, c := range b[:512] {
			sum += int(c)
		}
		copy(b[148:156], []byte(fmt.Sprintf("%06o\x00 ", sum)))
	}
	base256 := tarOf(t, reg("first", "clean"), reg("second", "clean"))
	base256[124] = 0x80
	for i := 125; i < 136; i++ {
		base256[i] = 0
	}
	base256[135] = 5
	rechecksum(base256)
	copy(base256[1536+5:], term)

	linkSize := tarOf(t, tent{h: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "clean"}}, reg("second", "clean"))
	copy(linkSize[124:136], []byte("00000000005\x00"))
	rechecksum(linkSize)
	copy(linkSize[1024+5:], term)

	header := tarOf(t, reg("clean", "body"))
	copy(header[500:], term)
	rechecksum(header)

	for name, b := range map[string][]byte{
		"base-256-size": base256,
		"link-size":     linkSize,
		"header-tail":   header,
	} {
		if rc, out := scanArchive(t, name+".tar", b); rc != 1 || !strings.Contains(out, "denylist") {
			t.Errorf("%s: want denylist, got %d: %s", name, rc, out)
		}
	}
}

func TestZipContainersCoverBytesOutsideMembers(t *testing.T) {
	repo(t)
	zipWithHeader := func(h zip.FileHeader) []byte {
		var b bytes.Buffer
		zw := zip.NewWriter(&b)
		w, err := zw.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("clean")); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	name := strings.Repeat("x", len(term))
	localName := zipWithHeader(zip.FileHeader{Name: name, Method: zip.Store})
	copy(localName[30:], term)

	extra := append([]byte{1, 0, byte(len(term)), 0}, []byte(term)...)
	localExtra := zipWithHeader(zip.FileHeader{Name: "clean", Method: zip.Store, Extra: extra})
	nameLen := int(binary.LittleEndian.Uint16(localExtra[26:28]))
	copy(localExtra[30+nameLen+4:], term)
	central := bytes.Index(localExtra, []byte("PK\x01\x02"))
	centralExtra := central + 46 + int(binary.LittleEndian.Uint16(localExtra[central+28:central+30]))
	copy(localExtra[centralExtra+4:], bytes.Repeat([]byte("x"), len(term)))

	gap := zipOf(t, "clean", "body")
	central = bytes.Index(gap, []byte("PK\x01\x02"))
	gap = append(gap[:central], append([]byte(term), gap[central:]...)...)
	eocd := bytes.LastIndex(gap, []byte("PK\x05\x06"))
	binary.LittleEndian.PutUint32(gap[eocd+16:eocd+20], uint32(central+len(term)))

	trailer := append(zipOf(t, "clean", "body"), []byte(term)...)
	for name, b := range map[string][]byte{
		"local-name":  localName,
		"local-extra": localExtra,
		"gap":         gap,
		"trailer":     trailer,
	} {
		if rc, out := scanArchive(t, name+".zip", b); rc != 1 || !strings.Contains(out, "denylist") {
			t.Errorf("%s: want denylist, got %d: %s", name, rc, out)
		}
	}
}

func TestWindowsAbsoluteZipMemberIsRefused(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[archives]\n**/README.md\n")
	b := zipOf(t, "C:/README.md", "clean")
	if rc, out := scanArchive(t, "x.zip", b); rc != 1 || !strings.Contains(out, "unsafe-path") {
		t.Fatalf("scan: rc %d output %q", rc, out)
	}
	dist := t.TempDir()
	writeFile(t, filepath.Join(dist, "x.zip"), string(b))
	if rc, _, _ := do("--allowlist", "release/allowlist.txt", "--archives", dist); rc != 1 {
		t.Fatal("Windows absolute member matched the allowlist")
	}
}

func TestAttributionPathNeedsItsRow(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\n**\n[attribution]\ngo.mod\n")
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n// by dev"+"@"+"corp.io\n")
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "no rows\n")
	gitIn(t, "add", ".")
	if rc, out, _ := do("--tree"); rc != 1 || !strings.Contains(out, "go.mod:0: attribution-row-missing") {
		t.Fatalf("missing row: rc %d %q", rc, out)
	}
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| go.mod | module paths |\n")
	gitIn(t, "add", ".")
	if rc, out, _ := do("--tree"); rc != 0 {
		t.Fatalf("with its row the attribution email is exempt: rc %d %q", rc, out)
	}
}

func TestOwnerLocationsExemptOnlyMarkedOwnerEntries(t *testing.T) {
	owner := "owner" + "person"
	stage := func(t *testing.T, section, list, files string) {
		t.Helper()
		dir := repo(t)
		deny := filepath.Join(t.TempDir(), "deny.txt")
		writeFile(t, deny, list)
		t.Setenv("CROSSLENS_DENYLIST", deny)
		writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\n**\n"+section)
		writeFile(t, filepath.Join(dir, "LICENSE"), files)
		gitIn(t, "add", ".")
	}
	t.Run("marked owner passes only in a listed path", func(t *testing.T) {
		stage(t, "[owner]\nLICENSE\n", "owner:"+owner+"\n", owner+"\n")
		if rc, out, _ := do("--tree"); rc != 0 {
			t.Fatalf("marked owner in LICENSE: rc %d %q", rc, out)
		}
	})
	t.Run("marked owner still fails elsewhere", func(t *testing.T) {
		stage(t, "[owner]\nLICENSE\n", "owner:"+owner+"\n", "clean\n")
		writeFile(t, "README.md", owner+"\n")
		gitIn(t, "add", "README.md")
		if rc, out, _ := do("--tree"); rc != 1 || !strings.Contains(out, "README.md:1: denylist entry 1") {
			t.Fatalf("marked owner outside section: rc %d %q", rc, out)
		}
	})
	t.Run("unmarked entry still fails in a listed path", func(t *testing.T) {
		stage(t, "[owner]\nLICENSE\n", owner+"\n", owner+"\n")
		if rc, out, _ := do("--tree"); rc != 1 || !strings.Contains(out, "LICENSE:1: denylist entry 1") {
			t.Fatalf("unmarked entry in owner path: rc %d %q", rc, out)
		}
	})
	for _, section := range []string{"", "[owner]\n"} {
		t.Run("missing or empty section changes nothing", func(t *testing.T) {
			stage(t, section, "owner:"+owner+"\n", owner+"\n")
			if rc, out, _ := do("--tree"); rc != 1 || !strings.Contains(out, "LICENSE:1: denylist entry 1") {
				t.Fatalf("section %q: rc %d %q", section, rc, out)
			}
		})
	}
}

func TestLessonsScopeIsStrict(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "docs/lessons/a.md"), "found in 4"+"2% of runs\n")
	writeFile(t, filepath.Join(dir, "other.md"), "found in 4"+"2% of runs\n")
	gitIn(t, "add", ".")
	rc, out, _ := do("--strict", "docs/lessons")
	if rc != 1 || !strings.Contains(out, "a.md:1: percentage") || strings.Contains(out, "other.md") {
		t.Fatalf("strict lessons: rc %d %q", rc, out)
	}
}

func TestSelftestPassesAndFailsWhenAClassIsBroken(t *testing.T) {
	repo(t)
	var rep selftestReport
	rc, out, _ := do("--selftest", "--json")
	json.Unmarshal([]byte(out), &rep)
	if rc != 0 || !rep.ok() || len(rep.Classes) < 25 || rep.CleanHits != 0 {
		t.Fatalf("selftest: rc %d %+v", rc, rep)
	}
	deny, _ := parseDenylist([]byte(term + "\n"))
	s, _ := newScanner(deny)
	s.generic = s.generic[:len(s.generic)-1] // drop the en-dash pattern
	if broken, _ := runSelftest(s, false); broken.ok() {
		t.Fatal("selftest must fail when a class stops being caught")
	}
}

func TestModeIsRequired(t *testing.T) {
	repo(t)
	if rc, _, _ := do(); rc != 2 {
		t.Errorf("no mode: want 2, got %d", rc)
	}
	if rc, _, _ := do("--tree", "--history"); rc != 2 {
		t.Errorf("two modes: want 2, got %d", rc)
	}
}

// TestHistoryReadsOriginalObjects: git replace changes what a reader sees and not what a push sends,
// so the scan must read the committed objects.
func TestHistoryReadsOriginalObjects(t *testing.T) {
	object := func(t *testing.T, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	for name, tc := range map[string]struct {
		data, message, hidden string
		clean                 []string // makes the harmless object shown instead
	}{
		"commit": {"clean", "about " + term, "HEAD", []string{"commit-tree", "HEAD^{tree}", "-m", "clean"}},
		"blob":   {"about " + term, "clean", "HEAD:note.md", []string{"hash-object", "-w", "clean.md"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := repo(t)
			writeFile(t, filepath.Join(dir, "clean.md"), "clean\n")
			writeFile(t, filepath.Join(dir, "note.md"), tc.data+"\n")
			gitIn(t, "add", "-A")
			gitIn(t, "commit", "-q", "-m", tc.message)
			if rc, _, _ := do("--history"); rc != 1 {
				t.Fatalf("before the replacement: want exit 1, got %d", rc)
			}
			gitIn(t, "replace", object(t, "rev-parse", tc.hidden), object(t, tc.clean...))
			if rc, out, errb := do("--history"); rc != 1 {
				t.Errorf("a replacement object hid the leak: exit %d %s%s", rc, out, errb)
			}
		})
	}
}
