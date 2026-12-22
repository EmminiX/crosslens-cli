package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// rename is os.Rename; a test replaces it to fail one step.
var rename = os.Rename

// MarkerFile is written last inside a directory this package installed. A skill directory without
// it was not written by crosslens and is never overwritten without Force.
const MarkerFile = ".crosslens-bundle.json"

type marker struct {
	BundleDigest string `json:"bundle_digest"`
}

// Options says where and for which harness. Home is the directory the mapped root is relative to.
type Options struct {
	Harness string
	Home    string
	Detect  Detector
	Force   bool
}

// Result is what Install placed.
type Result struct {
	Harness        string `json:"harness"`
	HarnessVersion string `json:"harness_version"`
	InstallRoot    string `json:"install_root"`
	Path           string `json:"path"`
	BundleDigest   string `json:"bundle_digest"`
}

// Install places the embedded bundle in the harness's skills directory. It refuses a harness
// version outside the mapping, and a skill directory that it did not write unless Force is set.
func Install(o Options) (Result, error) {
	if o.Home == "" {
		return Result{}, refuse("no-home", "no home directory to install under")
	}
	_, v, root, err := resolve(o.Harness, o.Detect)
	if err != nil {
		return Result{}, err
	}
	target := targetDir(o.Home, root)
	if fi, err := os.Lstat(target); err == nil {
		if !o.Force && (fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() || !readMarker(target)) {
			return Result{}, refuse("foreign-directory", "%s exists and crosslens did not write it; pass --force to replace it", root)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Result{}, refuse("unreadable-install-root", "cannot inspect %s: %v", root, err)
	}
	paths, data, err := Files()
	if err != nil {
		return Result{}, err
	}
	digest := Digest(data)
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Result{}, refuse("unwritable-install-root", "cannot create %s: %v", parent, err)
	}
	stage, err := os.MkdirTemp(parent, ".crosslens-stage-")
	if err != nil {
		return Result{}, refuse("unwritable-install-root", "cannot stage under %s: %v", parent, err)
	}
	defer os.RemoveAll(stage)
	for _, p := range paths {
		dst := filepath.Join(stage, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Result{}, err
		}
		if err := os.WriteFile(dst, data[p], 0o644); err != nil {
			return Result{}, err
		}
	}
	mb, _ := json.Marshal(marker{digest})
	if err := os.WriteFile(filepath.Join(stage, MarkerFile), append(mb, '\n'), 0o644); err != nil {
		return Result{}, err
	}
	// Replace without a window in which the old install is half deleted: move it aside, move the
	// stage in, then delete the old copy. A failure after the first move puts the old install back.
	aside := fmt.Sprintf("%s.old-%d", target, os.Getpid())
	_, statErr := os.Lstat(target)
	hadOld := statErr == nil
	os.RemoveAll(aside)
	if hadOld {
		if err := rename(target, aside); err != nil {
			return Result{}, refuse("unwritable-install-root", "cannot replace %s: %v", root, err)
		}
	}
	if err := rename(stage, target); err != nil {
		if hadOld {
			rename(aside, target)
		}
		return Result{}, fmt.Errorf("place bundle: %w", err)
	}
	os.RemoveAll(aside)
	return Result{o.Harness, fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]), root, target, digest}, nil
}

func readMarker(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, MarkerFile))
	var m marker
	return err == nil && json.Unmarshal(b, &m) == nil && m.BundleDigest != ""
}
