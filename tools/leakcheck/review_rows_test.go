package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"path/filepath"
	"strings"
	"testing"
)

// TestReviewRows keeps the original review gates and the decoder-boundary
// fixtures together. Every archive and deny-list entry is synthetic.
func TestReviewRows(t *testing.T) {
	for _, row := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"r1-f1", TestReview1_F1},
		{"r1-f2", TestReview1_F2},
		{"r1-f3", TestReview1_F3},
		{"r1-f4", TestReview1_F4},
		{"r1-f5", TestReview1_F5},
		{"r1-f6", TestReview1_F6},
		{"r1-f7", TestReview1_F7},
		{"r2-b1", TestReview2_B1},
		{"r2-b2", TestReview2_B2},
		{"r2-b3", TestReview2_B3},
		{"r2-raw", TestReview2_RawContainersAndAllEntryData},
		{"r3-g1", TestReview3_G1_GzipHeadersUseTheirOwnPolicy},
		{"r3-g2", TestReview3_G2_ContainerGapsUseBinaryPolicy},
		{"r3-g3", TestReview3_G3_RefuseUnlistedDeflatedLocalEntry},
	} {
		t.Run(row.name, row.run)
	}
	for _, row := range []struct {
		name, file, want string
		build            func(*testing.T) []byte
		owner            bool
	}{
		{"r1-18", "x.tar", "denylist", func(t *testing.T) []byte { return reviewHeaderOnlyTar(t, tar.TypeSymlink) }, false},
		{"r4-01", "x.tar", "denylist", reviewPAXSizeTar, false},
		{"r4-02", "x.tar", "denylist", reviewPAXSizeTar, true},
		{"r4-03", "x.tar", "denylist", func(t *testing.T) []byte { return reviewHeaderOnlyTar(t, tar.TypeDir) }, false},
		{"r4-04", "x.tar", "denylist", reviewGNUTar, false},
		{"r2-07", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewSlackZIP(t, []byte(term)) }, false},
		{"r3-07", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewSlackZIP(t, reviewDeflate(t, []byte(term))) }, false},
		{"r4-06", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewSlackZIP(t, reviewHiddenZIP(t)) }, false},
		{"r2-12", "x.tar.gz", "", func(t *testing.T) []byte { return reviewSplitGzip(t, 512, false) }, false},
		{"r5-03", "x.tar.gz", "", func(t *testing.T) []byte { return reviewSplitGzip(t, 700, false) }, false},
		{"r5-04", "x.tar.gz", "denylist", func(t *testing.T) []byte { return reviewSplitGzip(t, 700, true) }, false},
		{"r5-05", "x.tar.gz", "denylist", func(t *testing.T) []byte { return reviewSplitGzip(t, 700, true) }, true},
		{"r5-01", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewStoredHiddenZIP(t, false, true) }, false},
		{"r5-02", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewStoredHiddenZIP(t, false, false) }, false},
		{"r5-08", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewStoredHiddenZIP(t, true, false) }, false},
		{"r5-09", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewStoredHiddenZIP(t, true, true) }, false},
		{"r6-01", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewFlagMismatchZIP(t, true) }, false},
		{"r6-03", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewFlagMismatchZIP(t, false) }, false},
		{"r7-01", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewNonzeroDescriptorZIP(t, zip.Store) }, false},
		{"r7-03", "x.zip", "invalid-zip", func(t *testing.T) []byte { return reviewNonzeroDescriptorZIP(t, zip.Deflate) }, false},
		{"control-tar", "x.tar", "", func(t *testing.T) []byte { return tarOf(t, reg("README.md", "clean")) }, false},
		{"control-deflate", "x.zip", "", func(t *testing.T) []byte { return reviewSlackZIP(t, nil) }, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			repo(t)
			if row.owner {
				list := filepath.Join(t.TempDir(), "deny.txt")
				writeFile(t, list, "owner:"+term+"\n")
				t.Setenv("CROSSLENS_DENYLIST", list)
			}
			reviewArchiveResult(t, row.file, row.build(t), row.want)
		})
	}
	// Each local field must agree independently; a single size-only check is insufficient.
	for _, method := range []uint16{zip.Store, zip.Deflate} {
		for _, field := range []struct {
			name string
			off  int
			mask byte
		}{{"crc", 14, 1}, {"compressed-size", 18, 1}, {"uncompressed-size", 22, 1}, {"descriptor-bit", 6, 8}, {"method", 8, 8}} {
			t.Run(fmt.Sprintf("local-%d-%s", method, field.name), func(t *testing.T) {
				repo(t)
				b := reviewZIP(t, "README.md", method, []byte("clean"), nil, false)
				b[field.off] ^= field.mask
				reviewArchiveResult(t, "x.zip", b, "invalid-zip")
			})
		}
	}
	// A descriptor-like byte sequence is harmless unless its compressed size
	// names its own offset. Include both adjacent values and a truncated sequence.
	for _, size := range []int{-1, 63, 64, 65} {
		t.Run(fmt.Sprintf("descriptor-offset-%d", size), func(t *testing.T) {
			repo(t)
			body := make([]byte, 64)
			copy(body, "MZ\x90\xff")
			descriptor := reviewDescriptor(body)
			want := "invalid-zip"
			if size < 0 {
				descriptor = descriptor[:11]
				want = ""
			} else {
				binary.LittleEndian.PutUint32(descriptor[8:], uint32(size))
				if size != len(body) {
					want = ""
				}
			}
			body = append(body, descriptor...)
			reviewArchiveResult(t, "x.zip", reviewZIP(t, "crosslens.exe", zip.Store, body, nil, true), want)
		})
	}
	for _, descriptor := range []bool{false, true} {
		for _, body := range []string{"", "clean"} {
			t.Run(fmt.Sprintf("control-stored-%t-%d", descriptor, len(body)), func(t *testing.T) {
				repo(t)
				reviewArchiveResult(t, "x.zip", reviewZIP(t, "README.md", zip.Store, []byte(body), nil, descriptor), "")
			})
		}
	}
	for _, shape := range []string{"go-create-deflate", "go-createraw-no-descriptor", "go-deflated-inner-zip", "go-empty-and-dir", "go-store-descriptor", "go-stored-inner-zip"} {
		t.Run(shape, func(t *testing.T) {
			repo(t)
			reviewArchiveResult(t, "x.zip", reviewGoZIP(t, shape), "")
		})
	}
	// Bit-3 headers may use either all zero fields or the complete central tuple.
	// Check each field independently, including a partially zero tuple.
	for _, method := range []uint16{zip.Store, zip.Deflate} {
		for _, field := range []int{0, 14, 18, 22} {
			t.Run(fmt.Sprintf("descriptor-local-%d-%d", method, field), func(t *testing.T) {
				repo(t)
				b := reviewZIP(t, "README.md", method, []byte("clean"), nil, true)
				central := bytes.Index(b, []byte("PK\x01\x02"))
				copy(b[14:26], b[central+16:central+28])
				want := ""
				if field != 0 {
					clear(b[field : field+4])
					want = "invalid-zip"
				}
				reviewArchiveResult(t, "x.zip", b, want)
			})
		}
	}
}

