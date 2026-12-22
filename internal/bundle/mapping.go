package bundle

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Error is a refusal with its place in the exit-code table and a stable code for scripts.
type Error struct {
	Exit int
	Code string
	Msg  string
}

func (e *Error) Error() string   { return e.Msg }
func (e *Error) ExitCode() int   { return e.Exit }
func (e *Error) ErrCode() string { return e.Code }

const exitInput = 3

func refuse(code, format string, a ...any) *Error {
	return &Error{Exit: exitInput, Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Version is a harness version, major.minor.patch.
type Version [3]int

var versionRE = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// ParseVersion takes the first major.minor.patch in a harness's own version output.
func ParseVersion(s string) (Version, bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	var v Version
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func (v Version) less(o Version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}
	return false
}

// Entry maps a half-open range of harness versions, Min included and Max excluded, to the install
// root of the skills directory, relative to the user's home.
type Entry struct {
	Min, Max Version
	Root     string
}

// Harness is one surface that has an install mapping. Command is the harness's own version command.
type Harness struct {
	Command []string
	Entries []Entry
	// EnvDir names the variable that moves the harness's configuration directory. When it is set,
	// the harness reads skills from $EnvDir/skills and the root is that absolute path.
	EnvDir string
	// Other, when the version output matches it, means the command belongs to a different product
	// with the same name; the harness is refused with OtherMsg and nothing is guessed.
	Other    *regexp.Regexp
	OtherMsg string
}

// Mapping is the versioned mapping of spec 6.3. A harness version outside every range is refused,
// never guessed. The ranges and roots are the vendors' documented skill directories and must be
// re-read against the vendor's documentation before each release; a live proof (W1 to W4) records
// the version it ran against. Hermes Agent, Pi and Kimi Code were added with milestone M7; their roots and ranges are
// assumptions to re-read against each vendor's documentation (see the M7 pull request).
var Mapping = map[string]Harness{
	"claude-code": {
		Command: []string{"claude", "--version"},
		EnvDir:  "CLAUDE_CONFIG_DIR",
		Entries: []Entry{{Version{2, 0, 20}, Version{3, 0, 0}, ".claude/skills"}},
	},
	"codex-cli": {
		Command: []string{"codex", "--version"},
		EnvDir:  "CODEX_HOME",
		Entries: []Entry{{Version{0, 60, 0}, Version{1, 0, 0}, ".codex/skills"}},
	},
	"hermes": {
		Command: []string{"hermes", "--version"},
		EnvDir:  "HERMES_HOME",
		Entries: []Entry{{Version{0, 1, 0}, Version{1, 0, 0}, ".hermes/skills"}},
	},
	"pi": {
		Command: []string{"pi", "--version"},
		EnvDir:  "PI_CODING_AGENT_DIR",
		Entries: []Entry{{Version{0, 50, 0}, Version{1, 0, 0}, ".pi/agent/skills"}},
	},
	"kimi": {
		Command: []string{"kimi", "--version"},
		EnvDir:  "KIMI_CODE_HOME",
		Entries: []Entry{{Version{2, 0, 0}, Version{3, 0, 0}, ".kimi-code/skills"}},
		// kimi-cli, a different product that keeps its data in the .kimi directory, answers "kimi, version 1.49.0".
		Other:    regexp.MustCompile(`(?i)\bkimi,\s+version\b`),
		OtherMsg: "this kimi command is kimi-cli (it prints \"kimi, version ...\"), not Kimi Code; crosslens installs into Kimi Code only, whose kimi --version prints a bare version such as 2.1.1",
	},
}

// Root returns the install root, relative to home, that the mapping gives for v.
func (h Harness) Root(v Version) (string, bool) {
	for _, e := range h.Entries {
		if !v.less(e.Min) && v.less(e.Max) {
			return e.Root + "/" + SkillName, true
		}
	}
	return "", false
}

// Detector reports the installed version of a harness, as the text of its version command.
type Detector func(h Harness) (string, error)

// ExecDetect runs the harness's own version command.
func ExecDetect(h Harness) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, h.Command[0], h.Command[1:]...).Output()
	return string(out), err
}

// resolve finds the mapping row for a harness name and its installed version.
func resolve(name string, detect Detector) (Harness, Version, string, error) {
	h, ok := Mapping[name]
	if !ok {
		return h, Version{}, "", refuse("unsupported-harness", "no install mapping for harness %q yet. Supported harnesses: %s", name, strings.Join(slices.Sorted(maps.Keys(Mapping)), ", "))
	}
	text, err := detect(h)
	if err != nil {
		return h, Version{}, "", refuse("harness-not-found", "cannot run %q to read the %s version: %v", h.Command[0], name, err)
	}
	if h.Other != nil && h.Other.MatchString(text) {
		return h, Version{}, "", refuse("wrong-product", "%s", h.OtherMsg)
	}
	v, ok := ParseVersion(text)
	if !ok {
		return h, v, "", refuse("unknown-harness-version", "the %s version output has no major.minor.patch", name)
	}
	root, ok := h.Root(v)
	if !ok {
		return h, v, "", refuse("unknown-harness-version", "%s %d.%d.%d is outside the versions this crosslens knows an install root for", name, v[0], v[1], v[2])
	}
	if dir := os.Getenv(h.EnvDir); h.EnvDir != "" && dir != "" {
		if !filepath.IsAbs(dir) {
			return h, v, "", refuse("invalid-environment", "%s must be an absolute path", h.EnvDir)
		}
		root = filepath.ToSlash(filepath.Join(dir, "skills", SkillName))
	}
	return h, v, root, nil
}

// targetDir is where a root lands: an absolute root (from an environment variable) as it is, a
// mapped root under home.
func targetDir(home, root string) string {
	if filepath.IsAbs(root) {
		return filepath.FromSlash(root)
	}
	return filepath.Join(home, filepath.FromSlash(root))
}
