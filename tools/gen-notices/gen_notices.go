// gen_notices generates a THIRD_PARTY_NOTICES file from the modules linked
// into the built crosslens binary.
//
// Usage: go run ./tools/gen-notices [--check]
//
// With --check, it verifies that all dependencies have entries in THIRD_PARTY.md
// and exits with code 1 if any are missing.
// Without --check, it generates THIRD_PARTY_NOTICES from the dependencies.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run is main without the process: it takes the arguments and the two streams
// and returns the exit code, so the --check gate can be driven from a test.
func run(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("gen-notices", flag.ContinueOnError)
	fl.SetOutput(stderr)
	checkOnly := fl.Bool("check", false, "check that all dependencies have entries in THIRD_PARTY.md")
	if err := fl.Parse(args); err != nil {
		return 2
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	deps, err := getDependencies(repoRoot)
	if err != nil {
		fmt.Fprintf(stderr, "error getting dependencies: %v\n", err)
		return 1
	}

	if *checkOnly {
		missing, err := checkDependenciesInThirdParty(repoRoot, deps)
		if err != nil {
			fmt.Fprintf(stderr, "error checking dependencies: %v\n", err)
			return 1
		}
		if len(missing) > 0 {
			fmt.Fprintf(stderr, "Missing entries in THIRD_PARTY.md for:\n")
			for _, m := range missing {
				fmt.Fprintf(stderr, "  - %s\n", m)
			}
			return 1
		}
		fmt.Fprintln(stdout, "All dependencies have entries in THIRD_PARTY.md")

		noticesPath := filepath.Join(repoRoot, "THIRD_PARTY_NOTICES")
		committed, err := os.ReadFile(noticesPath)
		if err != nil {
			fmt.Fprintf(stderr, "error reading %s: %v\n", noticesPath, err)
			return 1
		}
		generated, err := generateNotices(repoRoot, deps)
		if err != nil {
			fmt.Fprintf(stderr, "error generating notices: %v\n", err)
			return 1
		}
		if string(committed) != generated {
			fmt.Fprintf(stderr, "%s is stale: regenerate with `go run ./tools/gen-notices`\n", noticesPath)
			return 1
		}
		return 0
	}

	// Generate THIRD_PARTY_NOTICES
	notices, err := generateNotices(repoRoot, deps)
	if err != nil {
		fmt.Fprintf(stderr, "error generating notices: %v\n", err)
		return 1
	}

	outPath := filepath.Join(repoRoot, "THIRD_PARTY_NOTICES")
	if err := os.WriteFile(outPath, []byte(notices), 0o644); err != nil {
		fmt.Fprintf(stderr, "error writing THIRD_PARTY_NOTICES: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Generated %s\n", outPath)
	return 0
}

func findRepoRoot() (string, error) {
	// Look for go.mod in parent directories
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found")
		}
		dir = parent
	}
}

func getDependencies(repoRoot string) ([]string, error) {
	// Build the binary and read its embedded module list: `go version -m`
	// names exactly what ships. `go list -m all` also names modules that are
	// never linked into the binary, so it cannot be the source here
	// (crosslens issue #80 finding 2).
	tmp, err := os.MkdirTemp("", "gen-notices-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	binPath := filepath.Join(tmp, "crosslens")

	build := exec.Command("go", "build", "-o", binPath, "./cmd/...")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("go build ./cmd/... failed: %v\n%s", err, out)
	}

	cmd := exec.Command("go", "version", "-m", binPath)
	cmd.Dir = repoRoot
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go version -m failed: %w", err)
	}

	var deps []string
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "dep" {
			deps = append(deps, fields[1]+" "+fields[2])
		}
	}
	if len(deps) == 0 {
		return nil, fmt.Errorf("go version -m reported no dependencies")
	}

	sort.Strings(deps)
	return deps, nil
}

func checkDependenciesInThirdParty(repoRoot string, deps []string) ([]string, error) {
	// Check that all direct dependencies (from go.mod) have entries in THIRD_PARTY.md
	// Indirect dependencies are not required to have entries

	// Get direct dependencies from go.mod
	directDeps, err := getDirectDependencies(repoRoot)
	if err != nil {
		return nil, err
	}

	// Get modules listed in THIRD_PARTY.md
	thirdPartyPath := filepath.Join(repoRoot, "THIRD_PARTY.md")
	thirdPartyModules, err := getModulesFromThirdPartyMD(thirdPartyPath)
	if err != nil {
		return nil, fmt.Errorf("reading THIRD_PARTY.md: %w", err)
	}

	// Check which direct dependencies are not in THIRD_PARTY.md
	var missing []string
	for _, dep := range directDeps {
		found := false
		for _, tpModule := range thirdPartyModules {
			if tpModule == dep {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, dep)
		}
	}

	return missing, nil
}

