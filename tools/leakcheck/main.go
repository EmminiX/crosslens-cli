// leakcheck is the mechanical leak check. Run it from the repository root.
//
//	leakcheck --tree | --history | --archives DIR | --strict DIR | --message FILE | --selftest
//	          [--json] [--public-only] [--allowlist FILE]
//
// Exit codes: 0 clean, 1 hits, 2 usage or I/O error, 3 deny list missing, empty or unusable.
//
// The deny list is needed by every mode, --allowlist included: it is how a path that holds a
// denied term is kept out of the output. --tree and --strict read the staged tree and the staged
// release/allowlist.txt; the other scopes read the working copy.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

const (
	exitOK, exitHits, exitUsage, exitDenylist = 0, 1, 2, 3
	defaultAllowlist                          = "release/allowlist.txt"
)

type report struct {
	Scope         string   `json:"scope"`
	PublicOnly    bool     `json:"public_only"`
	Denylist      int      `json:"denylist_entries"`
	Scanned       int      `json:"scanned"`
	BinaryMembers int      `json:"binary_members"`
	TextMembers   int      `json:"text_members"`
	Hits          int      `json:"hits"`
	HitList       []Hit    `json:"hit_list"`
	Attribution   []string `json:"attribution_paths"`
}

type allowReport struct {
	Scope   string   `json:"scope"`
	Scanned int      `json:"scanned"`
	OffList int      `json:"off_list"`
	Paths   []string `json:"paths"`
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("leakcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		tree, history, strict, selftest, asJSON, publicOnly bool
		archives, allowFile, message                        string
	)
	fs.BoolVar(&tree, "tree", false, "scan the staged tree")
	fs.BoolVar(&history, "history", false, "scan the full git history")
	fs.StringVar(&archives, "archives", "", "scan the archives in this directory")
	fs.BoolVar(&strict, "strict", false, "scan the directory argument with the strict lesson patterns")
	fs.StringVar(&message, "message", "", "scan this commit message file")
	fs.BoolVar(&selftest, "selftest", false, "prove every class is caught")
	fs.BoolVar(&asJSON, "json", false, "JSON output")
	fs.BoolVar(&publicOnly, "public-only", false, "generic patterns only; not the release check")
	fs.StringVar(&allowFile, "allowlist", "", "assert every path is on this allowlist instead of scanning")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	scope, dir := modeOf(tree, history, strict, selftest, archives, message, fs.Args())
	if scope == "" {
		fmt.Fprintln(stderr, "leakcheck: choose exactly one of --tree, --history, --archives DIR, --strict DIR, --message FILE, --selftest")
		return exitUsage
	}
	var deny []entry
	if publicOnly {
		fmt.Fprintln(stderr, "leakcheck: --public-only runs the generic patterns alone. This is NOT the release check.")
	} else {
		var err error
		if deny, err = loadDenylist(os.Getenv("CROSSLENS_DENYLIST")); err != nil {
			fmt.Fprintln(stderr, "leakcheck:", err)
			return exitDenylist
		}
	}
	s, err := newScanner(deny)
	if err != nil {
		fmt.Fprintln(stderr, "leakcheck:", err)
		return exitUsage
	}
	if adj, tiny := shortCounts(deny); allowFile == "" && !publicOnly && adj+tiny > 0 {
		fmt.Fprintf(stderr, "leakcheck: %d deny-list entries are shorter than %d letters or digits: %d of %d to %d are also matched as two or three whole adjacent words, %d of %d or fewer are matched only as written, with any separator of their own varied\n",
			adj+tiny, minSquash, adj, minAdjacent, minSquash-1, tiny, minAdjacent-1)
	}
	if allowFile != "" {
		return runAllowlist(s, scope, allowFile, archives, asJSON, stdout, stderr)
	}
	if selftest {
		return runSelftestCmd(s, publicOnly, asJSON, stdout, stderr)
	}
	return runScan(s, scope, dir, publicOnly, asJSON, stdout, stderr)
}

func modeOf(tree, history, strict, selftest bool, archives, message string, rest []string) (string, string) {
	n, scope, dir := 0, "", ""
	for _, m := range []struct {
		on    bool
		scope string
		dir   string
	}{
		{tree, "tree", ""}, {history, "history", ""}, {selftest, "selftest", ""},
		{archives != "", "archives", archives}, {message != "", "message", message},
		{strict && len(rest) == 1, "lessons", firstOr(rest)},
	} {
		if m.on {
			n, scope, dir = n+1, m.scope, m.dir
		}
	}
	if n != 1 {
		return "", ""
	}
	return scope, dir
}

func firstOr(s []string) string {
	if len(s) > 0 {
		return s[0]
	}
	return ""
}

func runSelftestCmd(s *Scanner, publicOnly, asJSON bool, stdout, stderr io.Writer) int {
	rep, err := runSelftest(s, publicOnly)
	if err != nil {
		fmt.Fprintln(stderr, "leakcheck selftest:", err)
		return exitHits
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.Encode(rep)
	} else {
		for _, c := range rep.Classes {
			fmt.Fprintf(stdout, "%-24s caught=%v\n", c.Class, c.Caught)
		}
		fmt.Fprintf(stdout, "clean samples %d, clean hits %d\n", rep.CleanSamples, rep.CleanHits)
	}
	if !rep.ok() {
		fmt.Fprintln(stderr, "leakcheck selftest: a class was missed, a clean sample was flagged or the attribution exemption is wrong")
		return exitHits
	}
	return exitOK
}

