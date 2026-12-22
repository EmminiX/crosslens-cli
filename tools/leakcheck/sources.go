package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// item is one thing to scan. A names-only item (data nil) still has its name scanned.
type item struct {
	path          string
	data          []byte
	text          bool   // data is a body to scan; false means a path name only
	refuse        string // a hit class the source reports itself: content it will not or cannot inspect
	releaseAuthor bool   // this is author or committer metadata for the configured release author
	// raw: what an archive holds outside its entries (its own name, its bytes, its gzip header). It is
	// scanned like any item, never refused for having no readable text and never counted as an entry.
	raw bool
	// container bytes are scanned once for deny-list entries before parsing.
	container bool
	outer     string // the file in the scanned directory that this archive member came out of
}

// git never follows refs/replace: the scan must read what a push sends, not a local replacement.
func git(args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"--no-replace-objects"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// blobs reads objects through one `git cat-file --batch`, calling fn for each blob.
func blobs(shas []string, fn func(sha string, data []byte)) error {
	cmd := exec.Command("git", "--no-replace-objects", "cat-file", "--batch")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		for _, s := range shas {
			fmt.Fprintln(in, s)
		}
		in.Close()
	}()
	r := bufio.NewReader(out)
	for range shas {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return fmt.Errorf("git cat-file: %w", err)
		}
		f := strings.Fields(hdr)
		if len(f) != 3 {
			return fmt.Errorf("git cat-file: unreadable object: %s", strings.TrimSpace(hdr))
		}
		size, _ := strconv.Atoi(f[2])
		buf := make([]byte, size+1)
		if _, err := io.ReadFull(r, buf); err != nil {
			return fmt.Errorf("git cat-file: %w", err)
		}
		if f[1] == "blob" {
			fn(f[0], buf[:size])
		}
	}
	return cmd.Wait()
}

// treeItems yields every staged file: what the next commit would contain, not the disk.
func treeItems(fn func(item)) error {
	out, err := git("ls-files", "-z", "-s")
	if err != nil {
		return err
	}
	var shas []string
	paths := map[string][]string{}
	for _, rec := range strings.Split(string(out), "\x00") {
		meta, path, ok := strings.Cut(rec, "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta)
		if f[0] == "160000" { // submodule entry: no blob here
			fn(item{path: path})
			continue
		}
		if _, dup := paths[f[1]]; !dup {
			shas = append(shas, f[1])
		}
		paths[f[1]] = append(paths[f[1]], path)
	}
	return blobs(shas, func(sha string, data []byte) {
		for _, p := range paths[sha] {
			fn(item{path: p, data: data, text: true})
		}
	})
}

// historyItems yields every commit's author, committer and message, every path any commit
// touched, every blob reachable from any ref, every annotated tag message, and every branch and
// tag name.
func historyItems(fn func(item)) error {
	out, err := git("log", "--all", "-z", "--format=%H%n%an%n%ae%n%cn%n%ce%n%B")
	if err != nil {
		return err
	}
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec = strings.TrimLeft(rec, "\n"); rec == "" {
			continue
		}
		sha, rest, _ := strings.Cut(rec, "\n")
		fields := strings.SplitN(rest, "\n", 5)
		if len(fields) != 5 {
			return fmt.Errorf("git log: malformed commit metadata for %s", sha)
		}
		path := "commit " + sha[:min(7, len(sha))]
		releaseAuthor := os.Getenv("CROSSLENS_RELEASE_AUTHOR")
		isReleaseAuthor := releaseAuthor != "" &&
			fields[0]+" <"+fields[1]+">" == releaseAuthor &&
			fields[2]+" <"+fields[3]+">" == releaseAuthor
		// Keep each metadata field separate so the release-author exemption applies
		// only to names, never to addresses or the message.
		fn(item{path: path, data: []byte(fields[0]), text: true, releaseAuthor: isReleaseAuthor})
		fn(item{path: path, data: []byte(fields[1]), text: true})
		fn(item{path: path, data: []byte(fields[2]), text: true, releaseAuthor: isReleaseAuthor})
		fn(item{path: path, data: []byte(fields[3]), text: true})
		fn(item{path: path, data: []byte(fields[4]), text: true})
	}
	paths, err := historyPaths()
	if err != nil {
		return err
	}
	for _, p := range paths {
		fn(item{path: p})
	}
	// Branch and tag names.
	refs, err := git("for-each-ref", "--format=%(refname:short)")
	if err != nil {
		return err
	}
	for _, name := range strings.Split(strings.TrimSpace(string(refs)), "\n") {
		if name != "" {
			fn(item{path: "ref " + name})
		}
	}
	// Annotated tag messages.
	tagRefs, err := git("for-each-ref", "refs/tags/", "--format=%(objecttype) %(objectname)")
	if err != nil {
		return err
	}
	for _, ln := range strings.Split(strings.TrimSpace(string(tagRefs)), "\n") {
		typ, sha, ok := strings.Cut(ln, " ")
		if ok && typ == "tag" && sha != "" {
			data, err := git("cat-file", "tag", sha)
			if err != nil {
				return err
			}
			fn(item{path: "tag " + sha[:min(7, len(sha))], data: data, text: true})
		}
	}
	objs, err := git("rev-list", "--objects", "--all")
	if err != nil {
		return err
	}
	var shas []string
	name := map[string]string{}
	for _, ln := range strings.Split(string(objs), "\n") {
		sha, path, _ := strings.Cut(ln, " ")
		if sha != "" && name[sha] == "" {
			shas = append(shas, sha)
			name[sha] = path
		}
	}
	return blobs(shas, func(sha string, data []byte) { fn(item{path: name[sha], data: data, text: true}) })
}

