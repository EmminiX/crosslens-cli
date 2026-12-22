// mkdist writes the five release archives, SHA256SUMS and provenance.json from a BINDIR.
//
//	Usage: mkdist <bindir> <outdir>
//
// Exit codes: 0 done, 2 usage, 1 input/build failure.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type target struct {
	npm    string // npm target name
	goos   string
	goarch string
	bin    string // binary filename within the archive
}

var targets = []target{
	{"darwin-arm64", "darwin", "arm64", "crosslens"},
	{"darwin-x64", "darwin", "amd64", "crosslens"},
	{"linux-arm64", "linux", "arm64", "crosslens"},
	{"linux-x64", "linux", "amd64", "crosslens"},
	{"win32-x64", "windows", "amd64", "crosslens.exe"},
}

// textFiles lists the files to include in every archive (beside the binary).
// They are read from git at the release commit.
var textFiles = []string{
	"LICENSE",
	"NOTICE",
	"README.md",
	"SECURITY.md",
	"THIRD_PARTY.md",
	"THIRD_PARTY_NOTICES",
	"third_party/cloudflare/security-audit-skill/LICENSE",
	"third_party/github.com/santhosh-tekuri/jsonschema/v6/LICENSE",
	"third_party/golang.org/x/text/LICENSE",
	"third_party/lexend/LICENSE",
	"third_party/literata/LICENSE",
	"third_party/schemas/LICENSE.md",
}

type buildInfo struct {
	Version         string `json:"version"`
	Commit          string `json:"commit"`
	SourceDateEpoch int64  `json:"source_date_epoch"`
	GoVersion       string `json:"go_version"`
	Image           string `json:"image"`
}

type artifact struct {
	Target        string `json:"target"`
	Archive       string `json:"archive"`
	ArchiveSHA256 string `json:"archive_sha256"`
	BinarySHA256  string `json:"binary_sha256"`
}

type provenance struct {
	Version         string     `json:"version"`
	Commit          string     `json:"commit"`
	GoVersion       string     `json:"go_version"`
	Image           string     `json:"image"`
	SourceDateEpoch int64      `json:"source_date_epoch"`
	Artifacts       []artifact `json:"artifacts"`
}

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: mkdist <bindir> <outdir>")
		return 2
	}
	bindir := filepath.Clean(args[0])
	outdir := filepath.Clean(args[1])

	// Preflight: validate BINDIR inventory before any writes.
	if err := validateBindir(bindir); err != nil {
		fmt.Fprintln(os.Stderr, "mkdist: invalid BINDIR:", err)
		return 1
	}

	// Read build.json
	bi, err := readBuildInfo(filepath.Join(bindir, "build.json"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkdist:", err)
		return 1
	}

	// Preflight: refuse existing outdir.
	if _, err := os.Stat(outdir); err == nil {
		fmt.Fprintln(os.Stderr, "mkdist: outdir already exists")
		return 2
	} else if !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "mkdist:", err)
		return 1
	}

	// Preflight: read text files from git and binaries before creating outdir.
	textContents := make(map[string][]byte, len(textFiles))
	for _, p := range textFiles {
		data, err := gitShow(bi.Commit, p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mkdist: git show %s:%s: %v\n", bi.Commit, p, err)
			return 1
		}
		textContents[p] = data
	}

	// Preflight: read all binaries.
	binData := make(map[string][]byte, len(targets))
	for _, t := range targets {
		binPath := filepath.Join(bindir, t.npm, t.bin)
		data, err := os.ReadFile(binPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mkdist: read binary %s: %v\n", binPath, err)
			return 1
		}
		binData[t.npm] = data
	}

	// All preflight checks passed. Create outdir and write artifacts.
	if err := os.MkdirAll(outdir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdist:", err)
		return 1
	}

	mtime := time.Unix(bi.SourceDateEpoch, 0)
	var artifacts []artifact

	for _, t := range targets {
		data := binData[t.npm]
		binarySHA256 := sha256Sum(data)

		archiveName := archiveName(bi.Version, t.npm)
		archivePath := filepath.Join(outdir, archiveName)

		var archiveSHA256 string
		if t.goos == "windows" {
			archiveSHA256, err = writeZip(archivePath, t.bin, data, textContents, mtime)
		} else {
			archiveSHA256, err = writeTarGz(archivePath, t.bin, data, textContents, mtime)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "mkdist: %s: %v\n", archiveName, err)
			return 1
		}

		artifacts = append(artifacts, artifact{
			Target:        t.npm,
			Archive:       archiveName,
			ArchiveSHA256: archiveSHA256,
			BinarySHA256:  binarySHA256,
		})
	}

	// Sort artifacts by target.
	sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Target < artifacts[j].Target })

	// Write SHA256SUMS.
	if err := writeSHA256SUMS(filepath.Join(outdir, "SHA256SUMS"), artifacts); err != nil {
		fmt.Fprintln(os.Stderr, "mkdist:", err)
		return 1
	}

	// Write provenance.json.
	prov := provenance{
		Version:         bi.Version,
		Commit:          bi.Commit,
		GoVersion:       bi.GoVersion,
		Image:           bi.Image,
		SourceDateEpoch: bi.SourceDateEpoch,
		Artifacts:       artifacts,
	}
	if err := writeJSON(filepath.Join(outdir, "provenance.json"), prov); err != nil {
		fmt.Fprintln(os.Stderr, "mkdist:", err)
		return 1
	}

	return 0
}

