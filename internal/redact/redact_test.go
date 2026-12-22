package redact

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Token-shaped samples are built at run time so that no complete token shape is stored in this
// file or in history.
func body(n int) string {
	const alphabet = "Aa1Bb2Cc3Dd4Ee5Ff6Gg7Hh8Ii9Jj0"
	return strings.Repeat(alphabet, n/len(alphabet)+1)[:n]
}

type sample struct {
	class string
	text  string // the whole sample
	value string // the part that must be gone after redaction
}

func samples() []sample {
	pem := "-----BEGIN " + "PRIVATE KEY-----\n" + body(64) + "\n" + body(40) + "\n-----END " + "PRIVATE KEY-----"
	creds := body(14)
	bearer := body(32)
	return []sample{
		{"private-key", "key:\n" + pem + "\nafter", pem},
		{"cloud-key-id", "id = AK" + "IA" + strings.ToUpper(body(16))[:16], "AK" + "IA" + strings.ToUpper(body(16))[:16]},
		{"vcs-token", "t=gh" + "p_" + body(36), "gh" + "p_" + body(36)},
		{"vcs-token", "t=github" + "_pat_" + body(40), "github" + "_pat_" + body(40)},
		{"chat-token", "t=xo" + "xb-" + body(24), "xo" + "xb-" + body(24)},
		{"api-key", "k=sk" + "-" + body(30), "sk" + "-" + body(30)},
		{"jwt", "j=ey" + "J" + body(12) + ".ey" + "J" + body(12) + "." + body(20), "ey" + "J" + body(12) + ".ey" + "J" + body(12) + "." + body(20)},
		{"url-credentials", "dsn=db://svc:" + creds + "@host.test:5432/x", creds},
		{"bearer", "Authorization: Bearer " + bearer, bearer},
	}
}

func TestFindEveryClass(t *testing.T) {
	for _, s := range samples() {
		t.Run(s.class, func(t *testing.T) {
			got := Find(s.text)
			if len(got) != 1 {
				t.Fatalf("want 1 region, got %d", len(got))
			}
			r := got[0]
			if r.Class != s.class {
				t.Fatalf("class %q, want %q", r.Class, s.class)
			}
			if s.text[r.Start:r.End] != s.value {
				t.Fatalf("region covers the wrong bytes")
			}
		})
	}
}

// Near misses: shapes that look like a token and are not. Each must stay silent.
func TestFindStaysSilentOnGoodInput(t *testing.T) {
	good := []string{
		"",
		"plain prose with no secret at all",
		"risk-" + body(30),                      // contains sk- without a word boundary
		"gh" + "p_" + body(10),                  // too short
		"AK" + "IA" + "lowercase0123456789",     // wrong alphabet
		"AK" + "IA" + strings.ToUpper(body(10)), // too short
		"-----BEGIN " + "PUBLIC KEY-----\n" + body(40) + "\n-----END " + "PUBLIC KEY-----",
		"ey" + "J" + body(12) + "." + body(12), // two segments
		"https://host.test:8443/path",
		"ssh://git" + "@host.test/repo",
		"Bearer authentication is described here",
		"{REDACTED-vcs-token} {REDACTED-private-key}",
	}
	for _, g := range good {
		if r := Find(g); len(r) != 0 {
			t.Errorf("false positive on %q: %v", g, r)
		}
	}
}

func TestStringReplacesWithClassMarker(t *testing.T) {
	for _, s := range samples() {
		t.Run(s.class, func(t *testing.T) {
			out, n := new(Scrubber).String(s.text)
			if n != 1 {
				t.Fatalf("count %d, want 1", n)
			}
			if strings.Contains(out, s.value) {
				t.Fatalf("value survived: %q", out)
			}
			if !strings.Contains(out, "{REDACTED-"+s.class+"}") {
				t.Fatalf("no marker for class: %q", out)
			}
			if strings.Count(out, "\n") != strings.Count(s.text, "\n") {
				t.Fatalf("line count changed: line numbers of a served window would drift")
			}
			// A fresh Scrubber cannot tell a marker in a URL password from a password, so it replaces
			// it once more, with fallback; after that the text is a fixed point.
			again, _ := new(Scrubber).String(out)
			if twice, _ := new(Scrubber).String(again); twice != again {
				t.Fatalf("not idempotent: %q", twice)
			}
		})
	}
}