func historyPaths() ([]string, error) {
	out, err := git("log", "--all", "-m", "--no-renames", "-z", "--format=", "--name-only")
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, p := range strings.Split(string(out), "\x00") {
		if p = strings.TrimLeft(p, "\n"); p != "" {
			set[p] = true
		}
	}
	paths := make([]string, 0, len(set))
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

// Archives are read by their magic bytes, nested ones included, within a depth and a total size
// bound. What cannot be inspected is reported as a hit by the source, never passed as clean text.
const (
	maxArchiveDepth    = 6
	maxArchiveExpanded = 512 << 20 // bytes read out of archives, all of them together
)

// Compressed formats that are named and refused: bzip2, xz, zstd, 7z, rar.
var unsupportedMagic = [][]byte{
	[]byte("BZh"), {0xfd, '7', 'z', 'X', 'Z', 0}, {0x28, 0xb5, 0x2f, 0xfd}, {'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}, []byte("Rar!\x1a\x07"),
}

// Content that is not text is accepted as a binary only when it starts with an executable magic:
// ELF, Mach-O (thin and fat) or PE. Anything else is refused, so a compressed format that is not
// listed above cannot pass as clean strings.
var execMagic = [][]byte{
	{0x7f, 'E', 'L', 'F'}, {0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf}, {0xce, 0xfa, 0xed, 0xfe},
	{0xcf, 0xfa, 0xed, 0xfe}, {0xca, 0xfe, 0xba, 0xbe}, {0xbe, 0xba, 0xfe, 0xca}, []byte("MZ"),
}

// isText is valid UTF-8 without a NUL byte, which is also git's test for a binary.
func isText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

const binaryProbeBytes = 8 * 1024

// isBinaryMember applies the archive-member rule. Only a NUL in the first
// binaryProbeBytes, or invalid UTF-8 anywhere in the member, makes it binary.
func isBinaryMember(b []byte) bool {
	limit := min(len(b), binaryProbeBytes)
	return !utf8.Valid(b) || bytes.IndexByte(b[:limit], 0) >= 0
}

func hasMagic(b []byte, magics [][]byte) bool {
	for _, m := range magics {
		if bytes.HasPrefix(b, m) {
			return true
		}
	}
	return false
}

// expander walks archives. left is the number of bytes it may still read out of them.
type expander struct {
	fn   func(item)
	left int64
}

// archiveItems yields every entry of every archive in dir, and any other file as one entry.
func archiveItems(dir string, fn func(item)) error {
	x := &expander{fn: fn, left: maxArchiveExpanded}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		x.fn = func(it item) {
			it.outer = rel
			fn(it)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			x.fn(item{path: rel, refuse: "symlink"})
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		b, ok, readErr := x.read(f)
		closeErr := f.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		if !ok {
			x.fn(item{path: rel, refuse: "archive-limit"})
			return nil
		}
		return x.walk(rel, b, 0, "")
	})
}

// read returns what r holds, or ok false once the total size bound is crossed.
func (x *expander) read(r io.Reader) (b []byte, ok bool, err error) {
	if b, err = io.ReadAll(io.LimitReader(r, x.left+1)); err != nil {
		return nil, false, err
	}
	if int64(len(b)) > x.left {
		x.left = 0
		return nil, false, nil
	}
	x.left -= int64(len(b))
	return b, true, nil
}

func isTar(name string, b []byte) bool {
	return (len(b) > 262 && string(b[257:262]) == "ustar") ||
		strings.HasSuffix(name, ".tar") || strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tgz")
}

// walk yields the items of b. An entry of an archive is named prefix plus its own name. A format is
// recognised by its magic at offset 0 only. A zip is also opened inside an executable, where it
// follows the program as in a self-extracting file.
// ponytail: a compressed stream at an offset inside an executable is not read, only the readable
// strings around it are.
func (x *expander) walk(name string, b []byte, depth int, prefix string) error {
	if depth > maxArchiveDepth {
		x.fn(item{path: name, refuse: "archive-limit"})
		return nil
	}
	switch {
	case bytes.HasPrefix(b, []byte{0x1f, 0x8b}):
		// Each gzip header is separately scanned with the archive's normal policy
		// below. The compressed payload is not a raw container region: scanning it
		// would rediscover readable member strings without their member policy.
		r := bytes.NewReader(b)
		zr, err := gzip.NewReader(r)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		var joined bytes.Buffer
		for {
			zr.Multistream(false)
			h := zr.Header
			if h.Name != "" || h.Comment != "" || len(h.Extra) > 0 {
				x.fn(item{path: name, data: []byte(h.Name + "\n" + h.Comment + "\n" + string(h.Extra)), text: true, raw: true})
			}
			inner, ok, err := x.read(zr)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if !ok {
				x.fn(item{path: name, refuse: "archive-limit"})
				return nil
			}
			joined.Write(inner)
			if r.Len() == 0 {
				return x.walk(name, joined.Bytes(), depth+1, prefix)
			}
			if err := zr.Reset(r); err == io.EOF {
				return x.walk(name, joined.Bytes(), depth+1, prefix)
			} else if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	case bytes.HasPrefix(b, []byte("PK\x03\x04")), bytes.HasPrefix(b, []byte("PK\x05\x06")):
		return x.zipEntries(name, b, depth, prefix)
	case isTar(name, b):
		return x.tarEntries(name, b, depth, prefix)
	}
	if hasMagic(b, unsupportedMagic) {
		x.fn(item{path: name, refuse: "unsupported-archive"})
		return nil
	}
	if !isText(b) {
		if !hasMagic(b, execMagic) {
			x.fn(item{path: name, refuse: "unsupported-binary"})
			return nil
		}
		x.fn(item{path: name, data: b, text: true})
		if zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b))); err == nil {
			return x.zipFiles(zr, name, depth, name+"!")
		}
		return nil // no zip, or a program that merely holds the signature: its strings were scanned
	}
	x.fn(item{path: name, data: b, text: true})
	return nil
}

