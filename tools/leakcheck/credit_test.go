package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseCredit(t *testing.T) {
	notice, err := os.ReadFile(filepath.Join("..", "..", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Split(string(notice), "\n")[1]
	brand := strings.TrimSuffix(strings.TrimPrefix(line, "A "), " product.")
	first := strings.Fields(brand)[0]
	scope := "@" + strings.ReplaceAll(strings.ToLower(brand), " ", "-")
	deny, err := parseDenylist([]byte(first + "\n" + brand + "\n" + term))
	if err != nil {
		t.Fatal(err)
	}
	s, err := newScanner(deny)
	if err != nil {
		t.Fatal(err)
	}
	manifest := "npm/crosslens/package.json"
	author := "  \"author\": \"" + brand + "\","
	name := "  \"name\": \"" + scope + "/crosslens\","
	dep := "    \"" + scope + "/crosslens-linux-x64\": \"0.1.1\","
	install := "npm install -g " + scope + "/crosslens && crosslens version"
	archive := scanOpts{archive: true, binary: true}
	for _, tc := range []struct {
		path, text string
		opts       scanOpts
		block      bool
	}{
		{"NOTICE", line, scanOpts{}, false},
		{"NOTICE", line, archive, false},
		{"package/NOTICE", line, archive, false},
		{"other/NOTICE", line, archive, true},
		{"README.md", line, scanOpts{}, true},
		{"NOTICE", line + " ", scanOpts{}, true},
		{"NOTICE", strings.ToLower(line), scanOpts{}, true},
		{"NOTICE", line + "\n" + brand, scanOpts{}, true},
		{"NOTICE", line + "\n" + term, scanOpts{}, true},
		{"NOTICE", line, scanOpts{raw: true}, true},
		{"NOTICE", line, scanOpts{strict: true}, true},
		{manifest, name + "\n" + author + "\n" + dep, scanOpts{}, false},
		{manifest, strings.Replace(dep, "0.1.1", "0.1.0", 1), scanOpts{}, false},
		{manifest, strings.Replace(dep, "0.1.1", "0.1.2", 1), scanOpts{}, true},
		{manifest, strings.Replace(dep, "0.1.1", "latest", 1), scanOpts{}, true},
		{manifest, strings.Replace(name, "/crosslens", "/other", 1), scanOpts{}, true},
		{"npm/other/package.json", author, scanOpts{}, true},
		{"npm/platforms/linux-x64/package.json", name, scanOpts{}, true},
		{"package/package.json", name, archive, false},
		{"package/package.json", name, scanOpts{}, true},
		{"tools/leakcheck/credit.go", line, scanOpts{}, true},
		{"README.md", install, scanOpts{}, false},
		{"npm/crosslens/README.md", install, scanOpts{}, false},
		{"npm/crosslens/README.md", install, archive, true},
		{"package/README.md", install, archive, true},
		{"package/README.md", install, scanOpts{}, true},
		{"README.md", install + " now", scanOpts{}, true},
		{"README.md", strings.TrimSuffix(install, " && crosslens version"), scanOpts{}, true},
		{"README.md", "Run " + install, scanOpts{}, true},
		{"README.md", install + "\n" + brand, scanOpts{}, true},
		{"npm/crosslens/README.md", line, scanOpts{}, true},
		{"npm/platforms/linux-x64/README.md", install, scanOpts{}, true},
	} {
		hits := s.ScanItem(tc.path, []byte(tc.text), tc.opts)
		if hasClass(hits, "denylist") != tc.block {
			t.Errorf("%s: block=%t, hits=%v", tc.path, tc.block, hits)
		}
	}
	// The narrower brand rule may never exempt an unrelated word on a credit line.
	other, _ := parseDenylist([]byte(first + "\nproduct"))
	also, _ := newScanner(other)
	if hits := also.ScanItem("NOTICE", notice, scanOpts{}); !hasClass(hits, "denylist") {
		t.Error("unrelated deny-list entry on credit line was ignored")
	}
	// Nor an entry that shares words with the credit: only the four brand forms see masked text.
	words := strings.Fields(brand)
	for _, tc := range []struct{ entry, path, text string }{
		{words[1] + " product", "NOTICE", line},
		{"A " + first, "NOTICE", line},
		{"word:" + strings.ToLower(first), manifest, name},
	} {
		other, err := parseDenylist([]byte(tc.entry))
		if err != nil {
			t.Fatal(err)
		}
		also, _ := newScanner(other)
		if hits := also.ScanItem(tc.path, []byte(tc.text), scanOpts{}); !hasClass(hits, "denylist") {
			t.Errorf("%s: a deny-list entry that overlaps the credit was hidden with it", tc.path)
		}
	}
}

// TestInstallLineByArchive runs real archives through the archive source: the install command is
// accepted in the launcher tarball and the release archives, and in no other shipped file.
func TestInstallLineByArchive(t *testing.T) {
	deny, err := parseDenylist([]byte(strings.Fields(publicBrand)[0] + "\n" + publicBrand + "\n" + term))
	if err != nil {
		t.Fatal(err)
	}
	s, err := newScanner(deny)
	if err != nil {
		t.Fatal(err)
	}
	npm := "npm/" + publicScope[1:] + "-crosslens"
	type row struct {
		outer, member string
		block         bool
	}
	rows := []row{
		{npm + "-0.1.1.tgz", "package/README.md", false},
		{npm + "-0.1.1.tgz", "package/other/README.md", true},
		{npm + "-0.1.1.tgz", "README.md", true},
		{npm + "-0.1.0.tgz", "package/README.md", true},
		{npm + "-extra-0.1.1.tgz", "package/README.md", true},
		{strings.TrimPrefix(npm, "npm/") + "-0.1.1.tgz", "package/README.md", true},
		{"npm/unknown.tgz", "package/README.md", true},
		{"unknown.tar.gz", "README.md", true},
		{"crosslens-0.1.0-linux-x64.tar.gz", "README.md", true},
		{"crosslens-0.1.1-linux-x64.tar.gz", "package/README.md", true},
		{"crosslens-0.1.1-linux-x64.tar.gz", "README.md", false},
	}
	for _, target := range releasedTargets {
		rows = append(rows, row{npm + "-" + target + "-0.1.1.tgz", "package/README.md", true})
	}
	for _, tc := range rows {
		dir := t.TempDir()
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		tw := tar.NewWriter(zw)
		if err := tw.WriteHeader(&tar.Header{Name: tc.member, Mode: 0o644, Size: int64(len(installLine))}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(installLine))
		tw.Close()
		zw.Close()
		file := filepath.Join(dir, tc.outer)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		seen, blocked := false, false
		if err := archiveItems(dir, func(it item) {
			if it.path == tc.member {
				seen = true
				blocked = hasClass(s.ScanItem(it.path, it.data, scanOpts{archive: true, binary: true, outer: it.outer}), "denylist")
			}
		}); err != nil {
			t.Fatal(err)
		}
		if !seen || blocked != tc.block {
			t.Errorf("%s in %s: seen=%t blocked=%t, want blocked=%t", tc.member, tc.outer, seen, blocked, tc.block)
		}
	}
}

func TestScopedTarballNames(t *testing.T) {
	first := strings.Fields(publicBrand)[0]
	deny, err := parseDenylist([]byte(first + "\n" + publicBrand + "\n" + term))
	if err != nil {
		t.Fatal(err)
	}
	s, err := newScanner(deny)
	if err != nil {
		t.Fatal(err)
	}
	raw := scanOpts{archive: true, binary: true, raw: true, container: true}
	name := "npm/" + publicScope[1:] + "-crosslens-0.1.1.tgz"
	for _, file := range []string{name, strings.Replace(name, "crosslens", "crosslens-win32-x64", 1)} {
		if got := s.ScanItem(file, []byte("padding"), raw); len(got) != 0 {
			t.Errorf("approved container name blocked: %v", got)
		}
		for _, data := range []string{first, publicBrand, term} {
			if got := s.ScanItem(file, []byte(data), raw); !hasClass(got, "denylist") {
				t.Error("container bytes exempted")
			}
		}
	}
	for _, file := range []string{name + ".tmp", "other/" + name, strings.TrimPrefix(name, "npm/"),
		strings.Replace(name, "0.1.1", "0.1.2", 1), strings.Replace(name, "0.1.1", "0.1.0", 1), strings.Replace(name, "crosslens", "crosslens-extra", 1)} {
		if got := s.ScanItem(file, []byte("padding"), raw); !hasClass(got, "denylist") {
			t.Error("unexpected container name allowed")
		}
	}
	for _, opts := range []scanOpts{{}, {archive: true}, {archive: true, raw: true}} {
		if got := s.ScanItem(name, []byte("padding"), opts); !hasClass(got, "denylist") {
			t.Error("a member or source file could use the container name")
		}
	}
}
