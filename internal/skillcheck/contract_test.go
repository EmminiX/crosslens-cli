package skillcheck

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var flagRE = regexp.MustCompile(`--[a-z][a-z0-9-]*`)

// contract maps each command of the spec to the flags the spec gives it.
type contract map[string]map[string]bool

func (c contract) add(command, args string) {
	if c[command] == nil {
		c[command] = map[string]bool{}
	}
	for _, f := range flagRE.FindAllString(args, -1) {
		c[command][f] = true
	}
}

// parseContract reads the command line contract out of the spec text. A command is any code span
// that starts with "crosslens ", plus every span of the "Supporting commands" paragraph, whose
// spans omit the program name. A span that is only a flag, such as --help, applies to every command.
func parseContract(spec string) contract {
	c := contract{}
	var global []string
	add := func(span string) {
		cmd, rest, _ := strings.Cut(span, " ")
		if strings.HasPrefix(cmd, "--") {
			global = append(global, cmd)
			return
		}
		c.add(cmd, rest)
	}
	for _, s := range spans(spec) {
		if rest, ok := strings.CutPrefix(s, "crosslens "); ok {
			add(rest)
		}
	}
	lines := strings.Split(spec, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, "Supporting commands:") {
			continue
		}
		para := []string{l}
		for _, next := range lines[i+1:] {
			if strings.TrimSpace(next) == "" {
				break
			}
			para = append(para, next)
		}
		for _, s := range spans(strings.Join(para, "\n")) {
			add(s)
		}
	}
	for cmd := range c {
		for _, g := range global {
			c[cmd][g] = true
		}
	}
	return c
}

type scan struct {
	problems []string
	commands map[string]bool
}

// scanSkillText checks every command and flag that a skill file names against the contract. A
// command is named on a line that starts with "crosslens " inside a fenced block (json blocks are
// data, not commands) or in an inline code span that starts with "crosslens ". An inline span that
// is only a flag must be a flag of some command.
func scanSkillText(c contract, file, text string) scan {
	r := scan{commands: map[string]bool{}}
	known := map[string]bool{}
	for _, flags := range c {
		for f := range flags {
			known[f] = true
		}
	}
	problem := func(n int, format string, a ...any) {
		r.problems = append(r.problems, fmt.Sprintf("%s:%d: ", file, n)+fmt.Sprintf(format, a...))
	}
	check := func(n int, line string) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			problem(n, "crosslens with no command")
			return
		}
		cmd := fields[1]
		flags, ok := c[cmd]
		if !ok {
			problem(n, "unknown command %s", cmd)
			return
		}
		r.commands[cmd] = true
		for _, f := range flagRE.FindAllString(strings.Join(fields[2:], " "), -1) {
			if !flags[f] {
				problem(n, "flag %s is not a flag of %s", f, cmd)
			}
		}
	}
	fence := ""
	for i, l := range strings.Split(text, "\n") {
		n := i + 1
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			if fence == "" {
				fence = strings.TrimPrefix(t, "```") + "-"
			} else {
				fence = ""
			}
			continue
		}
		if fence != "" {
			if t = strings.TrimPrefix(t, "$ "); fence != "json-" && strings.HasPrefix(t+" ", "crosslens ") {
				check(n, t)
			}
			continue
		}
		for _, s := range spans(l) {
			if strings.HasPrefix(s, "crosslens ") {
				check(n, s)
			} else if strings.HasPrefix(s, "--") {
				if f := flagRE.FindString(s); !known[f] {
					problem(n, "flag %s is not in the contract", f)
				}
			}
		}
	}
	return r
}

// skillFiles lists every file of the bundle.
func skillFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(skillDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatalf("no files in %s", skillDir)
	}
	return out
}

const specSample = "Stages:\n" +
	"| **Prepare** | `crosslens prepare <repo> --ref <ref> --tier T0\\|T1 [--exclude <glob>]...` | in | out |\n" +
	"| **Submit** | `crosslens submit --run <id> --pass A\\|B <envelope.json>` | in | out |\n" +
	"\n" +
	"Supporting commands: `status --run <id> [--json]`, `abandon --run <id> [--pass A|B]`,\n" +
	"`validate <file>`, `install` and `--help` on every command. Later words.\n" +
	"\n" +
	"A later `doctor --nothing` span is outside the paragraph.\n"

