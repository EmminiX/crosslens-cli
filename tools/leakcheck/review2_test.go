package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// Review round 2 regression tests. Every term is the made-up one from scan_test.go.

// stagedPolicy stages one clean file and an allowlist whose attribution section is body.
func stagedPolicy(t *testing.T, body string) {
	t.Helper()
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "ok.md"), "fine\n")
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\n**\n[attribution]\n"+body)
	gitIn(t, "add", ".")
}

func TestReview2_AttributionLocationsAreFixed(t *testing.T) {
	for _, bad := range []string{"docs/", "**", "*.md", "tools/**", "third_party/", "third_party/x.go", "src/third_party/m/LICENSE", "NOTICE"} {
		stagedPolicy(t, bad+"\n")
		for _, args := range [][]string{{"--tree"}, {"--allowlist", "release/allowlist.txt", "--tree"}} {
			rc, _, errs := do(args...)
			if rc != 2 || !strings.Contains(errs, "attribution") {
				t.Errorf("%q with %v: want exit 2 naming the section, got %d %q", bad, args, rc, errs)
			}
		}
	}
	good := "THIRD_PARTY.md\ngo.mod\ngo.sum\nthird_party/m/LICENSE\nthird_party/**/NOTICE*\nthird_party/**/COPYING\n"
	stagedPolicy(t, good)
	if rc, out, errs := do("--tree"); rc != 0 {
		t.Errorf("the permitted locations are accepted: rc %d %q %q", rc, out, errs)
	}
}

func TestOwnerLocationsAreExactPaths(t *testing.T) {
	for _, bad := range []string{"*.md", "docs/", "." + "./LICENSE"} {
		stagedPolicy(t, "")
		writeFile(t, "release/allowlist.txt", "[tree]\n**\n[owner]\n"+bad+"\n")
		gitIn(t, "add", "release/allowlist.txt")
		if rc, _, errs := do("--tree"); rc != 2 || !strings.Contains(errs, "owner") {
			t.Errorf("%q: want owner-location error, got %d %q", bad, rc, errs)
		}
	}
}

// A row is a table row whose first cell is the path; the path named in prose is not a row.
func TestReview2_ProvenanceRowMustBeATableRow(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\n**\n[attribution]\ngo.mod\n")
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n// by dev"+"@"+"corp.io\n")
	for name, third := range map[string]string{
		"prose":       "go.mod is mentioned here and holds module paths\n",
		"other cell":  "| Name | Holds |\n| something | go.mod |\n",
		"longer path": "| go.mod.bak | a backup |\n",
	} {
		writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), third)
		gitIn(t, "add", ".")
		if rc, out, _ := do("--tree"); rc != 1 || !strings.Contains(out, "go.mod:0: attribution-row-missing") {
			t.Errorf("%s: want attribution-row-missing, got rc %d %q", name, rc, out)
		}
	}
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| Path | Holds |\n|---|---|\n| `go.mod` | module paths |\n")
	gitIn(t, "add", ".")
	if rc, out, _ := do("--tree"); rc != 0 {
		t.Errorf("a real row with a quoted path: rc %d %q", rc, out)
	}
}

// Good input is silent on both streams. Statistics are for --json.
func TestReview2_CleanInputIsSilent(t *testing.T) {
	stagedPolicy(t, "THIRD_PARTY.md\n")
	msg := filepath.Join(t.TempDir(), "msg")
	writeFile(t, msg, "fix: a clean message\n")
	dist := t.TempDir()
	writeFile(t, filepath.Join(dist, "README.md"), "fine\n")
	for _, args := range [][]string{
		{"--tree"}, {"--message", msg}, {"--archives", dist},
		{"--allowlist", "release/allowlist.txt", "--tree"},
	} {
		rc, out, errs := do(args...)
		if rc != 0 || out != "" || errs != "" {
			t.Errorf("%v: want rc 0 and no output, got %d stdout %q stderr %q", args, rc, out, errs)
		}
	}
	if rc, out, _ := do("--tree", "--json"); rc != 0 || !strings.Contains(out, `"scanned"`) {
		t.Errorf("--json carries the statistics: rc %d %q", rc, out)
	}
	// A violation is still reported in text mode.
	writeFile(t, msg, "see "+term+"\n")
	if rc, out, _ := do("--message", msg); rc != 1 || out == "" {
		t.Errorf("a planted violation must print and fail: rc %d %q", rc, out)
	}
}

func TestArchivesRefuseDistributionSymlinks(t *testing.T) {
	repo(t)
	dist := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	writeFile(t, target, "see "+term+" here\n")
	if err := os.Symlink(target, filepath.Join(dist, "release.tar.gz")); err != nil {
		t.Fatal(err)
	}
	rc, out, errs := do("--archives", dist)
	if rc != 1 || !strings.Contains(out+errs, "symlink") {
		t.Fatalf("distribution symlink must be refused without reading its target: rc %d, %q %q", rc, out, errs)
	}
}

// wide encodes s as UTF-16 (width 2) or UTF-32 (width 4) with the given byte order and no byte order mark.
func wide(s string, width int, order binary.AppendByteOrder) []byte {
	var b []byte
	for _, r := range s {
		if width == 2 {
			for _, u := range utf16.Encode([]rune{r}) {
				b = order.AppendUint16(b, u)
			}
		} else {
			b = order.AppendUint32(b, uint32(r))
		}
	}
	return b
}

// elfWith is an executable-shaped item: an ELF magic, an invalid byte, then the given parts.
func elfWith(parts ...[]byte) []byte {
	return bytes.Join(append([][]byte{{0x7f, 'E', 'L', 'F', 0xff, 0x00}}, parts...), nil)
}

