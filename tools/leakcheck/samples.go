package main

import "strings"

// A sample is a generated violation. Text is assembled from pieces so this source never matches
// the patterns it tests.
type sample struct {
	class  string
	text   string
	strict bool
}

func genericSamples() []sample {
	return []sample{
		{"abs-path", "open /Us" + "ers/x/notes", false},
		{"abs-path", "mount /mn" + "t/data/x", false},
		{"abs-path", "read C:\\Us" + "ers\\x", false},
		{"home-path", "see ~" + "/notes", false},
		{"parent-path", "read ." + "./secret", false},
		{"email", "mail who" + "@" + "corp.io", false},
		{"transcript-path", "in .cla" + "ude/projects/x", false},
		{"transcript-path", "file roll" + "out-2026-01-01", false},
		{"em-dash", "a " + string(rune(0x2014)) + " b", false},
		{"en-dash", "a " + string(rune(0x2013)) + " b", false},
		{"model-vendor", "ran on Cla" + "ude", true},
		{"issue-number", "ticket AB" + "C-123", true},
		{"issue-number", "see #" + "42", true},
		{"branch-name", "branch fea" + "ture/login", true},
		{"hex-id", "commit a1b2" + "c3d4e5", true},
		{"wave-label", "during Wa" + "ve 3", true},
		{"percentage", "found in 4" + "2% of runs", true},
		{"year-month", "in Oct" + "ober 2026", true},
		// One sample per pattern line: the lines above did not cover these three.
		{"abs-path", "see /va" + "r/folders/x", false},
		{"transcript-path", "in sess" + "ions/0123abcd-4567", false},
		{"year-month", "dated 2026" + "-10", true},
		{"credential", "key: sk-" + strings.Repeat("x", 34), false},
		{"credential", "key: ghp_" + strings.Repeat("y", 20), false},
		{"credential", "key: AKIA" + strings.Repeat("Z", 16), false},
		{"credential", "key: xoxb-" + strings.Repeat("1", 1) + "-" + strings.Repeat("w", 20), false},
		{"credential", "key: glpat-" + strings.Repeat("v", 20), false},
		{"credential", "API_KEY = " + "\"" + "U" + strings.Repeat("u", 19) + "\"", false},
		{"credential", "key: gho_" + strings.Repeat("a", 36), false},
		{"credential", "key: github" + "_pat_" + strings.Repeat("b", 30), false},
		{"credential", "key: AI" + "za" + strings.Repeat("c", 35), false},
		{"credential", "key: sk" + "_live_" + strings.Repeat("d", 24), false},
		{"credential", "key: sk-ant-api03-" + strings.Repeat("e", 40), false},
		{"credential", "-----BEGIN RSA PRIV" + "ATE KEY-----", false},
		{"credential", "jwt: ey" + "J" + strings.Repeat("f", 12) + ".ey" + "J" + strings.Repeat("g", 12) + "." + strings.Repeat("h", 12), false},
		{"credential", "api_key = " + "\"" + "Zz9" + strings.Repeat("z", 29) + "\"", false},
		{"credential", "api_key = " + "\"" + strings.Repeat("a", 16) + "Q" + strings.Repeat("a", 15) + "\"", false},
		{"credential", "secret: " + "\"" + strings.Repeat("a", 31) + "7" + "\"", false},
	}
}

// cleanSamples look like violations and are not.
func cleanSamples() []string {
	return []string{
		"The home directory holds notes; use a relative path like docs/home.md.",
		"Call a/b/../c only through the confined reader.",
		"Contact the maintainer through the issue tracker.",
		"A dash - between words, and a hyphen-ated word.",
		"digest defaced decade and the number 1234",
		"No percent sign here, only the word percent.",
		"The tilde ~ alone, and a tilde~name join.",
		"Set the API token in your settings; a token is a secret, and a secret key stays private.",
		"A public key block starts with -----BEGIN PUBLIC KEY-----.",
		"api_key = \"short\" and token: \"lowercase-only-words-no-digits-here-at-all\"",
		"A header looks like eyJhbGciOi, with no dots and no payload.",
	}
}
