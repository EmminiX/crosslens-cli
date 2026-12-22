package render

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var wwwHost = regexp.MustCompile(`(?i)(www)\.`)

// inert writes r to b if it is a plain character, and otherwise writes what stands in for it: a
// space for a line break, visible \u{...} text for a control, format or line-separator character.
// It reports whether r was handled.
func inert(b *strings.Builder, r rune) bool {
	switch {
	case r == '\n' || r == '\r' || r == '\t':
		b.WriteByte(' ')
	case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029':
		fmt.Fprintf(b, "\\u{%04x}", r)
	default:
		return false
	}
	return true
}

// Escape makes untrusted text inert in Markdown. HTML and link characters become entities or
// backslash escapes, control, format and line-separator characters become visible text, and a line
// break becomes a space, so text cannot start a block of its own. Redact before you escape: an
// escape can break a token into pieces that no longer match a secret shape.
func Escape(s string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		switch {
		case inert(&b, r):
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case strings.ContainsRune("\\`*_[]()#|!~", r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	// An extended-autolink renderer links "scheme://", a bare "www." host and an address with an @.
	out := strings.ReplaceAll(b.String(), "://", "&#58;//")
	out = wwwHost.ReplaceAllString(out, "${1}&#46;")
	return strings.ReplaceAll(out, "@", "&#64;")
}

// Code makes untrusted text a code span: control characters are shown as text, and the fence is
// longer than any run of backticks inside, so the text cannot close it. Nothing inside a code span
// is interpreted, so a pattern or a path reads as it is.
func Code(s string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		if !inert(&b, r) {
			b.WriteRune(r)
		}
	}
	c := b.String()
	fence := "`"
	for strings.Contains(c, fence) {
		fence += "`"
	}
	pad := ""
	if strings.HasPrefix(c, "`") || strings.HasSuffix(c, "`") {
		pad = " "
	}
	return fence + pad + c + pad + fence
}