func getDirectDependencies(repoRoot string) ([]string, error) {
	goModPath := filepath.Join(repoRoot, "go.mod")
	content, err := os.ReadFile(goModPath)
	if err != nil {
		return nil, err
	}

	var deps []string
	lines := strings.Split(string(content), "\n")
	inRequire := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "require") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "require"))
			if strings.HasPrefix(rest, "(") {
				inRequire = true
				continue
			}
			// single-line require: module and version are on this line
			if parts := strings.Fields(rest); len(parts) > 0 && !strings.HasPrefix(parts[0], "//") {
				if !requireLineIsIndirect(rest) {
					deps = append(deps, parts[0])
				}
			}
			continue
		}
		if inRequire && (line == "" || line == ")" || strings.HasPrefix(line, "//")) {
			if line == ")" {
				inRequire = false
			}
			continue
		}
		if inRequire && !strings.HasPrefix(line, "//") && line != "" {
			parts := strings.Fields(line)
			if len(parts) > 0 && !strings.HasPrefix(parts[0], "//") {
				// Extract module path; block-form lines marked // indirect
				// are not direct dependencies (crosslens issue #80 finding 3)
				if !requireLineIsIndirect(line) {
					deps = append(deps, parts[0])
				}
			}
		}
	}
	return deps, nil
}

// requireLineIsIndirect reports whether a require line carries an
// // indirect marker, in block form (`golang.org/x/mod v0.41.0 // indirect`)
// or single-line form.
func requireLineIsIndirect(line string) bool {
	fields := strings.Fields(line)
	for i, f := range fields {
		if strings.HasPrefix(f, "//") {
			for _, c := range fields[i:] {
				if c == "indirect" {
					return true
				}
			}
			return false
		}
	}
	return false
}

func getModulesFromThirdPartyMD(path string) ([]string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var modules []string
	lines := strings.Split(string(content), "\n")

	for _, line := range lines {
		// Skip header and separator lines
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "|--") {
			continue
		}

		// Parse the first column (Name)
		parts := strings.Split(line, "|")
		if len(parts) >= 2 {
			name := strings.TrimSpace(parts[1])
			if name == "Name" || name == "Path" || name == "" {
				continue
			}
			// Extract module path from name
			module := extractModulePath(name)
			if module != "" {
				modules = append(modules, module)
			}
		}
	}

	return modules, nil
}

func getModulesWithLicenseFiles(dir string) ([]string, error) {
	var modules []string

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			// Check if there's a LICENSE file in this directory
			licensePath := filepath.Join(dir, entry.Name(), "LICENSE")
			if _, err := os.Stat(licensePath); err == nil {
				modules = append(modules, entry.Name())
			}
			// Also check for LICENSE.md
			licenseMdPath := filepath.Join(dir, entry.Name(), "LICENSE.md")
			if _, err := os.Stat(licenseMdPath); err == nil {
				modules = append(modules, entry.Name())
			}
		}
	}

	return modules, nil
}

func extractModulePath(name string) string {
	// Remove anything after a space or opening parenthesis
	// e.g., "golang.org/x/text (unicode/norm)" -> "golang.org/x/text"
	// e.g., "SARIF 2.1.0 JSON Schema (errata 01)" -> "SARIF"
	// We want to extract the module path which is typically a URL-like string

	// Try to find a module path pattern (contains / or starts with a domain)
	parts := strings.Fields(name)
	for _, part := range parts {
		// Check if it looks like a module path
		if strings.Contains(part, "/") || strings.Contains(part, ".") {
			// Remove trailing punctuation
			part = strings.TrimRight(part, "(),:;.")
			return part
		}
	}

	// If no / or . found, return the first part
	if len(parts) > 0 {
		return strings.TrimRight(parts[0], "(),:;.")
	}
	return ""
}

func generateNotices(repoRoot string, deps []string) (string, error) {
	// Classify against go.mod's direct requires: the binary records what is
	// linked, go.mod records which of those the module declares directly.
	directList, err := getDirectDependencies(repoRoot)
	if err != nil {
		return "", err
	}
	directSet := make(map[string]bool, len(directList))
	for _, d := range directList {
		directSet[d] = true
	}

	var sb strings.Builder
	sb.WriteString("# Third-Party Notices\n\n")
	sb.WriteString("This file lists the modules linked into the built crosslens binary and credits adapted guidance.\n\n")
	sb.WriteString("## Direct Dependencies\n\n")

	// Separate direct and indirect dependencies
	var direct, indirect []string
	for _, dep := range deps {
		parts := strings.Fields(dep)
		if len(parts) >= 2 {
			if directSet[parts[0]] {
				direct = append(direct, dep)
			} else {
				indirect = append(indirect, dep)
			}
		}
	}

	// Write direct dependencies
	for _, dep := range direct {
		parts := strings.Fields(dep)
		if len(parts) >= 2 {
			sb.WriteString(fmt.Sprintf("- %s (%s)\n", parts[0], parts[1]))
		}
	}

	sb.WriteString("\n## Indirect Dependencies\n\n")
	for _, dep := range indirect {
		parts := strings.Fields(dep)
		if len(parts) >= 2 {
			sb.WriteString(fmt.Sprintf("- %s (%s)\n", parts[0], parts[1]))
		}
	}

	sb.WriteString("\n## Licence Texts\n\n")
	sb.WriteString("Licence texts for these dependencies are stored in the third_party/ directory.\n")
	sb.WriteString("See THIRD_PARTY.md for the complete provenance record.\n")
	sb.WriteString("\n## Adapted Guidance\n\n")
	sb.WriteString("The security lens adapts Cloudflare's security-audit-skill (MIT).\n")
	sb.WriteString("The licence is included at third_party/cloudflare/security-audit-skill/LICENSE.\n")

	return sb.String(), nil
}
