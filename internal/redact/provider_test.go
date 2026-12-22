package redact

import (
	"strings"
	"testing"
)

func TestAdditionalCredentialShapes(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"stripe", "rk_live_" + strings.Repeat("R1", 12)},
		{"stripe webhook", "whsec_" + strings.Repeat("W2", 12)},
		{"google", "AIza" + strings.Repeat("G", 35)},
		{"gitlab", "glpat-" + strings.Repeat("L3", 12)},
		{"npm", "npm_" + strings.Repeat("N4", 18)},
		{"hugging face", "hf_" + strings.Repeat("H5", 18)},
		{"sendgrid", "SG." + strings.Repeat("S6", 11) + "." + strings.Repeat("G6", 22)},
		{"slack webhook", "https://" + "hooks.slack.com/services/" + "T" + strings.Repeat("T7", 4) + "/B" + strings.Repeat("B7", 4) + "/" + strings.Repeat("H7", 12)},
		{"telegram", strings.Repeat("8", 9) + ":AA" + strings.Repeat("Z8", 16) + "Z"},
		{"azure account key", "AccountKey=" + strings.Repeat("A9", 43) + "=="},
		{"pgp", "-----BEGIN " + "PGP PRIVATE KEY BLOCK-----\n" + strings.Repeat("X9", 12) + "\n-----END " + "PGP PRIVATE KEY BLOCK-----"},
		{"aws secret", "aws_secret_access_key = \"" + strings.Repeat("X9", 20) + "\""},
		{"basic auth", "Authorization: Basic " + strings.Repeat("A0", 9) + "=="},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var scrub Scrubber
			out, count := scrub.String(tc.text)
			if count != 1 || scrub.KnownLeaks(out) || strings.Count(out, "\n") != strings.Count(tc.text, "\n") {
				t.Fatal("credential was not removed with line numbers preserved")
			}
		})
	}
}