func TestReview2_B1(t *testing.T) {
	s := testScanner(t, term+"\nword:Zq\ncarpet\n")
	le, be := binary.AppendByteOrder(binary.LittleEndian), binary.AppendByteOrder(binary.BigEndian)
	// Tree scope: text with a NUL byte is not text. It is refused, whatever its encoding.
	for name, data := range map[string][]byte{
		"utf16le-short": wide("see carpet here", 2, le),
		"utf16be-alias": wide("the Zq token", 2, be),
		"utf32le-short": wide("see carpet here", 4, le),
		"nul-between":   []byte("see car\x00pet\n"),
	} {
		if h := s.ScanItem("a.md", data, scanOpts{}); !hasClass(h, "undecodable") {
			t.Errorf("%s: text with a NUL byte must be refused: %v", name, h)
		}
	}
	// Archive scope: the UTF-16 runs of a binary are scanned in both byte orders and both alignments.
	// Four zero bytes end the string before, so an alias is a whole token at either alignment.
	other := []byte("This program cannot be run in DOS mode.")
	for _, text := range []string{term, "carpet", "Zq"} {
		for name, w := range map[string][]byte{"le": wide(text, 2, le), "be": wide(text, 2, be)} {
			for _, pad := range [][]byte{nil, {0x90}} {
				data := elfWith(other, []byte{0xff, 0x00}, pad, []byte{0, 0, 0, 0}, w)
				if h := s.ScanItem("crosslens", data, scanOpts{binary: true}); !hasDenylist(h) {
					t.Errorf("utf16%s of %q, pad %d, not caught: %v", name, text, len(pad), h)
				}
			}
		}
	}
	// The reviewer's shape: the wide term follows readable text with nothing between.
	if h := s.ScanItem("crosslens", elfWith([]byte{0xff, 0x00}, other, wide(term, 2, le)), scanOpts{binary: true}); !hasDenylist(h) {
		t.Errorf("a wide term after readable text not caught: %v", h)
	}
	// Controls: wide strings with no term are clean, and plain text is untouched.
	clean := elfWith(other, []byte{0xff, 0x00}, wide("kernel32.dll", 2, le))
	if h := s.ScanItem("crosslens", clean, scanOpts{binary: true}); len(h) != 0 {
		t.Errorf("clean wide strings flagged: %v", h)
	}
	if h := s.ScanItem("a.md", []byte("plain text\n"), scanOpts{}); len(h) != 0 {
		t.Errorf("plain text flagged: %v", h)
	}
	rep, err := runSelftest(testScanner(t, term+"\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range []string{"adv-tree-nul-text", "adv-archive-utf16"} {
		if !classCaught(rep, class) {
			t.Errorf("selftest does not exercise %s", class)
		}
	}
}

func zlibOf(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// payload is text that holds the term, repeated so a compressed form cannot hold it in clear.
func payload() []byte { return []byte(strings.Repeat("see "+term+" here. ", 40)) }

// B2: a compressed format the checker cannot read is refused, not passed as clean text.
func TestReview2_B2(t *testing.T) {
	repo(t)
	clean := reg("crosslens", "binary body")
	z := zlibOf(t, payload())
	if bytes.Contains(z, []byte(term)) {
		t.Fatal("the compressed payload must not hold the term in clear")
	}
	sfx := append([]byte("MZ\x90\x00\x03\x00"), zipOf(t, "inner", string(payload()))...)
	for name, c := range map[string]struct {
		file    string
		archive []byte
		want    string
	}{
		"zlib-entry":       {"x.tar", tarOf(t, clean, reg("crosslens.exe", string(z))), "unsupported-binary"},
		"lz4-magic":        {"x.tar", tarOf(t, clean, reg("crosslens.exe", "\x04\x22\x4d\x18\x64\x40\xa7\xff")), "unsupported-binary"},
		"compress-magic":   {"x.tar", tarOf(t, clean, reg("crosslens.exe", "\x1f\x9d\x90\xff")), "unsupported-binary"},
		"zip-with-prefix":  {"x.zip", append([]byte{0}, zipOf(t, "inner", string(payload()))...), "unsupported-binary"},
		"sfx-zip-in-exe":   {"x.tar", tarOf(t, clean, reg("crosslens.exe", string(sfx))), "denylist"},
		"binary-with-nul":  {"x.tar", tarOf(t, clean, reg("LICENSE", "text\x00text")), "unsupported-binary"},
		"zip-top-level-sf": {"crosslens.exe", sfx, "denylist"},
	} {
		rc, out := scanArchive(t, c.file, c.archive)
		if rc != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: want exit 1 with %s, got %d:\n%s", name, c.want, rc, out)
		}
		if strings.Contains(out, term) {
			t.Errorf("%s: output leaks the term:\n%s", name, out)
		}
	}
	// Controls: executables with readable strings, an executable carrying a clean zip, and text.
	cleanZip := append([]byte("MZ\x90\x00\x03\x00"), zipOf(t, "inner", "fine")...)
	for name, b := range map[string][]byte{
		"elf":      elfWith([]byte("usage: crosslens validate")),
		"macho":    append([]byte{0xcf, 0xfa, 0xed, 0xfe, 0xff, 0x00}, "usage: crosslens"...),
		"pe":       append([]byte("MZ\x90\xff\x00"), "usage: crosslens"...),
		"clean-sf": cleanZip,
		"text":     []byte("plain text\n"),
	} {
		if rc, out := scanArchive(t, "x.tar", tarOf(t, clean, reg("crosslens.exe", string(b)))); rc != 0 {
			t.Errorf("clean control %s: rc %d\n%s", name, rc, out)
		}
	}
	// The declared limit: a compressed stream at an offset inside an executable is not read.
	deep := elfWith([]byte("usage: crosslens"), []byte{0xff, 0x00}, gzipOf(t, payload()))
	if rc, out := scanArchive(t, "x.tar", tarOf(t, clean, reg("crosslens.exe", string(deep)))); rc != 0 {
		t.Errorf("the stated limit moved: a stream inside an executable is read now: rc %d\n%s", rc, out)
	}
}

// B3: the container's own bytes and its own file name are scanned, not only its entries.
func TestReview2_B3(t *testing.T) {
	repo(t)
	clean := reg("crosslens", "binary body")
	cleanTar := tarOf(t, clean)
	gz := func(h gzip.Header, b []byte) []byte {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		w.Header = h
		w.Write(b)
		w.Close()
		return buf.Bytes()
	}
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	extra := append([]byte{0x66, 0x66, byte(len(term)), 0}, term...)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "crosslens", Method: zip.Store, Extra: extra})
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("binary body"))
	zw.Close()
	for name, c := range map[string]struct {
		file    string
		archive []byte
	}{
		"gz-file-name":      {term + "-1.0.tar.gz", gzipOf(t, cleanTar)},
		"zip-file-name":     {term + ".zip", zipOf(t, "crosslens", "binary body")},
		"tar-file-name":     {term + ".tar", cleanTar},
		"gzip-header-name":  {"x.tar.gz", gz(gzip.Header{Name: term + ".tar"}, cleanTar)},
		"gzip-comment":      {"x.tar.gz", gz(gzip.Header{Comment: "made by " + term}, cleanTar)},
		"gzip-extra":        {"x.tar.gz", gz(gzip.Header{Extra: extra}, cleanTar)},
		"tar-trailing-data": {"x.tar", append(append([]byte{}, cleanTar...), "note "+term...)},
		"tar-second-tar":    {"x.tar", append(append([]byte{}, cleanTar...), tarOf(t, reg("notes.txt", term))...)},
		"zip-extra-field":   {"x.zip", zbuf.Bytes()},
	} {
		rc, out := scanArchive(t, c.file, c.archive)
		if rc != 1 || !strings.Contains(out, "denylist") {
			t.Errorf("%s: want exit 1 with denylist, got %d:\n%s", name, rc, out)
		}
		if strings.Contains(out, term) {
			t.Errorf("%s: output leaks the term:\n%s", name, out)
		}
	}
	// Controls: the same containers, clean. The container's own name is not an allowlist entry.
	for name, c := range map[string]struct {
		file    string
		archive []byte
	}{
		"gz":  {"release-1.0.tar.gz", gz(gzip.Header{Name: "release.tar"}, cleanTar)},
		"zip": {"release-1.0.zip", zipOf(t, "crosslens", "binary body")},
		"tar": {"release-1.0.tar", cleanTar},
	} {
		if rc, out := scanArchive(t, c.file, c.archive); rc != 0 {
			t.Errorf("clean %s: rc %d\n%s", name, rc, out)
		}
		dist := t.TempDir()
		writeFile(t, filepath.Join(dist, c.file), string(c.archive))
		writeFile(t, "release/allowlist.txt", "[archives]\ncrosslens\n")
		if rc, out, errs := do("--allowlist", "release/allowlist.txt", "--archives", dist); rc != 0 {
			t.Errorf("clean %s allowlist: rc %d\n%s%s", name, rc, out, errs)
		}
	}
}