// container scans all bytes once before parsing. This includes format metadata, padding and
// anything a parser elects not to expose as an entry.
func (x *expander) container(name string, b []byte) {
	x.fn(item{path: name, data: b, text: true, raw: true, container: true})
}

func (x *expander) containerGaps(name string, b []byte, covered []bool) {
	for start := 0; start < len(b); {
		for start < len(b) && covered[start] {
			start++
		}
		end := start
		for end < len(b) && !covered[end] {
			end++
		}
		if start < end {
			x.fn(item{path: name, data: b[start:end], text: true, raw: true, container: true})
		}
		start = end
	}
}

// body yields one entry's content. An entry that would cross the size bound is a hit.
func (x *expander) body(child string, r io.Reader, depth int, refuse string) error {
	data, ok, err := x.read(r)
	if err != nil {
		return fmt.Errorf("%s: %w", child, err)
	}
	if !ok {
		x.fn(item{path: child, refuse: "archive-limit"})
		return nil
	}
	if refuse != "" {
		x.fn(item{path: child, refuse: refuse})
		return nil
	}
	return x.walk(child, data, depth+1, child+"!")
}

// archiveMemberPath removes only a conventional leading dot-directory from a
// member label. Repacking commonly introduces it, but it must not change the
// public policy path used for scanning or allowlist matching.
func archiveMemberPath(prefix, member string) (string, string) {
	for strings.HasPrefix(member, "./") {
		member = strings.TrimPrefix(member, "./")
	}
	for _, segment := range strings.Split(member, "/") {
		if segment == ".." {
			return prefix + member, "unsafe-path"
		}
	}
	if strings.HasPrefix(member, "/") {
		return prefix + member, "unsafe-path"
	}
	if strings.Contains(member, "\\") || len(member) >= 2 && member[1] == ':' && (member[0] >= 'a' && member[0] <= 'z' || member[0] >= 'A' && member[0] <= 'Z') {
		return prefix + member, "unsafe-path"
	}
	return prefix + member, ""
}

