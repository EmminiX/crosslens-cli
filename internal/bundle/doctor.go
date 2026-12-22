package bundle

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// Report is what `doctor --harness <name> --json` prints (spec 6.1 W1).
type Report struct {
	Harness        string `json:"harness"`
	Platform       string `json:"platform"`
	HarnessVersion string `json:"harness_version,omitempty"`
	InstallRoot    string `json:"install_root,omitempty"`
	// Bundle is present, modified (the files differ from what was installed), foreign (a skill
	// directory crosslens did not write) or absent.
	Bundle        string `json:"bundle"`
	BundleDigest  string `json:"bundle_digest,omitempty"`
	MatchesBinary bool   `json:"matches_binary"`
	Status        string `json:"status"`
	LiveSession   bool   `json:"live_session"`
	Error         string `json:"error,omitempty"`
	Message       string `json:"message,omitempty"`
}

// Platform names the record platform of the running system.
func Platform() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}

// Doctor reports on one harness. Status is derived from records and never stored: with none it is
// unverified. A refusal (unknown version, harness not found) fills Error and leaves Bundle absent.
func Doctor(o Options, records []Record) Report {
	r := Report{Harness: o.Harness, Platform: Platform(), Bundle: "absent", Status: StatusUnverified}
	if o.Home == "" {
		r.Error, r.Message = "no-home", "no home directory to install under"
		return r
	}
	_, v, root, err := resolve(o.Harness, o.Detect)
	if err != nil {
		var e *Error
		if asError(err, &e) {
			r.Error, r.Message = e.Code, e.Msg
		}
		return r
	}
	r.HarnessVersion = versionString(v)
	r.InstallRoot = root
	r.Status = Derive(records, o.Harness, r.Platform, Series)
	r.LiveSession = r.Status == StatusVerified
	dir := targetDir(o.Home, root)
	fi, err := os.Lstat(dir)
	if err != nil {
		return r
	}
	b, rerr := os.ReadFile(filepath.Join(dir, MarkerFile))
	var m marker
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() || rerr != nil || json.Unmarshal(b, &m) != nil || m.BundleDigest == "" {
		r.Bundle = "foreign"
		return r
	}
	data, ok := readInstalled(dir)
	r.BundleDigest = Digest(data)
	r.Bundle = "present"
	if !ok || r.BundleDigest != m.BundleDigest {
		r.Bundle = "modified"
	}
	if want, err := EmbeddedDigest(); err == nil {
		r.MatchesBinary = r.Bundle == "present" && r.BundleDigest == want
	}
	return r
}

// readInstalled reads every file under dir except the marker. ok is false if anything under it is
// not a regular file, so a link planted in the directory shows as modified.
func readInstalled(dir string) (map[string][]byte, bool) {
	data := map[string][]byte{}
	ok := true
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(dir, p)
		switch {
		case err != nil:
			ok = false
		case d.IsDir() || rel == MarkerFile:
		case !d.Type().IsRegular():
			ok = false
		default:
			if b, err := os.ReadFile(p); err == nil {
				data[filepath.ToSlash(rel)] = b
			} else {
				ok = false
			}
		}
		return nil
	})
	return data, ok
}