func reviewArchiveResult(t *testing.T, file string, b []byte, want string) {
	t.Helper()
	rc, out := scanArchive(t, file, b)
	if want == "" {
		if rc != 0 || out != "" {
			t.Fatalf("want clean exit 0, got %d: %s", rc, out)
		}
	} else if rc != 1 || !strings.Contains(out, want) {
		t.Fatalf("want exit 1 with %s, got %d: %s", want, rc, out)
	}
	if strings.Contains(out, term) {
		t.Fatal("output exposes the synthetic deny-list term")
	}
}

func reviewTarSize(b []byte, size int) {
	copy(b[124:136], fmt.Sprintf("%011o\x00", size))
	for i := 148; i < 156; i++ {
		b[i] = ' '
	}
	sum := 0
	for _, c := range b[:512] {
		sum += int(c)
	}
	copy(b[148:156], fmt.Sprintf("%06o\x00 ", sum))
}

func reviewHeaderOnlyTar(t *testing.T, typ byte) []byte {
	t.Helper()
	b := tarOf(t, tent{h: tar.Header{Name: "link", Linkname: "target", Typeflag: typ}}, reg("README.md", "clean"))
	reviewTarSize(b, 1024)
	copy(b[1031:], term)
	return b
}

func reviewPAXSizeTar(t *testing.T) []byte {
	t.Helper()
	// The raw size claims 1024 bytes, but the PAX record makes the effective
	// body empty. The next regular member's padding is still container data.
	b := tarOf(t, reg("pax", "9 size=0\n"))
	b[156] = tar.TypeXHeader
	reviewTarSize(b, len("9 size=0\n"))
	member := tarOf(t, reg("empty", ""), reg("README.md", "clean"))
	reviewTarSize(member, 1024)
	copy(member[1031:], term)
	return append(b[:1024], member...)
}

