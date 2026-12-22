package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// allowlist holds the path patterns that may be public. Sections: [tree] (tree and history),
// [archives] (entries inside built archives), [attribution] (paths where third-party attribution
// text may live), and [owner] (exact paths where a marked owner entry may appear).
type allowlist struct {
	tree, archives, attribution, owner []string
	re                                 map[string]*regexp.Regexp
}

// loadAllowlist reads the policy a scope is judged by. The staged scopes (tree, lessons) read the
// staged copy, never the working copy, so an unstaged edit can neither grant nor withdraw an
// exemption: the policy is the one that would ship with the content.
func loadAllowlist(scope, file string) (*allowlist, error) {
	var b []byte
	var err error
	if scope == "tree" || scope == "lessons" {
		if b, err = git("cat-file", "blob", ":"+file); err != nil {
			return nil, fmt.Errorf("%s is not staged: %w", file, fs.ErrNotExist)
		}
	} else if b, err = os.ReadFile(file); err != nil {
		return nil, err
	}
	return parseAllowlist(file, b)
}

// headAllowlist loads the allowlist from HEAD for comparison with the staged version
// (N17: a policy change that arrives with the content it covers must be flagged).
func headAllowlist(file string) (*allowlist, error) {
	b, err := git("cat-file", "blob", "HEAD:"+file)
	if err != nil {
		return nil, err
	}
	return parseAllowlist(file, b)
}

func parseAllowlist(file string, b []byte) (*allowlist, error) {
	a := &allowlist{re: map[string]*regexp.Regexp{}}
	var dst *[]string
	for n, ln := range strings.Split(string(b), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		switch ln {
		case "[tree]":
			dst = &a.tree
		case "[archives]":
			dst = &a.archives
		case "[attribution]":
			dst = &a.attribution
		case "[owner]":
			dst = &a.owner
		default:
			if dst == nil {
				return nil, fmt.Errorf("%s line %d: pattern before any section", file, n+1)
			}
			if dst == &a.attribution && !attributionLocation(ln) {
				return nil, fmt.Errorf("%s line %d: %q is not a permitted attribution location (THIRD_PARTY.md, go.mod, go.sum, or a licence or notice file under third_party/)", file, n+1, ln)
			}
			if dst == &a.owner && !ownerLocation(ln) {
				return nil, fmt.Errorf("%s line %d: %q is not an exact owner location", file, n+1, ln)
			}
			*dst = append(*dst, ln)
			a.re[ln] = globRe(ln)
		}
	}
	return a, nil
}

// attributionLocation is the whole of what plan 6.2 item 7 lets the allowlist exempt from the email
// pattern: the provenance record, the module files, and licence or notice files under third_party/.
// Any other pattern, a whole directory included, is a configuration error, not an exemption.
func attributionLocation(p string) bool {
	switch p {
	case "THIRD_PARTY.md", "go.mod", "go.sum":
		return true
	}
	base := strings.TrimSuffix(path.Base(p), "*")
	if !strings.HasPrefix(p, "third_party/") || strings.Contains(p, "..") || strings.ContainsAny(base, "*?") {
		return false
	}
	for _, name := range []string{"LICENSE", "NOTICE", "COPYING"} {
		if strings.HasPrefix(base, name) {
			return true
		}
	}
	return false
}

// hasRow reports whether the provenance record has a table row whose first cell is p.
func hasRow(record []byte, p string) bool {
	for _, ln := range strings.Split(string(record), "\n") {
		ln = strings.TrimSpace(ln)
		if !strings.HasPrefix(ln, "|") {
			continue
		}
		cell, _, _ := strings.Cut(ln[1:], "|")
		if strings.Trim(cell, " `") == p {
			return true
		}
	}
	return false
}

// globRe anchors a path pattern: ** crosses directories, * and ? do not, a trailing / means the whole directory.
func globRe(p string) *regexp.Regexp {
	if strings.HasSuffix(p, "/") {
		p += "**"
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); i++ {
		switch {
		case strings.HasPrefix(p[i:], "**"):
			b.WriteString(".*")
			i++
		case p[i] == '*':
			b.WriteString("[^/]*")
		case p[i] == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(p[i])))
		}
	}
	return regexp.MustCompile(b.String() + "$")
}

func (a *allowlist) matches(patterns []string, path string) bool {
	for _, p := range patterns {
		if a.re[p].MatchString(path) {
			return true
		}
	}
	return false
}

func (a *allowlist) isAttribution(path string) bool {
	return a != nil && a.matches(a.attribution, path)
}

func ownerLocation(p string) bool {
	return p != "" && !strings.Contains(p, "..") && !strings.ContainsAny(p, "*?[") && !strings.HasSuffix(p, "/")
}

func (a *allowlist) isOwner(path string) bool {
	return a != nil && a.matches(a.owner, path)
}