// Round 2 regressions: no archive byte or data-bearing entry may bypass the
// scanner just because a format parser treats it as metadata.
func TestReview2_RawContainersAndAllEntryData(t *testing.T) {
	repo(t)
	cleanTar := tarOf(t, reg("crosslens", "clean"))
	gzipWithHeader := func(h gzip.Header, b []byte) []byte {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		w.Header = h
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	zipWith := func(h zip.FileHeader, body string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	deflateTail := zipWith(zip.FileHeader{Name: "crosslens", Method: zip.Deflate}, "clean")
	central := bytes.Index(deflateTail, []byte("PK\x01\x02"))
	deflateTail = append(deflateTail[:central], append([]byte(term), deflateTail[central:]...)...)
	central += len(term)
	binary.LittleEndian.PutUint32(deflateTail[central+20:central+24], binary.LittleEndian.Uint32(deflateTail[central+20:central+24])+uint32(len(term)))
	eocd := bytes.LastIndex(deflateTail, []byte("PK\x05\x06"))
	binary.LittleEndian.PutUint32(deflateTail[eocd+16:eocd+20], binary.LittleEndian.Uint32(deflateTail[eocd+16:eocd+20])+uint32(len(term)))
	pax := tarOf(t, tent{h: tar.Header{Name: "crosslens", Typeflag: tar.TypeReg, Format: tar.FormatPAX, PAXRecords: map[string]string{"comment": term}}, body: "clean"})
	global := append([]byte(nil), pax...)
	global[156] = tar.TypeXGlobalHeader
	for i := 148; i < 156; i++ {
		global[i] = ' '
	}
	sum := 0
	for _, c := range global[:512] {
		sum += int(c)
	}
	copy(global[148:156], []byte(fmt.Sprintf("%06o\x00 ", sum)))
	dirData := zipWith(zip.FileHeader{Name: "file", Method: zip.Store}, term)
	dirCentral := bytes.Index(dirData, []byte("PK\x01\x02"))
	copy(dirData[dirCentral+46:], "dir/")

	for name, c := range map[string]struct {
		file string
		data []byte
	}{
		// F1: parser-private tar entries and alignment.
		"pax":        {"x.tar", pax},
		"gnu-long":   {"x.tar", tarOf(t, tent{h: tar.Header{Name: strings.Repeat("x", 101) + term, Typeflag: tar.TypeReg, Format: tar.FormatGNU}, body: "clean"})},
		"gnu-global": {"x.tar", global},
		"padding":    {"x.tar", func() []byte { b := tarOf(t, reg("crosslens", "clean")); copy(b[517:], term); return b }()},
		// F2 and F3: directory data and bytes after a deflate stream's end.
		"zip-dir-data": {"x.zip", dirData},
		"deflate-tail": {"x.zip", deflateTail},
		// F4: a subsequent gzip member's header.
		"gzip-member-two": {"x.tar.gz", append(gzipWithHeader(gzip.Header{}, cleanTar), gzipWithHeader(gzip.Header{Name: term}, cleanTar)...)},
	} {
		rc, out := scanArchive(t, c.file, c.data)
		if rc != 1 || (!strings.Contains(out, "denylist") && !(name == "deflate-tail" && strings.Contains(out, "invalid-zip"))) {
			t.Errorf("%s: want denylist or invalid-zip, got %d: %s", name, rc, out)
		}
		if strings.Contains(out, term) {
			t.Errorf("%s: output leaks the term: %s", name, out)
		}
	}
}

func TestReview3_G1_GzipHeadersUseTheirOwnPolicy(t *testing.T) {
	repo(t)
	list := filepath.Join(t.TempDir(), "deny.txt")
	writeFile(t, list, "owner:"+term+"\n")
	t.Setenv("CROSSLENS_DENYLIST", list)
	clean := tarOf(t, reg("crosslens", "clean"))
	gz := func(h gzip.Header) []byte {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		w.Header = h
		if _, err := w.Write(clean); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	for name, c := range map[string]struct {
		head gzip.Header
		want string
	}{
		"owner-name":         {gzip.Header{Name: term}, "denylist"},
		"owner-comment":      {gzip.Header{Comment: term}, "denylist"},
		"home-comment":       {gzip.Header{Comment: "~" + "/vexdir/notes"}, "home-path"},
		"credential-comment": {gzip.Header{Comment: "gh" + "p_abcdefghijklmnopqrstuvwxyz0123456789"}, "credential"},
	} {
		rc, out := scanArchive(t, "x.tar.gz", gz(c.head))
		if rc != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: want %s, got %d: %s", name, c.want, rc, out)
		}
	}
}

func TestReview3_G2_ContainerGapsUseBinaryPolicy(t *testing.T) {
	repo(t)
	list := filepath.Join(t.TempDir(), "deny.txt")
	writeFile(t, list, "owner:"+term+"\n")
	t.Setenv("CROSSLENS_DENYLIST", list)
	for name, c := range map[string]struct {
		b    []byte
		want string
	}{
		"tar-owner-padding": {func() []byte { b := tarOf(t, reg("crosslens", "clean")); copy(b[517:], term); return b }(), "denylist"},
		"tar-home-padding":  {func() []byte { b := tarOf(t, reg("crosslens", "clean")); copy(b[517:], "~"+"/vexdir/notes"); return b }(), "home-path"},
	} {
		rc, out := scanArchive(t, "x.tar", c.b)
		if rc != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: want %s, got %d: %s", name, c.want, rc, out)
		}
	}
}

func TestReview3_G3_RefuseUnlistedDeflatedLocalEntry(t *testing.T) {
	repo(t)
	hidden := zipOf(t, "NOTICE.md", string(payload()))
	hidden = hidden[:bytes.Index(hidden, []byte("PK\x01\x02"))]
	clean := zipOf(t, "README.md", "clean")
	central := bytes.Index(clean, []byte("PK\x01\x02"))
	withGap := append(append(append([]byte{}, clean[:central]...), 0), clean[central:]...)
	eocd := bytes.LastIndex(withGap, []byte("PK\x05\x06"))
	binary.LittleEndian.PutUint32(withGap[eocd+16:], binary.LittleEndian.Uint32(withGap[eocd+16:])+1)
	for name, archive := range map[string][]byte{
		"unlisted-local": append(hidden, clean...),
		"uncovered-gap":  withGap,
	} {
		rc, out := scanArchive(t, "x.zip", archive)
		if rc != 1 || !strings.Contains(out, "invalid-zip") {
			t.Errorf("%s: want invalid-zip, got %d: %s", name, rc, out)
		}
	}
}

// N7: a deny list in the wrong shape is a configuration error (exit 3) that names a line number
// and nothing else, never an entry that quietly matches less.
func TestReview2_N7(t *testing.T) {
	repo(t)
	bom := "\ufeff"
	utf16bom := append([]byte{0xff, 0xfe}, wide(term+"\n", 2, binary.LittleEndian)...)
	for name, c := range map[string]struct {
		list string
		line string // the line number the message must name
	}{
		"utf16-with-bom":    {string(utf16bom), "line 1"},
		"utf16-no-bom":      {string(wide(term+"\n", 2, binary.LittleEndian)), "line 1"},
		"word-capital":      {term + "\nWord:Zq\n", "line 2"},
		"word-upper-space":  {term + "\nWORD: Zq\n", "line 2"},
		"word-space":        {term + "\nword: Zq\n", "line 2"},
		"trailing-comment":  {"# list\n" + term + " # the fish\n", "line 2"},
		"control-character": {term + "\n" + "carpet\x01\n", "line 2"},
		"invalid-utf8":      {term + "\n\n\xff\xfe\n", "line 3"},
	} {
		path := filepath.Join(t.TempDir(), "deny.txt")
		writeFile(t, path, c.list)
		t.Setenv("CROSSLENS_DENYLIST", path)
		rc, out, errs := do("--tree")
		if rc != 3 || !strings.Contains(errs, c.line) || out != "" {
			t.Errorf("%s: want exit 3 naming %q, got %d %q %q", name, c.line, rc, errs, out)
		}
		for _, leak := range []string{"Zq", "fish", "carpet", term} {
			if strings.Contains(errs, leak) {
				t.Errorf("%s: the message carries list content %q: %q", name, leak, errs)
			}
		}
	}
	// A leading byte order mark is stripped once, so the first line keeps its meaning.
	deny, err := parseDenylist([]byte(bom + "word:Zq\n" + term + "\n"))
	if err != nil || len(deny) != 2 || !deny[0].word {
		t.Errorf("a byte order mark before word: must still parse as an alias: %v %v", deny, err)
	}
	// Controls: CRLF, padding, blank lines, a tab and no final newline are fine.
	deny, err = parseDenylist([]byte("# c\r\n\r\n  " + term + "  \r\n\tword:Zq\r\ncarpet"))
	if err != nil || len(deny) != 3 {
		t.Errorf("a well-formed list was refused: %v %v", deny, err)
	}
}

// The self-test scans every entry's own text and requires a hit for each, not only the first.
func TestReview2_N7_EveryEntryMatchesItself(t *testing.T) {
	rep, err := runSelftest(testScanner(t, term+"\nword:Zq\ncarpet\nveld-ax\n"), false)
	if err != nil || !classCaught(rep, "denylist-every-entry") {
		t.Fatalf("the self-test must check every entry: %v %+v", err, rep.Classes)
	}
	// An entry that cannot match its own text, here one that was never folded, fails the self-test.
	s := testScanner(t, term+"\n")
	s.deny = append(s.deny, entry{line: 9, text: "NOT-FOLDED", squashed: "NOTFOLDED"})
	rep, err = runSelftest(s, false)
	if err != nil || classCaught(rep, "denylist-every-entry") || rep.ok() {
		t.Fatalf("an entry that never matches must fail the self-test: %v ok=%v", err, rep.ok())
	}
}

// N8: a plain entry of 5 to 7 letters or digits is also matched when it equals two or three whole
// adjacent tokens of the item. Entries of 4 or fewer are matched only as written.
func TestReview2_N8(t *testing.T) {
	s := testScanner(t, "carpet\nveld-ax\nzorb\nplumber\ntrout\n")
	caught := map[string]string{
		"space":        "my car pet is calm",
		"newline":      "the car\npet is calm",
		"blank-lines":  "car\n\n   pet",
		"hyphen":       "car-pet",
		"underscore":   "car_pet",
		"dot":          "car.pet",
		"slash":        "car/pet",
		"stars":        "car**pet",
		"nul":          "car\x00pet",
		"selector":     "car\ufe0fpet",
		"json-newline": `the car\npet is calm`,
		"percent":      "car%0apet",
		"upper":        "CAR PET",
		"own-sep":      "veld\nax",
		"three-tokens": "pl um ber",
		"five-letters": "tro ut",
		"two-of-four":  "carp et",
	}
	for name, text := range caught {
		if h := s.ScanText("f.md", text, scanOpts{}); !hasDenylist(h) {
			t.Errorf("%s: %q not caught: %v", name, text, h)
		}
	}
	// The stated limit, and what must stay clean.
	for name, text := range map[string]string{
		"whole-tokens-only":  "scar pets and a car petal",
		"glued-and-split":    "xcar\npety",
		"letter-by-letter":   "c a r p e t",
		"four-tokens":        "ca r p et",
		"four-letter-split":  "zo rb",
		"four-letter-hyphen": "zo-rb",
		"other-words":        "a car and a pet",
	} {
		if h := s.ScanText("f.md", text, scanOpts{}); len(h) != 0 {
			t.Errorf("%s: %q must not be a hit: %v", name, text, h)
		}
	}
	if h := s.ScanText("f.md", "zorb", scanOpts{}); !hasDenylist(h) {
		t.Errorf("a four-letter entry is matched as written: %v", h)
	}
	// The hit names the line of the first token and the entry, never the term.
	h := s.ScanText("f.md", "ok\nthe car\npet", scanOpts{})
	if len(h) != 1 || h[0].Line != 2 || h[0].Entry != 1 {
		t.Errorf("want one hit at line 2 for entry 1, got %+v", h)
	}
	// The notice says what applies to each group, as counts only.
	repo(t)
	list := filepath.Join(t.TempDir(), "short.txt")
	writeFile(t, list, "carpet\nveld-ax\nzorb\n"+term+"\n")
	t.Setenv("CROSSLENS_DENYLIST", list)
	_, _, errs := do("--tree")
	want := "leakcheck: 3 deny-list entries are shorter than 8 letters or digits: 2 of 5 to 7 are also matched as two or three whole adjacent words, 1 of 4 or fewer are matched only as written, with any separator of their own varied\n"
	if errs != want {
		t.Errorf("notice = %q, want %q", errs, want)
	}
}

// N10: redacted names are numbered within a run, so an id is not a fingerprint of the name, and an
// error that quotes the --allowlist argument is redacted like every other name.
func TestReview2_N10(t *testing.T) {
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "docs/"+term+".md"), "fine\n")
	writeFile(t, filepath.Join(dir, "src/"+term+"-b.txt"), "fine\n")
	writeFile(t, filepath.Join(dir, "ok.md"), "fine\n")
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nok.md\n")
	gitIn(t, "add", ".")
	_, out, _ := do("--tree")
	var ids []string
	for _, f := range strings.Fields(out) {
		if id, _, ok := strings.Cut(f, ":"); ok && strings.HasPrefix(id, "redacted-") {
			ids = append(ids, id)
		}
	}
	if strings.Join(ids, ",") != "redacted-1,redacted-2" {
		t.Errorf("want redacted-1 and redacted-2 in order, got %v:\n%s", ids, out)
	}
	// The same name has the same number within one run.
	_, out, _ = do("--allowlist", "release/allowlist.txt", "--tree")
	if strings.Count(out, "redacted-1") != 1 || strings.Count(out, "redacted-2") != 1 || strings.Contains(out, "plumber") {
		t.Errorf("allowlist output: %s", out)
	}
	rc, _, errs := do("--allowlist", "docs/"+term+"-missing.txt", "--tree")
	if rc != 2 || strings.Contains(errs, "plumber") || strings.Contains(errs, "trout") || !strings.Contains(errs, "redacted-1") {
		t.Errorf("a denied --allowlist argument must be redacted in the error: rc %d %q", rc, errs)
	}
}