func reviewGNUTar(t *testing.T) []byte {
	t.Helper()
	body := "long-name\x00" + term
	b := tarOf(t, reg("././@LongLink", body))
	b[156] = tar.TypeGNULongName
	reviewTarSize(b, len(body))
	return append(b[:1024], tarOf(t, reg("README.md", "clean"))...)
}

func reviewSplitGzip(t *testing.T, split int, planted bool) []byte {
	t.Helper()
	b := tarOf(t, reg("a.txt", "clean"), reg("README.md", "clean"))
	if planted {
		copy(b[1543:], term)
	}
	return append(gzipOf(t, b[:split]), gzipOf(t, b[split:])...)
}

func reviewDeflate(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// reviewZIP writes one central entry. Slack is inside its claimed compressed
// data, allowing fixtures archive/zip.Writer deliberately cannot produce.
func reviewZIP(t *testing.T, name string, method uint16, body, slack []byte, descriptor bool) []byte {
	t.Helper()
	data := append([]byte(nil), body...)
	if method == zip.Deflate {
		data = reviewDeflate(t, body)
	}
	data = append(data, slack...)
	return reviewZIPData(name, method, body, data, descriptor)
}

func reviewZIPData(name string, method uint16, body, data []byte, descriptor bool) []byte {
	crc := crc32.ChecksumIEEE(body)
	flags := uint16(0)
	if descriptor {
		flags = 8
	}
	local := make([]byte, 30)
	copy(local, "PK\x03\x04")
	binary.LittleEndian.PutUint16(local[4:], 20)
	binary.LittleEndian.PutUint16(local[6:], flags)
	binary.LittleEndian.PutUint16(local[8:], method)
	if !descriptor {
		binary.LittleEndian.PutUint32(local[14:], crc)
		binary.LittleEndian.PutUint32(local[18:], uint32(len(data)))
		binary.LittleEndian.PutUint32(local[22:], uint32(len(body)))
	}
	binary.LittleEndian.PutUint16(local[26:], uint16(len(name)))
	b := append(append(local, name...), data...)
	if descriptor {
		d := reviewDescriptor(body)
		binary.LittleEndian.PutUint32(d[8:], uint32(len(data)))
		b = append(b, d...)
	}
	central := make([]byte, 46)
	copy(central, "PK\x01\x02")
	binary.LittleEndian.PutUint16(central[6:], 20)
	binary.LittleEndian.PutUint16(central[8:], flags)
	binary.LittleEndian.PutUint16(central[10:], method)
	binary.LittleEndian.PutUint32(central[16:], crc)
	binary.LittleEndian.PutUint32(central[20:], uint32(len(data)))
	binary.LittleEndian.PutUint32(central[24:], uint32(len(body)))
	binary.LittleEndian.PutUint16(central[28:], uint16(len(name)))
	eocd := make([]byte, 22)
	copy(eocd, "PK\x05\x06")
	binary.LittleEndian.PutUint16(eocd[8:], 1)
	binary.LittleEndian.PutUint16(eocd[10:], 1)
	binary.LittleEndian.PutUint32(eocd[12:], uint32(len(central)+len(name)))
	binary.LittleEndian.PutUint32(eocd[16:], uint32(len(b)))
	return append(append(append(b, central...), name...), eocd...)
}

func reviewDescriptor(body []byte) []byte {
	b := []byte("PK\x07\x08")
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE(body))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(body)))
	return binary.LittleEndian.AppendUint32(b, uint32(len(body)))
}

func reviewHiddenZIP(t *testing.T) []byte {
	t.Helper()
	b := reviewZIP(t, "NOTICE.md", zip.Deflate, []byte(term), nil, false)
	return b[:bytes.Index(b, []byte("PK\x01\x02"))]
}

func reviewSlackZIP(t *testing.T, slack []byte) []byte {
	t.Helper()
	return reviewZIP(t, "README.md", zip.Deflate, []byte("clean"), slack, false)
}

func reviewStoredHiddenZIP(t *testing.T, executable, descriptor bool) []byte {
	t.Helper()
	name, body := "README.md", []byte("clean text\n ")
	if executable {
		name, body = "crosslens.exe", make([]byte, 64)
		copy(body, "MZ\x90\xff")
	}
	initial := append([]byte(nil), body...)
	if descriptor {
		body = append(body, reviewDescriptor(initial)...)
	}
	body = append(body, reviewHiddenZIP(t)...)
	b := reviewZIP(t, name, zip.Store, body, nil, descriptor)
	if !descriptor {
		binary.LittleEndian.PutUint32(b[14:], crc32.ChecksumIEEE(initial))
		binary.LittleEndian.PutUint32(b[18:], uint32(len(initial)))
		binary.LittleEndian.PutUint32(b[22:], uint32(len(initial)))
	}
	return b
}