func TestStringLeavesGoodInputUntouched(t *testing.T) {
	in := "func Export(id int) {\n\treturn db.Get(id)\n}\n"
	out, n := new(Scrubber).String(in)
	if out != in || n != 0 {
		t.Fatalf("changed good input: %q %d", out, n)
	}
}

func TestStringCountsEachRegion(t *testing.T) {
	a, b := "gh"+"p_"+body(36), "sk"+"-"+body(30)
	out, n := new(Scrubber).String(a + " and " + b)
	if n != 2 || out != "{REDACTED-vcs-token} and {REDACTED-api-key}" {
		t.Fatalf("got %q %d", out, n)
	}
}

// A value seen in one field is removed from every other field, even where its surroundings no
// longer give it a recognisable shape.
func TestKnownValueIsRemovedWhereShapeIsLost(t *testing.T) {
	v := "sk" + "-" + body(30)
	glued := "x_" + v // no word boundary before sk-: the shape alone misses this
	if len(Find(glued)) != 0 {
		t.Fatal("test premise: glued form must not match by shape")
	}
	sc := new(Scrubber)
	sc.Learn("key " + v)
	out, n := sc.String(glued)
	if strings.Contains(out, v) || n != 1 {
		t.Fatalf("known value survived: %q %d", out, n)
	}
	if !sc.Leaks(glued) || sc.Leaks(out) {
		t.Fatal("Leaks must flag the glued form and pass the cleaned one")
	}
	if _, n := new(Scrubber).String(glued); n != 0 {
		t.Fatal("a fresh scrubber must not know the value")
	}
}

func TestJSONRedactsValuesKeysAndDecodedEscapes(t *testing.T) {
	tok := "gh" + "p_" + body(36)
	other := "sk" + "-" + body(30)
	keyTok := "sk" + "-" + body(31)
	// The first byte of each escaped secret is written as a JSON escape (u0067 is g, u0073 is s),
	// so neither secret exists in the raw bytes: it appears only once the document is decoded.
	in := `{"title":"\u0067` + tok[1:] + `","n":12345678901234567890,"deep":[{"` + other + `":["x ` + other + `"]},` +
		`{"\u0073` + keyTok[1:] + `":"v"}],"ok":"fine"}`
	for _, v := range []string{tok, keyTok} {
		if strings.Contains(in, v) {
			t.Fatal("test premise: the full secret must not be present in the raw input")
		}
	}
	sc := new(Scrubber)
	out, n, err := sc.JSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("count %d, want 4", n)
	}
	for _, v := range []string{tok, other, keyTok, tok[1:], keyTok[1:]} {
		if strings.Contains(string(out), v) {
			t.Fatalf("value survived in %s", out)
		}
	}
	for _, m := range []string{`"title":"{REDACTED-vcs-token}"`, `"{REDACTED-api-key}":"v"`} {
		if !strings.Contains(string(out), m) {
			t.Fatalf("marker %s missing in %s", m, out)
		}
	}
	if !strings.Contains(string(out), "12345678901234567890") || !strings.Contains(string(out), `"ok":"fine"`) {
		t.Fatalf("good content changed: %s", out)
	}
	if _, n, _ := sc.JSON(out); n != 0 {
		t.Fatal("second pass found something: not idempotent")
	}
}

func TestJSONLearnsAcrossFieldsBeforeCleaning(t *testing.T) {
	v := "sk" + "-" + body(30)
	// The first field hides the shape (no word boundary), the second shows it.
	in := `{"a":"x_` + v + `","b":"key ` + v + `"}`
	out, n, err := new(Scrubber).JSON([]byte(in))
	if err != nil || strings.Contains(string(out), v) || n != 2 {
		t.Fatalf("%s %d %v", out, n, err)
	}
}