// N12: one sample per pattern line, so removing a line turns the self-test red.
func TestReview2_N12_EverySamplePerPatternLine(t *testing.T) {
	s := testScanner(t, term+"\n")
	all := append(append([]pattern{}, s.generic...), s.strict...)
	if len(all) < 20 {
		t.Fatalf("patterns.txt yields only %d patterns", len(all))
	}
	for _, p := range all {
		found := false
		for _, sm := range genericSamples() {
			found = found || (sm.class == p.class && p.re.MatchString(sm.text))
		}
		if !found {
			t.Errorf("no sample exercises the %s pattern %s", p.class, p.re)
		}
	}
}

// N12: an attribution path is exempt from the email class and from no other class.
func TestReview2_N12_AttributionExemptsEmailOnly(t *testing.T) {
	s := testScanner(t, term+"\n")
	rep, err := runSelftest(s, false)
	if err != nil || !rep.AttributionOK {
		t.Fatalf("selftest: %v %+v", err, rep)
	}
	for _, sm := range genericSamples() {
		got := hasClass(s.ScanText("THIRD_PARTY.md", sm.text, scanOpts{attribution: true, strict: sm.strict}), sm.class)
		if got != (sm.class != "email") {
			t.Errorf("class %s on an attribution path: caught=%v", sm.class, got)
		}
	}
}