// r6-01 ends at the local size for streaming readers and at the final descriptor
// for archive/zip. r6-03 instead has an early descriptor and zero local sizes.
func reviewFlagMismatchZIP(t *testing.T, centralDescriptor bool) []byte {
	t.Helper()
	body := make([]byte, 64)
	copy(body, "MZ\x90\xff")
	initial := append([]byte(nil), body...)
	if !centralDescriptor {
		body = append(body, reviewDescriptor(initial)...)
	}
	body = append(body, reviewHiddenZIP(t)...)
	b := reviewZIP(t, "crosslens.exe", zip.Store, body, nil, centralDescriptor)
	if centralDescriptor {
		binary.LittleEndian.PutUint16(b[6:], 0)
		binary.LittleEndian.PutUint32(b[14:], crc32.ChecksumIEEE(initial))
		binary.LittleEndian.PutUint32(b[18:], uint32(len(initial)))
		binary.LittleEndian.PutUint32(b[22:], uint32(len(initial)))
	} else {
		binary.LittleEndian.PutUint16(b[6:], 8)
		clear(b[14:26])
	}
	return b
}

// These are gen7.py's r7-01 and r7-03 shapes: both headers set bit 3, but
// streaming readers trust a nonzero local size ending before a hidden entry.
func reviewNonzeroDescriptorZIP(t *testing.T, method uint16) []byte {
	t.Helper()
	initial := make([]byte, 64)
	copy(initial, "MZ")
	body := append(append([]byte(nil), initial...), reviewHiddenZIP(t)...)
	data := body
	localCRC := crc32.ChecksumIEEE(initial)
	if method == zip.Deflate {
		// A final uncompressed deflate block has a five-byte header. The
		// hidden local entry therefore begins at compressed offset 64.
		body = append(append([]byte(nil), initial[:59]...), reviewHiddenZIP(t)...)
		data = []byte{1}
		data = binary.LittleEndian.AppendUint16(data, uint16(len(body)))
		data = binary.LittleEndian.AppendUint16(data, ^uint16(len(body)))
		data = append(data, body...)
		localCRC = crc32.ChecksumIEEE(body)
	}
	b := reviewZIPData("crosslens.exe", method, body, data, true)
	binary.LittleEndian.PutUint32(b[14:], localCRC)
	binary.LittleEndian.PutUint32(b[18:], 64)
	binary.LittleEndian.PutUint32(b[22:], 64)
	return b
}

func reviewGoZIP(t *testing.T, shape string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	add := func(w *zip.Writer, name string, method uint16, body []byte) {
		t.Helper()
		f, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		check(err)
		_, err = f.Write(body)
		check(err)
	}
	text := []byte("hello from a clean release\n")
	exe := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 4096)...)
	switch shape {
	case "go-create-deflate":
		f, err := w.Create("README.md")
		check(err)
		_, err = f.Write(text)
		check(err)
	case "go-createraw-no-descriptor":
		f, err := w.CreateRaw(&zip.FileHeader{Name: "crosslens.exe", Method: zip.Store, CRC32: crc32.ChecksumIEEE(exe), CompressedSize64: uint64(len(exe)), UncompressedSize64: uint64(len(exe))})
		check(err)
		_, err = f.Write(exe)
		check(err)
	case "go-empty-and-dir":
		_, err := w.Create("docs/")
		check(err)
		add(w, "docs/empty.md", zip.Store, nil)
		add(w, "docs/empty2.md", zip.Deflate, nil)
	case "go-store-descriptor":
		add(w, "crosslens.exe", zip.Store, exe)
		add(w, "README.md", zip.Store, text)
	case "go-stored-inner-zip", "go-deflated-inner-zip":
		var inner bytes.Buffer
		iw := zip.NewWriter(&inner)
		f, err := iw.Create("README.md")
		check(err)
		_, err = f.Write(text)
		check(err)
		add(iw, "b.exe", zip.Store, exe)
		check(iw.Close())
		method := uint16(zip.Store)
		if shape == "go-deflated-inner-zip" {
			method = zip.Deflate
		}
		add(w, "inner.zip", method, inner.Bytes())
	default:
		t.Fatalf("unknown Go ZIP shape %q", shape)
	}
	check(w.Close())
	return buf.Bytes()
}