// tarEntries yields every entry. Link targets, owner names and extended records are content, and
// an entry type that is not a file, directory or link is refused.
func (x *expander) tarEntries(name string, b []byte, depth int, prefix string) error {
	raw := bytes.NewReader(b)
	tr := tar.NewReader(raw)
	covered := make([]bool, len(b))
	mark := func(from, to int) {
		for i := max(0, from); i < min(len(covered), to); i++ {
			covered[i] = true
		}
	}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			x.containerGaps(name, b, covered)
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		child, refuse := archiveMemberPath(prefix, h.Name)
		start := len(b) - raw.Len()
		meta := []string{h.Linkname, h.Uname, h.Gname}
		for k, v := range h.PAXRecords {
			meta = append(meta, k+"="+v)
		}
		sort.Strings(meta)
		switch h.Typeflag {
		case tar.TypeReg:
			if err := x.body(child, tr, depth, refuse); err != nil {
				return err
			}
			mark(start, len(b)-raw.Len())
		case tar.TypeDir, tar.TypeSymlink, tar.TypeLink, tar.TypeXGlobalHeader:
			if h.Size > 0 {
				if err := x.body(child, tr, depth, refuse); err != nil {
					return err
				}
				mark(start, len(b)-raw.Len())
			} else {
				x.fn(item{path: child, refuse: refuse}) // the name; the target and the records are scanned below
			}
		default:
			if h.Size > 0 {
				if err := x.body(child, tr, depth, refuse); err != nil {
					return err
				}
				mark(start, len(b)-raw.Len())
			}
			x.fn(item{path: child, refuse: "unsupported-entry"})
		}
		if m := strings.TrimSpace(strings.Join(meta, "\n")); m != "" && refuse == "" {
			x.fn(item{path: child, data: []byte(m), text: true})
		}
	}
}

func (x *expander) zipEntries(name string, b []byte, depth int, prefix string) error {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	covered := make([]bool, len(b))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		off, err := f.DataOffset()
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		n, ok := zipConsumed(f)
		if !ok {
			x.fn(item{path: name, refuse: "invalid-zip"})
			return nil
		}
		for i := off; i < off+n && i < int64(len(covered)); i++ {
			covered[i] = true
		}
	}
	x.containerGaps(name, b, covered)
	if !zipCovered(zr, b) {
		x.fn(item{path: name, refuse: "invalid-zip"})
		return nil
	}
	return x.zipFiles(zr, name, depth, prefix)
}

func zipConsumed(f *zip.File) (int64, bool) {
	if f.Method != zip.Deflate {
		return int64(f.CompressedSize64), true
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return 0, false
	}
	b, err := io.ReadAll(raw)
	if err != nil {
		return 0, false
	}
	r := bytes.NewReader(b)
	zr := flate.NewReader(r)
	_, err = io.Copy(io.Discard, zr)
	zr.Close()
	return int64(len(b) - r.Len()), err == nil && r.Len() == 0
}