// N12: a four-letter entry is caught when a zero-width character sits inside it. The squashed
// view and the adjacent-token rule cannot help here, only stripping the format character can.
func TestReview2_N12_ShortTermZeroWidth(t *testing.T) {
	s := testScanner(t, "zorb\n")
	if h := s.ScanText("f.md", "see zo"+zw+"rb", scanOpts{}); !hasDenylist(h) {
		t.Errorf("zero-width inside a short term not caught: %v", h)
	}
	rep, err := runSelftest(testScanner(t, term+"\n"), false)
	if err != nil || !classCaught(rep, "adv-short-zero-width") {
		t.Errorf("selftest does not exercise adv-short-zero-width: %v", err)
	}
}

// gateRepo is a git repository holding a copy of the gate scripts and hooks and one trivial gate,
// zz.sh, with the given body. Its tools/leakcheck holds one stub source file and its go.mod is
// this repository's.
// absRoot is the repository root as an absolute path, fixed before any test changes directory.
var absRoot = func() string { p, _ := filepath.Abs(repoRoot); return p }()

func gateRepo(t *testing.T, gateBody string) string {
	t.Helper()
	scrubGitEnv()
	dir := t.TempDir()
	for _, d := range []string{"acceptance", "tools/hooks"} {
		err := filepath.WalkDir(filepath.Join(absRoot, d), func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(absRoot, p)
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			dst := filepath.Join(dir, rel)
			os.MkdirAll(filepath.Dir(dst), 0o755)
			return os.WriteFile(dst, b, 0o755)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	mod, _ := os.ReadFile(filepath.Join(absRoot, "go.mod"))
	writeFile(t, filepath.Join(dir, "go.mod"), string(mod))
	writeFile(t, filepath.Join(dir, "tools/leakcheck/main.go"), "package main\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "acceptance/zz.sh"), "#!/usr/bin/env bash\n# uses: LEAKCHECK\n. acceptance/lib.sh\n"+gateBody)
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

// bashIn runs a script in dir with extra environment and returns exit code and combined output.
func bashIn(dir string, env []string, name string, args ...string) (int, string) {
	scrubGitEnv()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	}
	if err != nil {
		return -1, err.Error()
	}
	return 0, string(out)
}

func indexOf(t *testing.T, dir string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// N15: with git's hook variables set, neither the test helpers nor the gate may write the index
// they point at.
func TestReview2_N15(t *testing.T) {
	// The test helpers: repo() and gitIn() work in their own repository.
	real := gateRepo(t, "")
	before := indexOf(t, real)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(real, ".git", "index"))
	t.Setenv("GIT_DIR", filepath.Join(real, ".git"))
	dir := repo(t)
	writeFile(t, filepath.Join(dir, "x.md"), "x\n")
	gitIn(t, "add", "x.md")
	if !bytes.Equal(before, indexOf(t, real)) {
		t.Fatal("a test helper rewrote the index named by GIT_INDEX_FILE")
	}
	// The gate: plant() in a scratch repository must not reach the index the hook variable names.
	body := `mkdir -p "$WORK/p" && printf x >"$WORK/p/f" && (cd "$WORK/p" && git init -q && git add -A)` + "\n"
	gate := gateRepo(t, body)
	before = indexOf(t, gate)
	env := append(fakeGo(t), "GIT_INDEX_FILE="+filepath.Join(gate, ".git", "index"), "GIT_DIR="+filepath.Join(gate, ".git"))
	if rc, out := bashIn(gate, env, "bash", "acceptance/zz.sh"); rc != 0 {
		t.Fatalf("the gate failed: %d %s", rc, out)
	}
	if !bytes.Equal(before, indexOf(t, gate)) {
		t.Fatal("the gate rewrote the index named by GIT_INDEX_FILE")
	}
}

func installed(dir string) []string {
	var got []string
	for _, h := range []string{"pre-commit", "commit-msg", "pre-merge-commit"} {
		if _, err := os.Stat(filepath.Join(dir, h)); err == nil {
			got = append(got, h)
		}
	}
	return got
}

// N6: the installer never writes outside this repository's own hooks directory.
func TestReview2_N6(t *testing.T) {
	repoDir := gateRepo(t, "")
	elsewhere := filepath.Join(t.TempDir(), "global-hooks")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, cfg, "[core]\n\thooksPath = "+elsewhere+"\n")
	rc, out := bashIn(repoDir, []string{"GIT_CONFIG_GLOBAL=" + cfg}, "sh", "tools/hooks/install.sh")
	if rc == 0 || !strings.Contains(out, "core.hooksPath") || !strings.Contains(out, "refusing") {
		t.Errorf("a hooks path outside the repository must be refused with a reason: rc %d %s", rc, out)
	}
	if got := installed(elsewhere); len(got) != 0 {
		t.Errorf("hooks were written to the global directory: %v", got)
	}
	// A repository-local setting that points elsewhere is refused in the same way.
	rc, _ = bashIn(repoDir, []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=" + elsewhere}, "sh", "tools/hooks/install.sh")
	if rc == 0 || len(installed(elsewhere)) != 0 {
		t.Errorf("a configured hooks path outside the repository must be refused: rc %d", rc)
	}
	// Controls: no setting, and a setting that names this repository's own directory.
	own := filepath.Join(repoDir, ".git", "hooks")
	if rc, out := bashIn(repoDir, []string{"GIT_CONFIG_GLOBAL=/dev/null"}, "sh", "tools/hooks/install.sh"); rc != 0 || len(installed(own)) != 3 {
		t.Errorf("a plain install: rc %d %s %v", rc, out, installed(own))
	}
	cfg2 := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, cfg2, "[core]\n\thooksPath = "+own+"\n")
	if rc, out := bashIn(repoDir, []string{"GIT_CONFIG_GLOBAL=" + cfg2}, "sh", "tools/hooks/install.sh"); rc != 0 {
		t.Errorf("the repository's own hooks path is allowed: rc %d %s", rc, out)
	}
}

// N4 and N13: installed hooks can be checked for freshness, and the same script is also installed
// as pre-merge-commit.
func TestReview2_N4_N13(t *testing.T) {
	dir := gateRepo(t, "")
	hooks := filepath.Join(dir, ".git", "hooks")
	if rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh", "--check"); rc != 1 || !strings.Contains(out, "not installed") {
		t.Errorf("before installing, --check says so and fails: rc %d %s", rc, out)
	}
	if rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh"); rc != 0 {
		t.Fatalf("install: %d %s", rc, out)
	}
	tracked, _ := os.ReadFile(filepath.Join(dir, "tools/hooks/pre-commit"))
	merge, err := os.ReadFile(filepath.Join(hooks, "pre-merge-commit"))
	if err != nil || !bytes.Equal(tracked, merge) {
		t.Errorf("pre-merge-commit must be the pre-commit script: %v", err)
	}
	if rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh", "--check"); rc != 0 || out != "" {
		t.Errorf("fresh hooks: rc %d %q", rc, out)
	}
	for _, h := range []string{"pre-commit", "commit-msg", "pre-merge-commit"} {
		path := filepath.Join(hooks, h)
		old, _ := os.ReadFile(path)
		os.Remove(path) // a missing one
		if rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh", "--check"); rc != 1 || !strings.Contains(out, "not installed: "+h) {
			t.Errorf("a missing %s must fail the check: rc %d %s", h, rc, out)
		}
		writeFile(t, path, "#!/bin/sh\nexit 0\n") // a stale copy
		rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh", "--check")
		if rc != 1 || !strings.Contains(out, "stale: "+h) {
			t.Errorf("a stale %s must fail the check: rc %d %s", h, rc, out)
		}
		os.WriteFile(path, old, 0o755)
	}
}

