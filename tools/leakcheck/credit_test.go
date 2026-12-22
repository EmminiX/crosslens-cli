package main

import (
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
	dep := "    \"" + scope + "/crosslens-linux-x64\": \"0.1.0\","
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
		{manifest, strings.Replace(dep, "0.1.0", "latest", 1), scanOpts{}, true},
		{manifest, strings.Replace(name, "/crosslens", "/other", 1), scanOpts{}, true},
		{"npm/other/package.json", author, scanOpts{}, true},
		{"npm/platforms/linux-x64/package.json", name, scanOpts{}, true},
		{"package/package.json", name, archive, false},
		{"package/package.json", name, scanOpts{}, true},
		{"tools/leakcheck/credit.go", line, scanOpts{}, true},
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
	name := "npm/" + publicScope[1:] + "-crosslens-0.1.0.tgz"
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
		strings.Replace(name, "0.1.0", "0.1.1", 1), strings.Replace(name, "crosslens", "crosslens-extra", 1)} {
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
