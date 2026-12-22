// readmetable regenerates the compatibility table of README.md from compat/records (spec 6.2).
//
//	readmetable [--readme README.md] [--records compat/records]
//
// The build compares the README with this table byte for byte, so a hand edit fails it.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/EmminiX/crosslens-cli/internal/bundle"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	fl := flag.NewFlagSet("readmetable", flag.ContinueOnError)
	readme := fl.String("readme", "README.md", "the README to rewrite")
	records := fl.String("records", filepath.Join("compat", "records"), "the records directory")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		return 2
	}
	recs, err := bundle.LoadRecords(os.DirFS("."), filepath.ToSlash(*records))
	if err != nil {
		fmt.Fprintln(os.Stderr, "readmetable:", err)
		return 1
	}
	text, err := os.ReadFile(*readme)
	if err != nil {
		fmt.Fprintln(os.Stderr, "readmetable:", err)
		return 1
	}
	out, err := bundle.ReplaceTable(string(text), bundle.Table(recs, bundle.Series))
	if err != nil {
		fmt.Fprintln(os.Stderr, "readmetable:", err)
		return 1
	}
	if err := os.WriteFile(*readme, []byte(out), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "readmetable:", err)
		return 1
	}
	return 0
}
