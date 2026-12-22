// crosslens is the command line of the audit tool. Spec section 7 is the contract.
package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// version is replaced at release build time: -ldflags "-X main.version=1.2.3".
var version = "0.1.1"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// parsed holds what the command line gave a command: flag values by name, then the arguments.
type parsed struct {
	flags map[string][]string
	pos   []string
}

// command is one row of spec 7.1. usage is the spec's own text, so a test can hold it to the spec.
// flags names the flags it takes, a trailing = marking one that takes a value. A nil handler is a
// command whose milestone has not been built: it parses and refuses, it never pretends.
type command struct {
	name, usage, summary string
	flags                string
	positional           int
	needsRun             bool
	handler              func(p parsed, stdout, stderr io.Writer) int
}

var commands = []command{
	{name: "prepare", usage: "crosslens prepare <repo> --ref <ref> --tier T0|T1|T2|T3 [--lens A=<lens>] [--lens B=<lens>] [--coverage full|sample|declared] [--exclude <glob>]... [--whole-repo] [--max-tokens <n>] [--max-usd <n>] [--max-minutes <n>]",
		summary: "Snapshot a repository at a ref and declare the passes. Prints the run id.",
		flags:   "ref= tier= lens= coverage= exclude= whole-repo max-tokens= max-usd= max-minutes=", positional: 1},
	{name: "preview", usage: "crosslens preview --run <id> [--json] [--provider <name> --model <id> [--output-tokens <n>]]",
		summary: "Show what a run will read, what it excludes and the scope denominators.",
		flags:   "run= json provider= model= output-tokens=", needsRun: true},
	{name: "packet", usage: "crosslens packet --run <id> --pass A|B --out <file>",
		summary: "Write the packet a harness reviews. Also --critique for the critique packet.",
		flags:   "run= pass= out= critique", needsRun: true},
	{name: "run", usage: "crosslens run --run <id> --pass A|B --provider <name> --model <id> [--effort low|medium|high]",
		summary: "Run a pass with the operator's own provider key. Also --critique.",
		flags:   "run= pass= provider= model= effort= critique", needsRun: true},
	{name: "submit", usage: "crosslens submit --run <id> --pass A|B <envelope.json>",
		summary: "Submit a pass envelope. With --critique, the file is the critique assessments.",
		flags:   "run= pass= critique", positional: 1, needsRun: true},
	{name: "reread", usage: "crosslens reread --run <id> --json",
		summary: "List the findings that need a decision.",
		flags:   "run= json", needsRun: true},
	{name: "window", usage: "crosslens window --run <id> (--finding <fid>|--pass A|B) --path <p> --lines <a>-<b>",
		summary: "Serve a finding receipt or discovery coverage window.",
		flags:   "run= finding= pass= path= lines=", needsRun: true},
	{name: "search", usage: "crosslens search --run <id> --finding <fid> --pattern <s>... --scope <prefix>",
		summary: "Run a fixed-string search and issue a receipt for it.",
		flags:   "run= finding= pattern= scope=", needsRun: true},
	{name: "converge", usage: "crosslens converge --run <id> [--without-critique]",
		summary: "Settle the findings and end the run complete, partial or failed.",
		flags:   "run= without-critique", needsRun: true},
	{name: "report", usage: "crosslens report --run <id> --format md|json|sarif|html [--out <file>] [--fail-on P0|P1|P2|P3] [--compare <old report.json>]",
		summary: "Render the converged run. --compare marks findings new, fixed or still open in HTML.",
		flags:   "run= format= out= fail-on= compare=", needsRun: true},
	{name: "status", usage: "crosslens status --run <id> [--json]",
		summary: "Show the state of a run. --fail-on fills threshold_exceeded.",
		flags:   "run= json fail-on=", needsRun: true},
	{name: "abandon", usage: "crosslens abandon --run <id> [--pass A|B]",
		summary: "Abandon one pass, or the whole run when no pass is named.",
		flags:   "run= pass=", needsRun: true},
	{name: "validate", usage: "crosslens validate <file>",
		summary:    "Check a pass file against the schema, with no run. Prints JSON, exits 5 on a problem.",
		positional: 1, handler: validate},
	{name: "install", usage: "crosslens install --harness <name> [--home <dir>] [--force]",
		summary: "Place the skill bundle for a harness.",
		flags:   "harness= home= force"},
	{name: "doctor", usage: "crosslens doctor --harness <name> [--home <dir>] [--json]",
		summary: "Report what is installed and which harness was detected.",
		flags:   "harness= home= json"},
	{name: "version", usage: "crosslens version",
		summary: "Print the version.",
		handler: func(_ parsed, stdout, _ io.Writer) int { fmt.Fprintln(stdout, "crosslens", version); return exitOK }},
}

func find(name string) *command {
	for i := range commands {
		if commands[i].name == name {
			return &commands[i]
		}
	}
	return nil
}

// parse reads a command's arguments. A flag is --name or --name=value, a value flag also takes the
// next argument, and -- ends the flags. Anything else that starts with a dash is unknown.
func parse(c *command, args []string) (parsed, error) {
	p := parsed{flags: map[string][]string{}}
	known := map[string]bool{}
	for _, f := range strings.Fields(c.flags) {
		known[strings.TrimSuffix(f, "=")] = strings.HasSuffix(f, "=")
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			p.pos = append(p.pos, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "-") && a != "-":
			name, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			takes, ok := known[name]
			switch {
			case !strings.HasPrefix(a, "--") || !ok:
				return p, fmt.Errorf("unknown flag %s", a)
			case !takes && hasVal:
				return p, fmt.Errorf("--%s takes no value", name)
			case takes && !hasVal && i+1 == len(args):
				return p, fmt.Errorf("--%s needs a value", name)
			case takes && !hasVal:
				i++
				val = args[i]
			}
			p.flags[name] = append(p.flags[name], val)
		default:
			p.pos = append(p.pos, a)
		}
	}
	if _, ok := p.flags["run"]; c.needsRun && !ok {
		return p, fmt.Errorf("missing --run")
	}
	if len(p.pos) != c.positional {
		return p, fmt.Errorf("takes %d argument(s), got %d: %s", c.positional, len(p.pos), c.usage)
	}
	return p, nil
}

func topHelp(w io.Writer) {
	fmt.Fprintln(w, "crosslens <command> [flags]. Every command takes --help.")
	fmt.Fprintln(w, "\nCommands:")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-9s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, "\nExit codes, the same for every command:")
	for _, e := range exitTable {
		fmt.Fprintf(w, "  %d  %s\n", e.code, e.meaning)
	}
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		topHelp(stderr)
		return exitUsage
	}
	if args[0] == "--help" || args[0] == "-h" {
		topHelp(stdout)
		return exitOK
	}
	c := find(args[0])
	if c == nil {
		fmt.Fprintf(stderr, "crosslens: unknown command %q, see crosslens --help\n", args[0])
		return exitUsage
	}
	if slices.Contains(args[1:], "--help") || slices.Contains(args[1:], "-h") {
		fmt.Fprintf(stdout, "%s\n\n%s\n", c.usage, c.summary)
		return exitOK
	}
	p, err := parse(c, args[1:])
	if err != nil {
		fmt.Fprintf(stderr, "crosslens %s: %v\n", c.name, err)
		return exitUsage
	}
	if c.handler == nil {
		fmt.Fprintf(stderr, "crosslens %s: not built yet in this version\n", c.name)
		return exitInternal
	}
	return c.handler(p, stdout, stderr)
}