func zipCovered(zr *zip.Reader, b []byte) bool {
	covered := make([]bool, len(b))
	mark := func(from, to int64) bool {
		if from < 0 || to < from || to > int64(len(b)) {
			return false
		}
		for i := from; i < to; i++ {
			covered[i] = true
		}
		return true
	}
	for _, f := range zr.File {
		off, err := f.DataOffset()
		if err != nil || off < 0 || off > int64(len(b)) {
			return false
		}
		start := int64(bytes.LastIndex(b[:off], []byte("PK\x03\x04")))
		if start < 0 || start+30 > off || int64(binary.LittleEndian.Uint16(b[start+26:]))+int64(binary.LittleEndian.Uint16(b[start+28:]))+start+30 != off {
			return false
		}
		// Local and directory readers must agree on the boundary rule and decoder.
		if binary.LittleEndian.Uint16(b[start+6:])&0x8 != f.Flags&0x8 ||
			binary.LittleEndian.Uint16(b[start+8:]) != f.Method {
			return false
		}
		n, ok := zipConsumed(f)
		if !ok {
			return false
		}
		end := off + n
		if end < off || end > int64(len(b)) {
			return false
		}
		if f.Flags&0x8 == 0 || !bytes.Equal(b[start+14:start+26], make([]byte, 12)) {
			// Streaming readers trust the local header; archive/zip trusts the
			// directory. With bit 3 set, only an all-zero local tuple is unspecified.
			if binary.LittleEndian.Uint32(b[start+14:]) != f.CRC32 ||
				uint64(binary.LittleEndian.Uint32(b[start+18:])) != f.CompressedSize64 ||
				uint64(binary.LittleEndian.Uint32(b[start+22:])) != f.UncompressedSize64 {
				return false
			}
		}
		if f.Flags&0x8 != 0 && f.Method == zip.Store {
			// A stored stream has no end marker. A signed descriptor whose
			// size names its offset is an alternative end for streaming readers.
			for at := off; at+12 <= end; at++ {
				if bytes.Equal(b[at:at+4], []byte("PK\x07\x08")) &&
					uint64(binary.LittleEndian.Uint32(b[at+8:])) == uint64(at-off) {
					return false
				}
			}
		}
		if f.Flags&0x8 != 0 {
			if end+4 <= int64(len(b)) && bytes.Equal(b[end:end+4], []byte("PK\x07\x08")) {
				end += 16
			} else {
				end += 12
			}
		}
		if !mark(start, end) {
			return false
		}
	}
	eocd := bytes.LastIndex(b, []byte("PK\x05\x06"))
	if eocd < 0 || eocd+22 > len(b) || eocd+22+int(binary.LittleEndian.Uint16(b[eocd+20:])) != len(b) {
		return false
	}
	central, end := int64(binary.LittleEndian.Uint32(b[eocd+16:])), int64(eocd)
	if central+int64(binary.LittleEndian.Uint32(b[eocd+12:])) != end {
		return false
	}
	for at := central; at < end; {
		if at+46 > end || !bytes.Equal(b[at:at+4], []byte("PK\x01\x02")) {
			return false
		}
		n := int64(binary.LittleEndian.Uint16(b[at+28:])) + int64(binary.LittleEndian.Uint16(b[at+30:])) + int64(binary.LittleEndian.Uint16(b[at+32:]))
		if !mark(at, at+46+n) {
			return false
		}
		at += 46 + n
	}
	if !mark(int64(eocd), int64(len(b))) {
		return false
	}
	for _, v := range covered {
		if !v {
			return false
		}
	}
	return true
}

func (x *expander) zipFiles(zr *zip.Reader, name string, depth int, prefix string) error {
	if zr.Comment != "" {
		x.fn(item{path: name, data: []byte(zr.Comment), text: true})
	}
	for _, f := range zr.File {
		child, refuse := archiveMemberPath(prefix, f.Name)
		if refuse != "" {
			x.fn(item{path: child, refuse: refuse})
			continue
		}
		if len(f.Extra) > 0 {
			x.fn(item{path: child, data: f.Extra, text: true, raw: true})
		}
		if f.Comment != "" {
			x.fn(item{path: child, data: []byte(f.Comment), text: true})
		}
		rc, err := f.Open()
		if err != nil {
			x.fn(item{path: child, refuse: "invalid-zip"})
			continue
		}
		err = x.body(child, rc, depth, "")
		rc.Close()
		if err != nil {
			x.fn(item{path: child, refuse: "invalid-zip"})
		}
	}
	return nil
}