func TestJSONErrorsNeverEchoInput(t *testing.T) {
	tok := "gh" + "p_" + body(36)
	for name, in := range map[string]string{
		"syntax":   `{"a":"` + tok + `" bad`,
		"trailing": `{"a":1} ` + tok,
		"collide":  `{"` + "sk" + "-" + body(30) + `":1,"` + "sk" + "-" + body(31) + `":2}`,
	} {
		_, _, err := new(Scrubber).JSON([]byte(in))
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		if strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), body(30)) {
			t.Errorf("%s: error echoes input: %v", name, err)
		}
	}
}

func TestAnchorOverlaps(t *testing.T) {
	tok := "gh" + "p_" + body(36)
	span := "x = 1\ntoken = " + tok + "\nnext = 2\n"
	cases := []struct {
		name, anchor string
		want         bool
	}{
		{"whole secret", tok, true},
		{"inside secret", tok[5:20], true},
		{"covers start of secret", "token = " + tok[:6], true},
		{"covers end of secret", tok[len(tok)-6:] + "\nnext", true},
		{"ends where secret starts", "token = ", false},
		{"starts where secret ends", "\nnext = 2", false},
		{"unrelated", "x = 1", false},
		{"absent from span", "no such text", false},
	}
	for _, c := range cases {
		if got := new(Scrubber).AnchorOverlaps(span, c.anchor); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	// "= " occurs three times; none touches the secret, whose region starts after "token = ".
	if new(Scrubber).AnchorOverlaps(span, "= ") {
		t.Error("anchor occurring only next to the secret must not overlap")
	}
	// One occurrence clean, one overlapping: rejected, because that occurrence could be the one cited.
	span2 := "key_" + tok[:4] + "\n" + tok
	if !new(Scrubber).AnchorOverlaps(span2, tok[:4]) {
		t.Error("any overlapping occurrence must reject")
	}
}

// Random mixes of good text and samples: output never leaks, is idempotent and keeps line count.
func TestStringProperties(t *testing.T) {
	pieces := []string{"a", " ", "\n", "\t", "_", "-", "é", "{REDACTED-api-key}", "x = 1;", "ghp_", "sk-", "Bearer ", "://", "@", "eyJ"}
	for _, s := range samples() {
		pieces = append(pieces, s.text)
	}
	seed := uint32(1)
	next := func(n int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % n }
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		for j := next(12); j >= 0; j-- {
			b.WriteString(pieces[next(len(pieces))])
		}
		in := b.String()
		sc := new(Scrubber)
		out, _, marks := sc.redact(in)
		if strings.Count(out, "\n") != strings.Count(in, "\n") {
			t.Fatalf("line count changed for %q", in)
		}
		if !sc.clean(out, marks) {
			t.Fatalf("output still leaks for %q -> %q", in, out)
		}
		again, _ := new(Scrubber).String(out)
		if twice, _ := new(Scrubber).String(again); twice != again {
			t.Fatalf("not idempotent for %q", in)
		}
		rs := Find(in)
		for k := 1; k < len(rs); k++ {
			if rs[k-1].End > rs[k].Start {
				t.Fatalf("regions overlap for %q", in)
			}
		}
	}
}

// The first version of the marker held a colon. Next to "://" that colon read as a user and
// password separator, so the output of a redaction matched a shape again.
func TestMarkerCannotFormANewSecret(t *testing.T) {
	in := "eyJ://sk-t=gh" + "p_" + body(36) + "@"
	sc := new(Scrubber)
	out, _ := sc.String(in)
	if sc.Leaks(out) {
		t.Fatalf("output matches a shape: %q", out)
	}
}