func TestParseContract(t *testing.T) {
	c := parseContract(specSample)
	want := map[string][]string{
		"prepare":  {"--ref", "--tier", "--exclude", "--help"},
		"submit":   {"--run", "--pass", "--help"},
		"status":   {"--run", "--json", "--help"},
		"abandon":  {"--run", "--pass", "--help"},
		"validate": {"--help"},
		"install":  {"--help"},
	}
	for cmd, flags := range want {
		got, ok := c[cmd]
		if !ok {
			t.Fatalf("command %s not parsed", cmd)
		}
		if len(got) != len(flags) {
			t.Errorf("%s: flags %v, want %v", cmd, got, flags)
		}
		for _, f := range flags {
			if !got[f] {
				t.Errorf("%s: flag %s not parsed", cmd, f)
			}
		}
	}
	if _, ok := c["doctor"]; ok {
		t.Error("a span outside the contract paragraph became a command")
	}
	if c["prepare"]["--run"] {
		t.Error("a flag leaked from another command")
	}
}

func TestSpecContract(t *testing.T) {
	c := parseContract(readFile(t, specPath))
	// The spec gives each command a flag set. These facts are read back from the parsed table, so a
	// parser that silently found nothing fails here.
	for _, cmd := range []string{"prepare", "preview", "packet", "submit", "reread", "window",
		"search", "converge", "report", "run", "status", "abandon", "validate", "install", "doctor"} {
		if len(c[cmd]) == 0 {
			t.Errorf("spec contract has no flags for %s", cmd)
		}
	}
	if !c["report"]["--fail-on"] || !c["doctor"]["--harness"] || !c["prepare"]["--exclude"] {
		t.Errorf("spec contract is missing a flag the spec names: %v", c)
	}
}

func TestSkillCommandsExistInContract(t *testing.T) {
	c := parseContract(readFile(t, specPath))
	found := map[string]bool{}
	for _, f := range skillFiles(t) {
		if filepath.Ext(f) != ".md" {
			continue
		}
		r := scanSkillText(c, filepath.ToSlash(f), readFile(t, f))
		for _, p := range r.problems {
			t.Error(p)
		}
		for cmd := range r.commands {
			found[cmd] = true
		}
	}
	// The skill must walk the whole harness workflow, or the scan above proves nothing.
	for _, cmd := range []string{"prepare", "preview", "packet", "submit", "validate", "reread",
		"window", "search", "converge", "report", "status", "abandon"} {
		if !found[cmd] {
			t.Errorf("no skill file names the command %s", cmd)
		}
	}
}

func TestScannerCatchesViolations(t *testing.T) {
	c := parseContract(specSample)
	cases := []struct {
		name, text string
		want       string // substring of the single expected problem, empty for silence
	}{
		{"good fenced", "```\ncrosslens submit --run <id> --pass A <envelope.json>\n```\n", ""},
		{"good inline", "Run `crosslens status --run <id> --json` now.\n", ""},
		{"good bare flag", "Pass `--run <id>` every time.\n", ""},
		{"json is data", "```json\ncrosslens bogus --nothing\n```\n", ""},
		{"program name alone is prose", "The `crosslens` program.\n", ""},
		{"unknown command", "```\ncrosslens frobnicate --run <id>\n```\n", "unknown command frobnicate"},
		{"unknown flag", "```\ncrosslens submit --run <id> --force\n```\n", "flag --force is not a flag of submit"},
		{"flag of another command", "Use `crosslens prepare <repo> --run <id>`.\n", "flag --run is not a flag of prepare"},
		{"unknown inline command", "Use `crosslens frobnicate`.\n", "unknown command frobnicate"},
		{"unknown bare flag", "Pass `--bogus` always.\n", "flag --bogus is not in the contract"},
		{"no command", "```\ncrosslens\n```\n", "no command"},
		{"dollar prompt", "```sh\n$ crosslens submit --bogus\n```\n", "flag --bogus is not a flag of submit"},
	}
	for _, tc := range cases {
		t.Run(strings.ReplaceAll(tc.name, " ", "_"), func(t *testing.T) {
			got := scanSkillText(c, "f.md", tc.text).problems
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("good input flagged: %v", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], tc.want) {
				t.Fatalf("problems %v, want one containing %q", got, tc.want)
			}
		})
	}
}
