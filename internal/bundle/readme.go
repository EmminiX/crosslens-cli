package bundle

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

// LoadRecords parses every record file directly inside dir of fsys, sorted by file name.
func LoadRecords(fsys fs.FS, dir string) ([]Record, error) {
	names, err := fs.Glob(fsys, path.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []Record
	for _, n := range names {
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		var r Record
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// Markers delimit the generated compatibility table in the README.
const (
	TableStart = "<!-- compat-table:start -->"
	TableEnd   = "<!-- compat-table:end -->"
)

var surfaceNames = []struct{ id, name string }{
	{"claude-code", "Claude Code"}, {"codex-cli", "Codex CLI"}, {"hermes", "Hermes Agent"},
	{"pi", "Pi"}, {"kimi", "Kimi Code"}, {"plain-api", "Plain API"},
}

// statusText is how a derived status reads in the table. Spec 6.4 fixes the install-verified wording.
var statusText = map[string]string{
	StatusVerified:        "verified",
	StatusInstallVerified: "install verified, not yet run in a live session",
	StatusUnverified:      "unverified",
}

// Table renders the compatibility table: one row per surface and platform, in a fixed order, with
// the tested surface version and the date beside every status. It is a pure function of the records.
func Table(records []Record, series string) string {
	var sb strings.Builder
	sb.WriteString("| Surface | Platform | Status | Tested surface version | Date |\n|---|---|---|---|---|\n")
	for _, s := range surfaceNames {
		for _, platform := range []string{"linux", "macos"} {
			st, rec := Applying(records, s.id, platform, series)
			version, date := "-", "-"
			if rec != nil {
				version, date = rec.SurfaceVersion, rec.Date
			}
			fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s |\n", s.name, platform, statusText[st], version, date)
		}
	}
	return sb.String()
}

// statusWord finds a status claim written by hand: "verified", "install verified", "install-verified".
var statusWord = regexp.MustCompile(`(?i)\bverified\b`)

// A harness name next to "works", in either order, across any whitespace including a line break.
var worksClaim = regexp.MustCompile(`(?i)\b(?:(?:claude code|codex cli|hermes agent|hermes|pi|kimi code|kimi|plain api)\s+works\b|works\s+(?:with|on|in)\s+(?:claude code|codex cli|hermes agent|hermes|pi|kimi code|kimi|plain api)\b)`)

// CheckReadme holds the README to the records (spec 6.2): the text between the markers must be the
// generated table byte for byte, and neither a status word nor a "works" claim about a harness may appear anywhere else in the file.
func CheckReadme(readme, table string) []string {
	start, end := strings.Index(readme, TableStart), strings.Index(readme, TableEnd)
	if strings.Count(readme, TableStart) != 1 || strings.Count(readme, TableEnd) != 1 || end < start {
		return []string{"readme-markers: the README needs exactly one " + TableStart + " followed by one " + TableEnd}
	}
	var out []string
	if block := readme[start+len(TableStart) : end]; block != "\n"+table {
		out = append(out, "readme-table: the text between the markers is not the generated table; run go run ./tools/readmetable")
	}
	outside := readme[:start] + readme[end+len(TableEnd):]
	for i, l := range strings.Split(outside, "\n") {
		if statusWord.MatchString(l) {
			out = append(out, fmt.Sprintf("readme-overstates: a status word outside the generated table: %q (line %d of the text outside it)", strings.TrimSpace(l), i+1))
		}
	}
	for _, loc := range worksClaim.FindAllStringIndex(outside, -1) {
		out = append(out, fmt.Sprintf("readme-overstates: a works claim outside the generated table: %q (line %d of the text outside it)",
			strings.Join(strings.Fields(outside[loc[0]:loc[1]]), " "), 1+strings.Count(outside[:loc[0]], "\n")))
	}
	return out
}

// ReplaceTable returns readme with the text between the markers replaced by table.
func ReplaceTable(readme, table string) (string, error) {
	start, end := strings.Index(readme, TableStart), strings.Index(readme, TableEnd)
	if strings.Count(readme, TableStart) != 1 || strings.Count(readme, TableEnd) != 1 || end < start {
		return "", fmt.Errorf("the README needs exactly one %s followed by one %s", TableStart, TableEnd)
	}
	return readme[:start+len(TableStart)] + "\n" + table + readme[end:], nil
}