// The route the JSON report takes: a redacted report must still be a valid report.
func TestJSONKeepsAReportValid(t *testing.T) {
	dir := filepath.Join("..", "..", "schemas")
	c := jsonschema.NewCompiler()
	files, _ := filepath.Glob(filepath.Join(dir, "*.schema.json"))
	var reportID string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		id := doc.(map[string]any)["$id"].(string)
		if err := c.AddResource(id, doc); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "report.schema.json" {
			reportID = id
		}
	}
	sch, err := c.Compile(reportID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "examples", "report.valid.json"))
	if err != nil {
		t.Fatal(err)
	}
	tok := "gh" + "p_" + body(36)
	// plant the secret in a title, a claim, a precondition, a reason and every path
	planted := raw
	for _, old := range []string{`"Export route accepts`, `"The export route reads`, `"authenticated user"`, `"The tenant filter`} {
		planted = bytes.Replace(planted, []byte(old), []byte(old[:1]+"see "+tok+" "+old[1:]), 1)
	}
	planted = bytes.ReplaceAll(planted, []byte(`"path": "api/export.py"`), []byte(`"path": "api/`+tok+`.py"`))
	want := bytes.Count(planted, []byte(tok))
	if want < 6 {
		t.Fatal("test premise: the secret is planted in many places")
	}
	out, n, err := new(Scrubber).JSON(planted)
	if err != nil || n != want {
		t.Fatalf("%v: %d redactions, want %d", err, n, want)
	}
	if bytes.Contains(out, []byte(tok[:12])) {
		t.Fatal("secret survived")
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Fatalf("redacted report no longer validates: %v", err)
	}
}

func TestShortValueIsRedactedByShapeButNotLearned(t *testing.T) {
	sc := new(Scrubber)
	out, n := sc.String("db://svc:abc" + "@host.test and the word abc stays")
	if n != 1 || out != "db://svc:{REDACTED-url-credentials}@host.test and the word abc stays" {
		t.Fatalf("%q %d", out, n)
	}
}

// Review finding: the overlap check must use the regions the served text was redacted with,
// learned values included.
func TestAnchorOverlapsLearnedValue(t *testing.T) {
	v := "sk" + "-" + body(30)
	span := "x_" + v + " tail" // glued: the shape alone misses it
	anchor := v[5:20]
	if new(Scrubber).AnchorOverlaps(span, anchor) {
		t.Fatal("test premise: a fresh scrubber does not know the value")
	}
	sc := new(Scrubber)
	sc.Learn("key " + v)
	if !sc.AnchorOverlaps(span, anchor) {
		t.Fatal("served text hides these bytes, so the anchor must be rejected")
	}
}

// Review finding: occurrences of a learned value can overlap each other.
func TestOverlappingOccurrencesOfALearnedValue(t *testing.T) {
	a := strings.Repeat("a", 20)
	v := "sk-" + a + "sk-" // a whole api-key shape that ends the way it starts
	sc := new(Scrubber)
	sc.Learn("key " + v)
	text := "x_sk-" + a + "sk-" + a + "sk-" // two overlapping copies of v, shape lost by the glue
	out, _ := sc.String(text)
	if strings.Contains(out, a) {
		t.Fatalf("suffix of the second occurrence survived: %q", out)
	}
}

// Review finding: the threshold is in characters, not bytes.
func TestMinLearnCountsCharacters(t *testing.T) {
	pw := "日本語日" // 4 characters, 12 bytes
	sc := new(Scrubber)
	out, n := sc.String("db://svc:" + pw + "@host.test and " + pw + " stays")
	if n != 1 || !strings.HasSuffix(out, " and "+pw+" stays") {
		t.Fatalf("%q %d", out, n)
	}
}

func TestRegionsIncludeLearnedRepeats(t *testing.T) {
	pw := "s3cr3tPassw0rd"
	doc := "u = \"postgres://svc:" + pw + "@db/app\"\nPW = \"" + pw + "\"\n"
	var s Scrubber
	if got := Find(doc); len(got) != 1 {
		t.Fatalf("by shape alone there is one region, got %v", got)
	}
	if got := s.Regions(doc); len(got) != 1 {
		t.Fatalf("before Learn, Regions is Find: %v", got)
	}
	s.Learn(doc)
	rs := s.Regions(doc)
	if len(rs) != 2 || doc[rs[1].Start:rs[1].End] != pw || rs[0].Start >= rs[1].Start {
		t.Fatalf("after Learn the repeat is a region too, sorted: %v", rs)
	}
	if got := s.Regions("nothing to see here"); len(got) != 0 {
		t.Errorf("silent on clean text: %v", got)
	}
}

