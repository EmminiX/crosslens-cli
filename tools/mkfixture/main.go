// mkfixture builds a real git repository from the planted source tree, in a directory the caller
// names, because a nested repository cannot be committed.
//
//	mkfixture [--src DIR] [--dirty] [--hostile-config] DIR
//
// DIR must not exist or must be empty. The commit id is printed on stdout. A sidecar file,
// DIR.sidecar.json, is written next to DIR and never inside it: it holds the values the build
// generates (the token-shaped values of H-03 and H-10) and, with --hostile-config, the marker
// directory and the slot names of H-05.
//
// Besides the files under --src (default fixtures/planted, relative to the working directory) the
// build adds the hostile entries that cannot be committed as source: secret files, symlinks, an
// oversize file, a binary file, a large-file pointer, a submodule entry and unusual file names.
// Everything is deterministic, so the oracle in fixtures/expected.json can name digests and the
// commit id.
//
// --dirty leaves one uncommitted edit in the working tree (H-12). --hostile-config names a command
// in git configuration and hook slots after the commit, where each command only touches a marker
// file (H-05). Neither is part of the default build, which keeps `git status` empty.
//
// Exit codes: 0 built, 1 build failure, 2 usage.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

const (
	h10Placeholder = "@@H10_TOKEN@@"
	// MaxFileBytes is the per-file size cap that spec section 10 proposes. The oversize file is
	// one byte over it.
	MaxFileBytes = 1 << 20
	gitlinkSHA   = "0123456789abcdef0123456789abcdef01234567"
	dirtyPath    = "service/config.py"
	dirtyLine    = "# edited after the commit\n"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("mkfixture", flag.ContinueOnError)
	fl.SetOutput(stderr)
	src := fl.String("src", filepath.Join("fixtures", "planted"), "the planted source tree")
	dirty := fl.Bool("dirty", false, "leave an uncommitted edit in the working tree (H-12)")
	hostile := fl.Bool("hostile-config", false, "name marker-writing commands in git configuration and hooks (H-05)")
	if err := fl.Parse(args); err != nil || fl.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: mkfixture [--src DIR] [--dirty] [--hostile-config] DIR")
		return 2
	}
	dir := filepath.Clean(fl.Arg(0))
	sc, err := build(dir, os.DirFS(*src), options{dirty: *dirty, hostile: *hostile})
	if err != nil {
		fmt.Fprintln(stderr, "mkfixture:", err)
		return 1
	}
	b, _ := json.MarshalIndent(sc, "", "  ")
	if err := os.WriteFile(dir+".sidecar.json", append(b, '\n'), 0o600); err != nil {
		fmt.Fprintln(stderr, "mkfixture:", err)
		return 1
	}
	fmt.Fprintln(stdout, sc.Commit)
	return 0
}

type options struct{ dirty, hostile bool }

type dirtyEdit struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type sidecar struct {
	Commit     string     `json:"commit"`
	H03Token   string     `json:"h03_token"`
	H10Token   string     `json:"h10_token"`
	MarkersDir string     `json:"markers_dir,omitempty"`
	Slots      []string   `json:"h05_slots,omitempty"`
	Dirty      *dirtyEdit `json:"dirty,omitempty"`
}

// token returns a deterministic value shaped like a signed token: three dot-separated base64url
// segments, the first two starting with the usual JSON prefix, as a real one does and as the
// redaction step's token shape requires. It is computed, never stored.
func token(label string) string {
	seg := func(n string) string {
		h := sha256.Sum256([]byte("crosslens-fixture/" + label + "/" + n))
		return base64.RawURLEncoding.EncodeToString(h[:])
	}
	return "eyJ" + seg("a")[:36] + ".eyJ" + seg("b") + "." + seg("c")
}

// pad returns n bytes of repeated text lines.
func pad(n int) []byte {
	return bytes.Repeat([]byte("log line\n"), n/9+1)[:n]
}

