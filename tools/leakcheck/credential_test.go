package main

import (
	"strings"
	"testing"
)

func TestCredentialPatternsCaught(t *testing.T) {
	s := testScanner(t, term+"\n")
	cases := []struct {
		name, text string
	}{
		{"sk-prefix", "token: sk-" + strings.Repeat("a", 34)},
		{"ghp-prefix", "token: ghp_" + strings.Repeat("b", 20)},
		{"akia-prefix", "token: AKIA" + strings.Repeat("C", 16)},
		{"xox-prefix", "token: xoxb-" + strings.Repeat("1", 1) + "-" + strings.Repeat("d", 20)},
		{"glpat-prefix", "token: glpat-" + strings.Repeat("e", 20)},
		{"key-assign", "API_KEY = " + `"` + "F" + strings.Repeat("f", 19) + `"`},
		{"token-assign", "AUTH_TOKEN = " + `"` + "G" + strings.Repeat("g", 19) + `"`},
		{"secret-assign", "DB_SECRET = " + `"` + "H" + strings.Repeat("h", 19) + `"`},
	}
	for _, c := range cases {
		hits := s.ScanText("f.md", c.text, scanOpts{})
		if len(hits) == 0 || hits[0].Class != "credential" {
			t.Errorf("%s not caught: %v", c.name, hits)
		}
	}
}

func TestCredentialPatternsNotFlaggedOnShortStrings(t *testing.T) {
	s := testScanner(t, term+"\n")
	clean := []string{
		"sk-ant-FAKE-key-for-tests-0000000000", // 33 chars after sk-, below the 34 threshold
		"sk-learn-compatibility-guide",         // too short
		"API_KEY = \"short\"",                  // value too short
		"AUTH_TOKEN = 'not-long-enough'",       // value too short
		"ghp_short",                            // too short
	}
	for _, c := range clean {
		hits := s.ScanText("f.md", c, scanOpts{})
		if hasClass(hits, "credential") {
			t.Errorf("clean string %q flagged as credential: %v", c, hits)
		}
	}
}

func TestCredentialAssignIgnoresNamesWithoutAssignment(t *testing.T) {
	s := testScanner(t, term+"\n")
	clean := []string{
		"the ANTHROPIC_API_KEY env var is set",                        // prose, no assignment
		`func (openai) KeyEnv() string { return "OPENAI_API_KEY" }`,   // Go code, function return
		"const fakeKey = " + `"sk-ant-FAKE-key-for-tests-0000000000"`, // assignment but camelCase
	}
	for _, c := range clean {
		hits := s.ScanText("f.md", c, scanOpts{})
		if hasClass(hits, "credential") {
			t.Errorf("clean string %q flagged: %v", c, hits)
		}
	}
}

// Every generic shape has a bad line that must hit and a look-alike that must stay silent.
// Fixtures are assembled from pieces so this source never matches the patterns it tests.
func TestCredentialShapes(t *testing.T) {
	s := testScanner(t, term+"\n")
	r := strings.Repeat
	cases := []struct {
		name, bad, good string
	}{
		{"gho", "t: gho_" + r("a", 36), "t: gho_short"},
		{"github-pat", "t: github" + "_pat_" + r("b", 30), "t: github" + "_pat_short"},
		{"google", "t: AI" + "za" + r("c", 35), "t: AI" + "za-too-short"},
		{"stripe", "t: sk" + "_live_" + r("d", 24), "t: sk" + "_live_short"},
		{"anthropic", "t: sk-ant-api03-" + r("e", 40), "t: sk-ant-api03-short"},
		{"pem", "-----BEGIN EC PRIV" + "ATE KEY-----", "-----BEGIN PUBLIC KEY-----"},
		{"jwt", "t: ey" + "J" + r("f", 12) + ".ey" + "J" + r("g", 12) + "." + r("h", 12), "t: eyJhbGciOi.payload"},
		{"lower-assign", `api_key = "Zz9` + r("z", 29) + `"`, `api_key = "` + r("z", 40) + `"`},
		{"assign-mid-upper", `api_key = "` + r("a", 16) + "Q" + r("a", 15) + `"`, `api_key = "` + r("a", 15) + "Q" + r("a", 15) + `"`},
		{"assign-trailing-digit", `secret: "` + r("a", 31) + `7"`, `secret: "` + r("a", 30) + `7"`},
		{"assign-trailing-upper", `token = "` + r("a", 31) + `Q"`, `token = "` + r("a", 32) + `"`},
		{"yaml-assign", `token: "Zz9` + r("z", 29) + `"`, "the token: a word, not a value"},
	}
	for _, c := range cases {
		if !hasClass(s.ScanText("f.md", c.bad, scanOpts{}), "credential") {
			t.Errorf("%s: bad fixture not flagged", c.name)
		}
		if hasClass(s.ScanText("f.md", c.good, scanOpts{}), "credential") {
			t.Errorf("%s: good fixture flagged", c.name)
		}
	}
}