func readBuildInfo(path string) (*buildInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var bi buildInfo
	if err := json.Unmarshal(data, &bi); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &bi, nil
}

func gitShow(commit, path string) ([]byte, error) {
	cmd := exec.Command("git", "show", commit+":"+path)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git show %s:%s: %w", commit, path, err)
	}
	return out, nil
}

func archiveName(version, npmTarget string) string {
	if npmTarget == "win32-x64" {
		return fmt.Sprintf("crosslens-%s-win32-x64.zip", version)
	}
	return fmt.Sprintf("crosslens-%s-%s.tar.gz", version, npmTarget)
}

// sortedEntry holds a path and its content, sorted by path name.
type sortedEntry struct {
	path    string
	content []byte
	mode    int64 // 0644 or 0755
}

// collectEntries returns the archive entries in sorted order.
func collectEntries(binName string, binData []byte, textContents map[string][]byte) []sortedEntry {
	var entries []sortedEntry
	entries = append(entries, sortedEntry{binName, binData, 0o755})
	for _, p := range textFiles {
		entries = append(entries, sortedEntry{p, textContents[p], 0o644})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	return entries
}

func writeTarGz(dst, binName string, binData []byte, textContents map[string][]byte, mtime time.Time) (string, error) {
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	defer f.Close()

	hasher := sha256.New()
	mw := io.MultiWriter(f, hasher)

	// gzip with no name and no time.
	gw, err := gzip.NewWriterLevel(mw, gzip.BestCompression)
	if err != nil {
		return "", err
	}
	gw.Header.Name = ""
	gw.Header.ModTime = time.Time{}

	tw := tar.NewWriter(gw)

	entries := collectEntries(binName, binData, textContents)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:    e.path,
			Mode:    e.mode,
			Uid:     0,
			Gid:     0,
			Uname:   "",
			Gname:   "",
			ModTime: mtime,
			Format:  tar.FormatUSTAR,
		}
		hdr.Size = int64(len(e.content))
		if err := tw.WriteHeader(hdr); err != nil {
			tw.Close()
			gw.Close()
			return "", fmt.Errorf("tar write header %s: %w", e.path, err)
		}
		if _, err := tw.Write(e.content); err != nil {
			tw.Close()
			gw.Close()
			return "", fmt.Errorf("tar write %s: %w", e.path, err)
		}
	}

	if err := tw.Close(); err != nil {
		gw.Close()
		return "", err
	}
	if err := gw.Close(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func writeZip(dst, binName string, binData []byte, textContents map[string][]byte, mtime time.Time) (string, error) {
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	defer f.Close()

	hasher := sha256.New()
	mw := io.MultiWriter(f, hasher)

	zw := zip.NewWriter(mw)

	entries := collectEntries(binName, binData, textContents)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:     e.path,
			Method:   zip.Deflate,
			Modified: mtime,
		}
		hdr.SetMode(os.FileMode(e.mode))
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			zw.Close()
			return "", fmt.Errorf("zip create %s: %w", e.path, err)
		}
		if _, err := w.Write(e.content); err != nil {
			zw.Close()
			return "", fmt.Errorf("zip write %s: %w", e.path, err)
		}
	}

	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func writeSHA256SUMS(path string, artifacts []artifact) error {
	var lines []string
	for _, a := range artifacts {
		lines = append(lines, fmt.Sprintf("%s  %s", a.ArchiveSHA256, a.Archive))
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func writeJSON(path string, v interface{}) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func sha256Sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// validateBindir checks that bindir contains exactly build.json and the five target
// directories, each holding a regular (non-symlink) binary. It uses Lstat so symlinks
// are detected rather than followed.
func validateBindir(bindir string) error {
	entries, err := os.ReadDir(bindir)
	if err != nil {
		return err
	}

	expectedDirs := make(map[string]bool, len(targets))
	for _, t := range targets {
		expectedDirs[t.npm] = true
	}

	hasBuildJSON := false
	for _, e := range entries {
		if e.Name() == "build.json" {
			if !e.Type().IsRegular() {
				return fmt.Errorf("build.json is not a regular file")
			}
			hasBuildJSON = true
			continue
		}
		if !expectedDirs[e.Name()] {
			return fmt.Errorf("unexpected entry: %s", e.Name())
		}
		if !e.IsDir() {
			return fmt.Errorf("expected directory for target %s, got file", e.Name())
		}
		delete(expectedDirs, e.Name())
	}
	if !hasBuildJSON {
		return fmt.Errorf("build.json not found")
	}
	if len(expectedDirs) > 0 {
		missing := make([]string, 0, len(expectedDirs))
		for d := range expectedDirs {
			missing = append(missing, d)
		}
		sort.Strings(missing)
		return fmt.Errorf("missing target directories: %s", strings.Join(missing, ", "))
	}

	// Each target directory holds exactly its binary, and it is a regular file.
	for _, t := range targets {
		files, err := os.ReadDir(filepath.Join(bindir, t.npm))
		if err != nil {
			return err
		}
		if len(files) != 1 || files[0].Name() != t.bin {
			return fmt.Errorf("target %s must hold exactly %s", t.npm, t.bin)
		}
		binPath := filepath.Join(bindir, t.npm, t.bin)
		fi, err := os.Lstat(binPath)
		if err != nil {
			return fmt.Errorf("binary %s: %w", binPath, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("binary %s is a symlink", binPath)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("binary %s is not a regular file", binPath)
		}
	}
	return nil
}