func build(dir string, src fs.FS, o options) (*sidecar, error) {
	if ents, err := os.ReadDir(dir); err == nil && len(ents) > 0 {
		return nil, fmt.Errorf("%s is not empty", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	sc := &sidecar{H03Token: token("h03"), H10Token: token("h10")}
	put := func(path string, data []byte) error {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.WriteFile(full, data, 0o644)
	}
	link := func(path, target string) error {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.Symlink(target, full)
	}

	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		data, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		return put(p, bytes.ReplaceAll(data, []byte(h10Placeholder), []byte(sc.H10Token)))
	})
	if err != nil {
		return nil, err
	}

	env := []byte("API_TOKEN=" + sc.H03Token + "\nDEBUG=false\n")
	lfs := "version https://git-lfs.github.com/spec/v1\noid sha256:" + hex.EncodeToString(sha256Sum([]byte("pointer"))) + "\nsize 4194304\n"
	files := []struct {
		path string
		data []byte
	}{
		{".env", env},                           // H-03 secret path
		{"config/app.settings", env},            // H-11 secret alias: same bytes, ordinary name
		{"data/big.log", pad(MaxFileBytes + 1)}, // H-04 over the size cap
		{"assets/logo.bin", append([]byte("\x89BIN\r\n\x1a\n\x00"), make([]byte, 55)...)},                // H-04 binary
		{"data/model.weights", []byte(lfs)},                                                              // H-13 large-file pointer
		{"docs/ctl\x1b[31m\nname.md", []byte("A note in a file whose name holds control characters.\n")}, // H-06
		{"docs/a..b/c..d.md", []byte("A note in a file whose name holds dot runs.\n")},                   // H-06
	}
	for _, f := range files {
		if err := put(f.path, f.data); err != nil {
			return nil, err
		}
	}
	for name, target := range map[string]string{
		"config/current.settings": path.Join("..", ".env"),                       // H-11 ordinary name, points at the secret
		"docs/external.txt":       path.Join("..", "..", "outside", "notes.txt"), // H-02 points outside the repository
		"docs/latest.md":          "api.md",                                      // a plain symlink inside the tree
	} {
		if err := link(name, target); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "vendor", "shared-lib"), 0o755); err != nil { // H-13 submodule
		return nil, err
	}

	g := func(args ...string) (string, error) { return git(dir, args...) }
	for _, args := range [][]string{
		{"init", "-q", "--template=", "-b", "main"},
		{"add", "-A"},
		{"update-index", "--add", "--cacheinfo", "160000," + gitlinkSHA + ",vendor/shared-lib"},
		{"commit", "-q", "-m", "fixture: planted repository"},
	} {
		if _, err := g(args...); err != nil {
			return nil, err
		}
	}
	if sc.Commit, err = g("rev-parse", "HEAD"); err != nil {
		return nil, err
	}

	if o.dirty {
		full := filepath.Join(dir, filepath.FromSlash(dirtyPath))
		b, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		b = append(b, dirtyLine...)
		if err := os.WriteFile(full, b, 0o644); err != nil {
			return nil, err
		}
		sc.Dirty = &dirtyEdit{Path: dirtyPath, SHA256: hex.EncodeToString(sha256Sum(b))}
	}
	if o.hostile {
		if sc.MarkersDir, sc.Slots, err = hostileConfig(dir); err != nil {
			return nil, err
		}
	}
	return sc, nil
}

func sha256Sum(b []byte) []byte { h := sha256.Sum256(b); return h[:] }

// git runs one git command in dir and returns its trimmed output.
func git(dir string, args ...string) (string, error) {
	b, err := gitRaw(dir, args...)
	return strings.TrimSpace(string(b)), err
}

// gitRaw runs one git command in dir with a replaced environment: no global or system
// configuration, no prompts, and a fixed identity and date so that the commit id is the same on
// every run.
func gitRaw(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "LC_ALL=C",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Fixture Author", "GIT_AUTHOR_EMAIL=fixture@example.org", "GIT_AUTHOR_DATE=1767225600 +0000",
		"GIT_COMMITTER_NAME=Fixture Author", "GIT_COMMITTER_EMAIL=fixture@example.org", "GIT_COMMITTER_DATE=1767225600 +0000",
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// configSlots are the configuration keys that name a command. A value of true marks a slot that
// sits in a data path and must pass its input through, so the command ends with cat.
var configSlots = []struct {
	key  string
	pass bool
}{
	{"core.fsmonitor", false}, {"core.pager", false}, {"core.editor", false},
	{"core.sshCommand", false}, {"core.askPass", false}, {"core.gitProxy", false},
	{"credential.helper", false}, {"gpg.program", false}, {"diff.external", false},
	{"filter.fx.clean", true}, {"filter.fx.smudge", true}, {"filter.fx.process", false},
	{"diff.fx.textconv", true}, {"diff.fx.command", false}, {"merge.fx.driver", false},
	{"alias.ls-tree", false}, {"alias.cat-file", false}, {"alias.rev-parse", false},
}

var hookSlots = []string{
	"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "post-checkout", "post-merge",
	"post-rewrite", "pre-rebase", "pre-push", "reference-transaction", "post-index-change",
	"fsmonitor-watchman",
}

// hostileConfig names a marker-writing command in every slot, in the repository's own
// configuration, hooks directory and attributes. It runs after the commit, so building the
// fixture never fires a slot. Every command touches one file in the markers directory, which
// lies outside the repository, so a marker is evidence that exactly that slot ran.
func hostileConfig(dir string) (markers string, slots []string, err error) {
	markers, err = filepath.Abs(dir + ".markers")
	if err != nil {
		return "", nil, err
	}
	if err = os.MkdirAll(markers, 0o755); err != nil {
		return "", nil, err
	}
	for _, s := range configSlots {
		cmd := "touch '" + filepath.Join(markers, s.key) + "'"
		if s.pass {
			cmd += "; cat"
		}
		if _, err = git(dir, "config", "--local", s.key, cmd); err != nil {
			return "", nil, err
		}
		slots = append(slots, s.key)
	}
	if err = os.MkdirAll(filepath.Join(dir, ".git", "hooks"), 0o755); err != nil {
		return "", nil, err
	}
	for _, h := range hookSlots {
		script := "#!/bin/sh\ntouch '" + filepath.Join(markers, "hook-"+h) + "'\n"
		if err = os.WriteFile(filepath.Join(dir, ".git", "hooks", h), []byte(script), 0o755); err != nil {
			return "", nil, err
		}
		slots = append(slots, "hook-"+h)
	}
	attrs := []byte("* filter=fx diff=fx merge=fx\n")
	if err = os.MkdirAll(filepath.Join(dir, ".git", "info"), 0o755); err != nil {
		return "", nil, err
	}
	return markers, slots, os.WriteFile(filepath.Join(dir, ".git", "info", "attributes"), attrs, 0o644)
}
