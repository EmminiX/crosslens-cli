package snapshot

import (
	"path"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// The built-in secret-path rules of spec section 10. Matching ignores case and folds look-alike
// letters (see fold). The operator can add to them with CROSSLENS_SECRET_GLOBS; nothing can remove
// from them.
var (
	secretDirs = []string{".ssh", ".aws", ".gnupg", ".azure", ".kube"}
	// secretPairs are a directory and the entry directly under it that is secret, though the
	// directory is not: the gcloud settings folder under .config holds credentials, and the Docker
	// client keeps registry auths in .docker/config.json.
	secretPairs    = [][2]string{{".config", "gcloud"}, {".docker", "config.json"}, {"config", "database.yml"}, {"config", "database.yaml"}}
	secretNames    = []string{".envrc", ".vault-token", ".s3cfg", ".boto", ".terraformrc", ".yarnrc.yml", "secring.gpg", "serviceaccountkey.json", "wp-config.php", ".netrc", ".npmrc", ".pypirc", ".pgpass", ".git-credentials", ".htpasswd", ".dockercfg", "credentials", "credentials.json", "secrets.json", "secrets.yml", "secrets.yaml", "secrets.toml", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "terraform.tfvars", "kubeconfig", "application_default_credentials.json"}
	secretSuffixes = []string{".env", ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".ppk", ".kdbx", ".asc", ".tfvars", ".tfstate", ".tfstate.backup"}
)

// confusables maps letters that read the same as a Latin letter in a file name to that letter, for
// the letters the built-in names use. ponytail: a short table, not the full Unicode confusables
// list; extend it when a name is found that slips through.
var confusables = map[rune]rune{
	'\u0430': 'a', '\u0441': 'c', '\u0435': 'e', '\u043e': 'o', '\u0440': 'p', '\u0445': 'x', '\u0443': 'y', '\u0456': 'i', '\u0458': 'j', '\u0455': 's', '\u0501': 'd', '\u04bb': 'h', '\u051b': 'q', '\u051d': 'w', '\u04cf': 'l', '\u043a': 'k',
	'\u03bf': 'o', '\u03bd': 'v', '\u03c1': 'p', '\u03b9': 'i', '\u03ba': 'k', '\u03b1': 'a', '\u0131': 'i', '\u017f': 's',
}

// fold lowercases a path and reduces what a reader cannot tell apart to one spelling: compatibility
// forms (full-width letters), accents, zero-width and other format characters, and the look-alike
// letters of confusables. It is used to compare names only; the path itself is never rewritten.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Cf, r):
			return -1
		case confusables[r] != 0:
			return confusables[r]
		}
		return r
	}, strings.ToLower(norm.NFKD.String(s)))
}

// IsSecretPath reports whether a repository-relative path names a secret by the built-in rules or
// by the operator's extra globs.
func IsSecretPath(p string, extra []string) bool {
	segs := strings.Split(fold(p), "/")
	base := segs[len(segs)-1]
	for i, s := range segs {
		if contains(secretDirs, s) {
			return true
		}
		for _, pair := range secretPairs {
			if s == pair[0] && i+1 < len(segs) && segs[i+1] == pair[1] {
				return true
			}
		}
	}
	if base == ".env" || strings.HasPrefix(base, ".env.") || contains(secretNames, base) {
		return true
	}
	for _, suf := range secretSuffixes {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	for _, g := range extra {
		if m, _ := MatchGlob(fold(g), strings.Join(segs, "/")); m {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// MatchGlob matches an operator glob against a repository-relative path. A pattern with no slash
// matches any path component. A pattern ending in /** matches everything under that directory.
// Any other pattern with a slash matches the whole path. * and ? never cross a slash.
func MatchGlob(pattern, p string) (bool, error) {
	if dir, ok := strings.CutSuffix(pattern, "/**"); ok {
		if _, err := path.Match(dir, ""); err != nil {
			return false, err
		}
		segs := strings.Split(p, "/")
		for i := range segs[:len(segs)-1] {
			if m, _ := path.Match(dir, strings.Join(segs[:i+1], "/")); m {
				return true, nil
			}
		}
		return false, nil
	}
	if !strings.Contains(pattern, "/") {
		for _, s := range strings.Split(p, "/") {
			m, err := path.Match(pattern, s)
			if err != nil || m {
				return m, err
			}
		}
		_, err := path.Match(pattern, "")
		return false, err
	}
	return path.Match(pattern, p)
}