func runScan(s *Scanner, scope, dir string, publicOnly, asJSON bool, stdout, stderr io.Writer) int {
	allow, err := loadAllowlist(scope, defaultAllowlist)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(stderr, "leakcheck:", s.label(err.Error()))
		return exitUsage
	}
	// N17: when scanning staged content, also load the HEAD allowlist so a
	// policy weakening that ships with the content it covers is flagged.
	var headAllow *allowlist
	if scope == "tree" || scope == "lessons" {
		if ha, herr := headAllowlist(defaultAllowlist); herr == nil {
			headAllow = ha
		}
	}
	rep := report{Scope: scope, PublicOnly: publicOnly, Denylist: len(s.deny), HitList: []Hit{}}
	if allow != nil {
		for _, p := range allow.attribution {
			rep.Attribution = append(rep.Attribution, s.label(p))
		}
	}
	opts := scanOpts{strict: scope == "lessons", binary: scope == "archives", archive: scope == "archives"}
	var thirdParty []byte
	var attrPaths []string
	each := func(it item) {
		o := opts
		o.binaryMember = it.container
		o.container = it.container
		o.outer = it.outer
		o.attribution = allow.isAttribution(it.path)
		o.owner = allow.isOwner(it.path) || it.releaseAuthor
		// N17: a staged policy exemption that did not exist in HEAD must not
		// be used to cover content that arrives in the same commit.
		if headAllow != nil {
			if o.attribution && !headAllow.isAttribution(it.path) {
				o.attribution = false
			}
			if o.owner && !headAllow.isOwner(it.path) {
				o.owner = false
			}
		}
		if it.refuse != "" {
			rep.HitList = append(rep.HitList, Hit{File: it.path, Class: it.refuse})
			return
		}
		if !it.text {
			rep.HitList = append(rep.HitList, s.scanName(it.path, o)...)
			return
		}
		o.raw = it.raw
		if !it.raw {
			rep.Scanned++
			if scope == "archives" && isBinaryMember(it.data) {
				rep.BinaryMembers++
			} else if scope == "archives" {
				rep.TextMembers++
			}
		}
		rep.HitList = append(rep.HitList, s.ScanItem(it.path, it.data, o)...)
		if o.attribution {
			attrPaths = append(attrPaths, it.path)
		}
		if it.path == "THIRD_PARTY.md" {
			thirdParty = it.data
		}
	}
	if err := source(scope, dir, each); err != nil {
		fmt.Fprintln(stderr, "leakcheck:", s.label(err.Error()))
		return exitUsage
	}
	if scope == "tree" {
		for _, p := range attrPaths {
			if !hasRow(thirdParty, p) {
				rep.HitList = append(rep.HitList, Hit{File: p, Class: "attribution-row-missing"})
			}
		}
	}
	for i := range rep.HitList { // the one place a name leaves the checker
		rep.HitList[i].File = s.label(rep.HitList[i].File)
	}
	rep.Hits = len(rep.HitList)
	emit(rep, asJSON, stdout)
	if rep.Hits > 0 {
		return exitHits
	}
	return exitOK
}

func emit(rep report, asJSON bool, stdout io.Writer) {
	if asJSON {
		json.NewEncoder(stdout).Encode(rep)
		return
	}
	for _, h := range rep.HitList { // clean input is silent; --json carries the counts
		fmt.Fprintln(stdout, formatHit(h))
	}
}

// source feeds the items of one scope to fn. The lessons scope is the tracked files under dir.
func source(scope, dir string, fn func(item)) error {
	switch scope {
	case "tree":
		return treeItems(fn)
	case "lessons":
		prefix := strings.TrimSuffix(dir, "/") + "/"
		return treeItems(func(it item) {
			if strings.HasPrefix(it.path, prefix) {
				fn(it)
			}
		})
	case "history":
		return historyItems(fn)
	case "archives":
		return archiveItems(dir, fn)
	case "message":
		b, err := os.ReadFile(dir)
		fn(item{path: "commit message", data: b, text: true})
		return err
	}
	return fmt.Errorf("unknown scope %q", scope)
}

func runAllowlist(s *Scanner, scope, file, archivesDir string, asJSON bool, stdout, stderr io.Writer) int {
	a, err := loadAllowlist(scope, file)
	if err != nil {
		fmt.Fprintln(stderr, "leakcheck:", s.label(err.Error())) // the argument is the caller's own, but may be a denied name
		return exitUsage
	}
	patterns := a.tree
	if scope == "archives" {
		patterns = a.archives
	}
	rep := allowReport{Scope: scope, Paths: []string{}}
	each := func(it item) {
		if it.raw { // an archive's own name and bytes are not entries
			return
		}
		rep.Scanned++
		if it.refuse != "" || !a.matches(patterns, it.path) {
			rep.OffList++
			rep.Paths = append(rep.Paths, s.label(it.path))
		}
	}
	var serr error
	switch scope {
	case "tree":
		serr = treeItems(each)
	case "history":
		var paths []string
		if paths, serr = historyPaths(); serr == nil {
			for _, p := range paths {
				each(item{path: p})
			}
		}
	case "archives":
		serr = archiveItems(archivesDir, each)
	default:
		serr = fmt.Errorf("--allowlist works with --tree, --history or --archives")
	}
	if serr != nil {
		fmt.Fprintln(stderr, "leakcheck:", s.label(serr.Error()))
		return exitUsage
	}
	if asJSON {
		json.NewEncoder(stdout).Encode(rep)
	} else {
		for _, p := range rep.Paths {
			fmt.Fprintf(stdout, "%s: off allowlist\n", p)
		}
	}
	if rep.OffList > 0 {
		return exitHits
	}
	return exitOK
}
