package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateCLI = flag.Bool("update", false, "rewrite docs/cli.md from the command definitions")

// cliReference renders docs/cli.md from the command and exit-code definitions. A byte
// difference between this text and the committed file fails TestCLIReferenceMatchesHelp.
func cliReference() string {
	var b strings.Builder
	b.WriteString("# crosslens CLI reference\n\n")
	b.WriteString("Generated from the command and exit-code definitions in `cmd/crosslens`. Regenerate with:\n\n")
	b.WriteString("    go test ./cmd/crosslens -run TestCLIReferenceMatchesHelp -update\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "\n## %s\n\n```text\n%s\n\n%s\n```\n", c.name, c.usage, c.summary)
	}
	b.WriteString("\n## Exit codes\n\nThe same for every command:\n\n| Code | Meaning |\n| --- | --- |\n")
	for _, e := range exitTable {
		fmt.Fprintf(&b, "| %d | %s |\n", e.code, e.meaning)
	}
	return b.String()
}

func TestCLIReferenceMatchesHelp(t *testing.T) {
	want := cliReference()
	path := filepath.Join("..", "..", "docs", "cli.md")
	if *updateCLI {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("docs/cli.md differs from the command definitions; run `go test ./cmd/crosslens -run TestCLIReferenceMatchesHelp -update` to regenerate it")
	}
}