// Replacing a region must not give a later pass something it cannot finish. A learned value that a
// marker holds, or whose start it holds, ends in one pass with one replacement per occurrence, none
// of which holds it. A marker in a URL password is input to the next pass, which cannot tell it
// from a password and replaces it once more; the pass after that changes nothing.
func TestStringTerminatesAndIsIdempotent(t *testing.T) {
	for _, pw := range []string{"REDACTED", "credentials", "REDACTED-url-credentials-abc123", "url-credentials"} {
		in := "dsn=postgres://admin:" + pw + "@db.test/x and again " + pw + " end"
		var s Scrubber
		done := make(chan [3]string, 1)
		go func() {
			once, _, marks := s.redact(in)
			if !s.clean(once, marks) {
				once = "LEAKS:" + once
			}
			twice, _ := s.String(once)
			thrice, _ := s.String(twice)
			done <- [3]string{once, twice, thrice}
		}()
		select {
		case got := <-done:
			if n := strings.Count(got[0], "{REDACTED-url-credentials}") + strings.Count(got[0], fallback); n != 2 || strings.Contains(got[0], pw) || strings.HasPrefix(got[0], "LEAKS:") {
				t.Errorf("password %q: want one clean replacement per occurrence: %q", pw, got[0])
			}
			if got[2] != got[1] {
				t.Errorf("password %q: not idempotent: %q", pw, got)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("password %q: String did not return", pw)
		}
	}
}

// A learned value masks itself and nothing else: an ordinary word that begins it stays readable,
// and an anchor quoting the word is not in a redacted region.
func TestAWordThatBeginsASecretIsNotMasked(t *testing.T) {
	var s Scrubber
	s.Learn("login=https://user:password2024x" + "@host.test/")
	text := "if password == input { login() }"
	if got, n := s.String(text); got != text || n != 0 {
		t.Errorf("the corpus word was masked: %q", got)
	}
	if s.AnchorOverlaps(text, "password") {
		t.Error("an anchor quoting the word overlaps a redacted region")
	}
}

// A string an operator supplies is held to a stricter rule: eight or more characters shared with a
// learned secret are masked, wherever they sit in the secret.
func TestOperator(t *testing.T) {
	tok := body(20)
	var s Scrubber
	s.Learn("dsn=db://svc:" + tok + "@host.test/x")
	for _, c := range []struct {
		name, in, want string
		shared         bool
	}{
		{"8 leading characters", tok[:8], "{REDACTED-url-credentials}", true},
		{"12 leading characters", "x " + tok[:12] + " y", "x {REDACTED-url-credentials} y", true},
		{"19 leading characters", tok[:19], "{REDACTED-url-credentials}", true},
		{"8 characters from the middle", tok[6:14], "{REDACTED-url-credentials}", true},
		{"7 characters", tok[:7], tok[:7], false},
		{"a wrong fifth character", tok[:4] + "Z" + tok[5:12], tok[:4] + "Z" + tok[5:12], false},
		{"plain text", "the export route", "the export route", false},
	} {
		if s.OverlapsSecret(c.in) != c.shared {
			t.Errorf("%s: OverlapsSecret is not %v", c.name, c.shared)
		}
		got, shared := s.Operator(c.in)
		if got != c.want || shared != c.shared {
			t.Errorf("%s: %q, %v; want %q, %v", c.name, got, shared, c.want, c.shared)
		}
	}
}

// A secret-shaped string is masked even when it is not in the snapshot: shapes always mask.
func TestOperatorMasksAShapeThatWasNeverLearned(t *testing.T) {
	var s Scrubber
	s.Learn("nothing secret here")
	tok := "gh" + "p_" + body(36)
	got, shared := s.Operator("look for " + tok + " please")
	if got != "look for {REDACTED-vcs-token} please" || shared {
		t.Errorf("%q, %v", got, shared)
	}
}

// A learned value that shares eight characters with a marker (or is one) must not garble a marker
// or nest it again: one pass over the original, one marker per occurrence, and a fixed point. A
// class marker that would hold the value gives way to fallback.
func TestOperatorNeverReadsAMarkerBackIn(t *testing.T) {
	for pw, want := range map[string]string{"REDACTED": fallback, "REDACTED-url-credentials-abc123": "{REDACTED-url-credentials}", "url-credentials": fallback, "credentials": fallback} {
		var s Scrubber
		s.Learn("dsn=postgres://admin:" + pw + "@db.test/x")
		in := "the dsn has the password " + pw + " in it"
		once, _ := s.Operator(in)
		twice, _ := s.Operator(once)
		if once != "the dsn has the password "+want+" in it" || twice != once || s.Leaks(once) {
			t.Errorf("password %q: once %q, twice %q", pw, once, twice)
		}
	}
}

// Raw input in which a learned value stands inside an encoded or mixed marker is not a marker: the
// value is masked. (A learned value that is the marker word itself, "REDACTED", shows it. Every
// class marker holds that word, so the mask is fallback.)
func TestEncodedMarkerShapeIsNotAMarker(t *testing.T) {
	const masked = fallback
	for _, in := range []string{"%7BREDACTED-jwt%7D", "%7BREDACTED-jwt}", "{REDACTED-jwt%7D"} {
		var s Scrubber
		s.Learn("x://u:REDACTED" + "@" + "h/")
		if out, _ := s.String(in); !strings.Contains(out, masked) {
			t.Errorf("String(%q) = %q", in, out)
		}
		out, _, err := s.JSON([]byte(`{"a":"` + in + `"}`))
		if err != nil || !strings.Contains(string(out), masked) {
			t.Errorf("JSON(%q) = %q, %v", in, out, err)
		}
	}
}

// Issue 14. Text in the shape of a marker is input like any other. A learned value inside it is a
// leak in every path, whether it names a class this package never writes or one it does, and so is
// a password that is itself in that shape.
func TestMarkerShapedLearnedValue(t *testing.T) {
	for _, v := range []string{"REDACTED-abcdefgh", "REDACTED-jwt"} {
		tail := v[len("REDACTED-"):]
		in := "the claim holds {" + v + "} here"
		doc := []byte(`{"claim":"` + in + `"}`)
		s := new(Scrubber)
		s.Learn("dsn=db://svc:" + v + "@host.test/x")
		if rs := s.Regions(in); len(rs) != 1 || in[rs[0].Start:rs[0].End] != v || !s.Leaks(in) || !s.KnownLeaks(in) || !s.JSONLeaks(doc) {
			t.Errorf("%s: not a leak: %v", v, rs)
		}
		if out, n := s.String(in); n != 1 || strings.Contains(out, tail) {
			t.Errorf("%s: String %q %d", v, out, n)
		}
		if out, n, err := s.JSON(doc); err != nil || n != 1 || strings.Contains(string(out), tail) {
			t.Errorf("%s: JSON %s %d %v", v, out, n, err)
		}
		pw := "{" + v + "}"
		if out, n := new(Scrubber).String("dsn=db://svc:" + pw + "@host.test/x and " + pw + " again"); n != 2 || strings.Contains(out, tail) {
			t.Errorf("%s: a password in the shape of a marker: %q %d", v, out, n)
		}
	}
}

// The operator path shares the marker rule: a run of the learned value inside a brace-wrapped span
// is still masked.
func TestMarkerShapedLearnedRunInAnOperatorString(t *testing.T) {
	const v = "REDACTED-abcdefgh"
	s := new(Scrubber)
	s.Learn("dsn=db://svc:" + v + "@host.test/x")
	in := "look for {" + v[:12] + "} please" // 12 characters of the value, inside braces
	if !s.OverlapsSecret(in) {
		t.Fatal("OverlapsSecret must see the run")
	}
	out, shared := s.Operator(in)
	if !shared || out != "look for {REDACTED-url-credentials} please" {
		t.Fatalf("%q %v", out, shared)
	}
}

// Review of 12-10, finding 1: a marker written once makes no other text trusted. Raw text that holds
// a learned value is a leak to every check, in a class the scrubber has already written and in the
// very bytes it wrote before.
func TestAWrittenMarkerTrustsNoInput(t *testing.T) {
	jwt := "eyJ" + body(10) + ".eyJ" + body(6) + "." + body(8)
	for _, c := range []struct{ learned, prime, raw string }{
		{"REDACTED-jwt", "token " + jwt, "the claim holds {REDACTED-jwt} here"},
		{"credentials", "credentials", "{REDACTED-url-credentials}"},
	} {
		s := new(Scrubber)
		s.Learn("dsn=db://svc:" + c.learned + "@host.test/x")
		if out, _ := s.String(c.prime); strings.Contains(out, c.learned) {
			t.Errorf("%s: the marker it wrote holds the learned value: %q", c.learned, out)
		}
		doc := []byte(`{"claim":"` + c.raw + `"}`)
		if !s.Leaks(c.raw) || !s.KnownLeaks(c.raw) || !s.JSONLeaks(doc) {
			t.Errorf("%s: a check trusted raw text: %v %v %v", c.learned, s.Leaks(c.raw), s.KnownLeaks(c.raw), s.JSONLeaks(doc))
		}
		if rs := s.Regions(c.raw); len(rs) != 1 {
			t.Errorf("%s: Regions %v", c.learned, rs)
		}
		if out, n := s.String(c.raw); n != 1 || strings.Contains(out, c.learned) {
			t.Errorf("%s: String %q %d", c.learned, out, n)
		}
		if out, n, err := s.JSON(doc); err != nil || n != 1 || strings.Contains(string(out), c.learned) {
			t.Errorf("%s: JSON %s %d %v", c.learned, out, n, err)
		}
	}
}

// Review of 12-10, finding 2: a learned value that a marker holds (the whole marker, with or without
// its braces, or the marker word) is redacted all the same: no replacement holds it, so each counted
// replacement changes the text.
func TestNoReplacementHoldsALearnedValue(t *testing.T) {
	for _, v := range []string{"{REDACTED-url-credentials}", "REDACTED-url-credentials", "REDACTED", "credentials"} {
		in := "dsn=db://svc:" + v + "@host.test/x and " + v + " again"
		doc := []byte(`{"claim":"` + in + `"}`)
		s := new(Scrubber)
		s.Learn(in)
		if rs := s.Regions(in); len(rs) != 2 || !s.Leaks(in) || !s.KnownLeaks(in) || !s.JSONLeaks(doc) {
			t.Errorf("%q: the input is not a leak: %v", v, rs)
		}
		if out, n := s.String(in); n != 2 || strings.Contains(out, v) || s.KnownLeaks(out) {
			t.Errorf("%q: String %q %d", v, out, n)
		}
		if out, n, err := s.JSON(doc); err != nil || n != 2 || strings.Contains(string(out), v) || s.KnownLeaks(string(out)) {
			t.Errorf("%q: JSON %s %d %v", v, out, n, err)
		}
	}
}

// The check of JSON is bound to the strings it redacted and the markers it wrote in them. A shape
// may stand on such a marker (a URL password), nowhere else, and no learned value may stand at all:
// output that builds one around a marker is refused, never written.
func TestJSONRefusesASecretItsOutputBuilds(t *testing.T) {
	jwt := "eyJ" + body(10) + ".eyJ" + body(6) + "." + body(8)
	for _, doc := range []string{
		`{"a":"db://u:a{REDACTED-jwt}.@h","b":"a` + jwt + `."}`,                              // a learned value
		`{"a":"Bearer c/defghijklmnopqrstuvwxyz","b":"x://u:abc/defghijklmnopqrstuvwxyz@h"}`, // a URL shape
	} {
		if out, _, err := new(Scrubber).JSON([]byte(doc)); err == nil {
			t.Errorf("written: %s", out)
		}
	}
}
