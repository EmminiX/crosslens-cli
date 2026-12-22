// Package bundle places the embedded skill bundle where a harness loads skills, checks what is
// installed, and holds the checks on the compatibility records (spec sections 6.1 to 6.4).
package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/EmminiX/crosslens-cli/skill"
)

// SkillName is the directory the bundle is placed in, inside a harness's skills directory.
const SkillName = "crosslens"

// Series is the crosslens minor version that compatibility records must name (spec 6.2).
const Series = "0.1"

// Files returns the bundle: every embedded file by slash-separated path, in sorted order.
func Files() (paths []string, data map[string][]byte, err error) {
	data = map[string][]byte{}
	err = fs.WalkDir(skill.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(skill.FS, p)
		data[p] = b
		paths = append(paths, p)
		return err
	})
	sort.Strings(paths)
	return paths, data, err
}

// Digest is the bundle digest of a set of files: sha256 over one "path<TAB>sha256<LF>" line per
// file in sorted path order. The same function digests the embedded bundle and an installed one.
func Digest(data map[string][]byte) string {
	paths := make([]string, 0, len(data))
	for p := range data {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var sb strings.Builder
	for _, p := range paths {
		sum := sha256.Sum256(data[p])
		fmt.Fprintf(&sb, "%s\t%s\n", p, hex.EncodeToString(sum[:]))
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// EmbeddedDigest is the digest of the bundle this binary carries.
func EmbeddedDigest() (string, error) {
	_, data, err := Files()
	if err != nil {
		return "", err
	}
	return Digest(data), nil
}
