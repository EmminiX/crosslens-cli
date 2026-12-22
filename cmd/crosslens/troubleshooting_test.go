package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestTroubleshootingSources: each error's Source names a function that holds that error's text.
// Line numbers drift, so the page may not cite any.
func TestTroubleshootingSources(t *testing.T) {
	root := filepath.Join("..", "..")
	page, err := os.ReadFile(filepath.Join(root, "docs", "troubleshooting.md"))
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile("`[^` ]*:[0-9]+[^`]*`").FindString(string(page)); m != "" {
		t.Errorf("a source line number: %s", m)
	}
	source := regexp.MustCompile("(?m)^- \\*\\*Source\\*\\*: `(\\w+)` in `([\\w/.]+)`$")
	sections := strings.Split(string(page), "\n## ")[1:]
	if len(sections) == 0 {
		t.Fatal("no error sections")
	}
	for _, section := range sections {
		title, _, _ := strings.Cut(section, "\n")
		m := source.FindStringSubmatch(section)
		if m == nil {
			t.Errorf("%s: no function named as the source", title)
			continue
		}
		code, err := os.ReadFile(filepath.Join(root, m[2]))
		if err != nil {
			t.Error(err)
			continue
		}
		_, body, _ := strings.Cut(string(code), "\nfunc "+m[1]+"(")
		body, _, _ = strings.Cut(body, "\n}\n")
		for _, text := range regexp.MustCompile("<[^>]*>").Split(strings.Trim(title, "`"), -1) {
			if body == "" || !strings.Contains(body, text) {
				t.Errorf("%s: %s in %s does not hold %q", title, m[1], m[2], text)
			}
		}
	}
}