// fakeGo writes a `go` that reports the pinned version, "builds" an executable that exits 3 and
// runs no tests (or fails them when FAKE_GO_TEST_RC is set). It lets a test run build.sh without
// the real toolchain, and without build.sh running this test suite again.
func fakeGo(t *testing.T) []string {
	t.Helper()
	mod, _ := os.ReadFile(filepath.Join(absRoot, "go.mod"))
	ver := ""
	for _, ln := range strings.Split(string(mod), "\n") {
		if v, ok := strings.CutPrefix(ln, "go "); ok {
			ver = v
		}
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1" in
  env) echo go` + ver + ` ;;
  vet) exit 0 ;;
  build) while [ $# -gt 0 ]; do
           if [ "$1" = -o ]; then mkdir -p "$(dirname "$2")"; printf '#!/bin/sh\nexit 3\n' >"$2"; chmod +x "$2"; fi
           shift
         done ;;
  test) exit "${FAKE_GO_TEST_RC:-0}" ;;
esac
`
	writeFile(t, filepath.Join(bin, "go"), script)
	if err := os.Chmod(filepath.Join(bin, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "CROSSLENS_MILESTONE=m0"}
}

// N5: prove-gates.sh prints why the positive control failed, instead of only that it did.
func TestReview2_N5_ProveGatesPrintsTheReason(t *testing.T) {
	dir := gateRepo(t, `fail "reason-marker the planted gate failure"`+"\n")
	env := fakeGo(t)
	if rc, out := bashIn(dir, env, "bash", "acceptance/build.sh", "m0"); rc != 0 {
		t.Fatalf("build: %d %s", rc, out)
	}
	rc, out := bashIn(dir, env, "bash", "acceptance/prove-gates.sh", "zz")
	if rc != 1 || !strings.Contains(out, "reason-marker") || !strings.Contains(out, "positive control") {
		t.Errorf("want exit 1 with the gate's own message and the control named, got %d:\n%s", rc, out)
	}
}

// N5: when the stub was never called, the gate's own last lines say what stopped it first.
func TestReview2_N5_NeverCalledPrintsTheReason(t *testing.T) {
	body := `case "$LEAKCHECK" in */stubs/*) fail "reason-marker the tool was replaced" ;; esac` + "\n" +
		`expect_rc 3 "$LEAKCHECK" --tree` + "\n"
	dir := gateRepo(t, body)
	env := fakeGo(t)
	if rc, out := bashIn(dir, env, "bash", "acceptance/build.sh", "m0"); rc != 0 {
		t.Fatalf("build: %d %s", rc, out)
	}
	rc, out := bashIn(dir, env, "bash", "acceptance/prove-gates.sh", "zz")
	if rc != 1 || !strings.Contains(out, "never called") || !strings.Contains(out, "reason-marker") {
		t.Errorf("want exit 1 naming the stub case and the gate's reason, got %d:\n%s", rc, out)
	}
}

// check.sh passes --gate-passed after the gate has just run, so prove-gates.sh skips the repeat
// positive control: the gate runs twice (one stub each) instead of three times.
// An inherited CROSSLENS_GATE_PASSED does not skip, empty or not.
func TestReview2_ProveGatesSkipsThePositiveRunAfterCheck(t *testing.T) {
	count := filepath.Join(t.TempDir(), "runs")
	dir := gateRepo(t, `echo run >>"$GATE_RUNS"`+"\n"+`expect_rc 3 "$LEAKCHECK" --tree`+"\n")
	env := append(fakeGo(t), "GATE_RUNS="+count)
	if rc, out := bashIn(dir, env, "bash", "acceptance/build.sh", "m0"); rc != 0 {
		t.Fatalf("build: %d %s", rc, out)
	}
	for _, name := range []string{"", "1"} {
		os.Remove(count)
		e := append(append([]string{}, env...), "CROSSLENS_GATE_PASSED="+name)
		if rc, out := bashIn(dir, e, "bash", "acceptance/prove-gates.sh", "zz"); rc != 0 {
			t.Fatalf("prove-gates env %q: %d %s", name, rc, out)
		}
		b, _ := os.ReadFile(count)
		if got := strings.Count(string(b), "run"); got != 3 {
			t.Errorf("CROSSLENS_GATE_PASSED=%q: gate ran %d times, want 3", name, got)
		}
	}
	os.Remove(count)
	if rc, out := bashIn(dir, env, "bash", "acceptance/prove-gates.sh", "--gate-passed", "zz"); rc != 0 {
		t.Fatalf("prove-gates --gate-passed: %d %s", rc, out)
	}
	b, _ := os.ReadFile(count)
	if got := strings.Count(string(b), "run"); got != 2 {
		t.Errorf("--gate-passed: gate ran %d times, want 2", got)
	}
}

// N4: check.sh fails when an installed hook is not the tracked one.
func TestReview2_N4_CheckFailsOnAStaleHook(t *testing.T) {
	dir := gateRepo(t, `expect_rc 3 "$LEAKCHECK" --tree`+"\n")
	env := fakeGo(t)
	if rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh"); rc != 0 {
		t.Fatal(out)
	}
	if rc, out := bashIn(dir, env, "bash", "acceptance/check.sh", "zz", "m0"); rc != 0 {
		t.Fatalf("check.sh with fresh hooks: %d %s", rc, out)
	}
	writeFile(t, filepath.Join(dir, ".git/hooks/pre-commit"), "#!/bin/sh\nexit 0\n")
	rc, out := bashIn(dir, env, "bash", "acceptance/check.sh", "zz", "m0")
	if rc != 1 || !strings.Contains(out, "stale: pre-commit") {
		t.Errorf("a stale hook must fail check.sh: %d %s", rc, out)
	}
}

// Round 3, review finding 3: a hook git will not run is not fresh, whatever its bytes.
func TestReview2_Fix3_HookMustBeExecutable(t *testing.T) {
	dir := gateRepo(t, "")
	if rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh"); rc != 0 {
		t.Fatal(out)
	}
	path := filepath.Join(dir, ".git/hooks/pre-commit")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	rc, out := bashIn(dir, nil, "sh", "tools/hooks/install.sh", "--check")
	if rc != 1 || !strings.Contains(out, "stale: pre-commit") || !strings.Contains(out, "executable") {
		t.Errorf("a hook without the executable bit must fail the check: %d %s", rc, out)
	}
}

// Round 3, review finding 4: an alias is one token that matches itself, and control characters are
// only padding. Everything else is exit 3, in every scope.
func TestReview2_Fix4_AliasIsOneToken(t *testing.T) {
	repo(t)
	for name, list := range map[string]string{
		"hyphen":              term + "\nword:Zq-fen\n",
		"inner-tab":           term + "\nword:Zq\tfen\n",
		"inner-cr":            term + "\nword:Zq\rfen\n",
		"inner-space":         term + "\nword:Zq fen\n",
		"trailing-underscore": term + "\nword:Zq_\n",
		"plain-inner-tab":     term + "\ncar\tpet\n",
	} {
		path := filepath.Join(t.TempDir(), "deny.txt")
		writeFile(t, path, list)
		t.Setenv("CROSSLENS_DENYLIST", path)
		for _, args := range [][]string{{"--tree"}, {"--history"}, {"--selftest"}, {"--allowlist", "release/allowlist.txt", "--tree"}} {
			rc, _, errs := do(args...)
			if rc != 3 || !strings.Contains(errs, "line 2") || strings.Contains(errs, "Zq") {
				t.Errorf("%s %v: want exit 3 naming line 2, got %d %q", name, args, rc, errs)
			}
		}
	}
	// A plain alias, padded, with CRLF endings, is still fine.
	if _, err := parseDenylist([]byte(" \tword:Zq\r\n" + term + "\r\n")); err != nil {
		t.Errorf("padding and CRLF are allowed: %v", err)
	}
}
