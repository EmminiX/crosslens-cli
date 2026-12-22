package main

import (
	"strings"
	"testing"
)

func TestAdditionalProviderCredentials(t *testing.T) {
	s, err := newScanner(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, text string }{
		{"npm", "_authToken=" + "npm_" + strings.Repeat("N4", 18)},
		{"telegram", strings.Repeat("8", 9) + ":AA" + strings.Repeat("Z8", 16) + "Z"},
		{"hf", "hf_" + strings.Repeat("H5", 18)},
		{"tavily", "tvly-" + strings.Repeat("V9", 18)},
		{"stripe test", "sk_test_" + strings.Repeat("R1", 12)},
		{"google oauth client secret", "GOCSPX-" + strings.Repeat("G4", 14)},
		{"slack app token", "xapp-" + "1-ABCDEFGHIJKLMNOP-1234567890-" + strings.Repeat("X8", 16)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !hasClass(s.ScanText("fixture", tc.text, scanOpts{}), "credential") {
				t.Fatal("credential was missed by the public lint")
			}
		})
	}
}
