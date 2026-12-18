package omnpkg_test

// LJT-14 and LJT-16 (extraction part), spec-large-files-jobs.md LJ-13 to
// LJ-18 and LJ-21, dataset DLJ-2: the one streaming pass checks every entry
// (name -> type -> clash -> declared size), writes listed entries through one
// os.Root with exclusive create (files 0600, folders 0700), hashes what it
// writes, defers the listing checks to the end of the stream, never writes an
// unlisted entry, and with no payload folder writes nothing (Verify mode).
// Packages are built with the test harness (archive/tar + zstd), never with
// the engine under test.

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// ljPackageError asserts err is a coded engine error with code.
func ljPackageError(t *testing.T, err error, code string) *omnpkg.PackageError {
	t.Helper()
	var pe *omnpkg.PackageError
	if !errors.As(err, &pe) {
		t.Fatalf("want coded error %s, got %v", code, err)
	}
	if pe.Code != code {
		t.Fatalf("code %q, want %q (%v)", pe.Code, code, err)
	}
	return pe
}

// ljPackage builds a valid one-agent package with optional extra raw
// entries before (head) or after (tail) the listed ones.
func ljPackage(t *testing.T, mutate func(files map[string][]byte), head, tail []tarEntry) ([]byte, *omnpkg.Manifest, map[string][]byte) {
	t.Helper()
	m, files := validManifest(testSourceID, true)
	body := map[string][]byte{}
	for k, v := range files {
		body[k] = v
	}
	if mutate != nil {
		mutate(body)
	}
	entries := make([]tarEntry, 0, 1+len(head)+len(body)+len(tail))
	entries = append(entries, manifestEntry(t, m, nil, nil, 0))
	entries = append(entries, head...)
	for _, name := range sortedKeys(body) {
		entries = append(entries, tarEntry{Name: name, Body: body[name], Typeflag: tar.TypeReg})
	}
	entries = append(entries, tail...)
	return buildArchive(t, entries), m, files
}

func ljExtract(t *testing.T, pkg []byte, dir string, write func(string) bool) (*omnpkg.ExtractReport, error) {
	t.Helper()
	return omnpkg.ExtractPackage(testCtx(t), bytes.NewReader(pkg), omnpkg.ExtractOptions{PayloadDir: dir, Write: write})
}

// ljTree lists every path under dir (slash form, folders with a trailing /).
func ljTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func TestLJExtractWritesListedFiles(t *testing.T) {
	pkg, m, files := ljPackage(t, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "payload")
	rep, err := ljExtract(t, pkg, dir, nil)
	if err != nil {
		t.Fatalf("ExtractPackage: %v", err)
	}
	if rep.Manifest == nil || len(rep.Manifest.Files) != len(m.Files) {
		t.Fatalf("report manifest = %+v, want the package manifest", rep.Manifest)
	}
	want := sortedKeys(files)
	if !equalStrings(rep.Written, want) {
		t.Fatalf("written %v, want %v", rep.Written, want)
	}
	for name, body := range files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !bytes.Equal(got, body) {
			t.Fatalf("%s holds different bytes", name)
		}
	}
	if runtime.GOOS == "windows" {
		return // modes are POSIX-only; the Windows job checks content and refusals
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		info, _ := d.Info()
		want := fs.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode %v, want %v", p, info.Mode().Perm(), want)
		}
		return nil
	})
}

func TestLJExtractVerifyModeWritesNothing(t *testing.T) {
	pkg, _, _ := ljPackage(t, nil, nil, nil)
	cwd := t.TempDir()
	t.Chdir(cwd)
	rep, err := ljExtract(t, pkg, "", nil)
	if err != nil {
		t.Fatalf("verify mode: %v", err)
	}
	if len(rep.Written) != 0 {
		t.Fatalf("verify mode wrote %v", rep.Written)
	}
	if tree := ljTree(t, cwd); len(tree) != 0 {
		t.Fatalf("verify mode created %v", tree)
	}
}

// TestLJNamesThroughExtract: DLJ-2 rows 1 to 14 that a tar can carry are
// refused with their reason in both modes, and nothing is written for them.
func TestLJNamesThroughExtract(t *testing.T) {
	p := omnpkg.AgentsPrefix + testSourceID + "/"
	rows := []struct {
		name     string
		typeflag byte
		reason   string
	}{
		{"/etc/x", tar.TypeReg, "absolute"},
		{p + "../../x", tar.TypeReg, "dot_segment"},
		{"./", tar.TypeDir, "dot_segment"},
		{p + "a//b", tar.TypeReg, "empty_segment"}, // CA ruling 3 Dec 17:25Z (spec DS-04 slip)
		{p + `a\b`, tar.TypeReg, "backslash"},
		{p + "a\x1bb", tar.TypeReg, "control_char"},
		{p + "a:b", tar.TypeReg, "colon"},
		{p + "CON", tar.TypeReg, "reserved_name"},
		{p + "com1.txt", tar.TypeReg, "reserved_name"},
		{p + "x.", tar.TypeReg, "trailing_dot_or_space"},
		{p + "x ", tar.TypeReg, "trailing_dot_or_space"},
		{"C:x", tar.TypeReg, "drive_letter"},
	}
	for _, r := range rows {
		t.Run(r.reason+" "+strconv.Quote(r.name), func(t *testing.T) {
			pkg, _, _ := ljPackage(t, nil, nil, []tarEntry{{Name: r.name, Typeflag: r.typeflag}})
			for _, dir := range []string{"", filepath.Join(t.TempDir(), "payload")} {
				_, err := ljExtract(t, pkg, dir, nil)
				pe := ljPackageError(t, err, "unsafe_path")
				if pe.Detail["reason"] != r.reason || pe.Detail["file"] != r.name {
					t.Fatalf("details %v, want reason %s file %q", pe.Detail, r.reason, r.name)
				}
			}
		})
	}
}

// TestLJNamesThroughExtractTrailingSlash: row 5, a regular file whose name
// ends in "/". archive/tar refuses to write one, so the fixture writes "xZ"
// and patches the USTAR name field to "x/" with a recomputed header checksum
// (the reader keeps an explicit '0' type flag as a regular file).
func TestLJNamesThroughExtractTrailingSlash(t *testing.T) {
	name := omnpkg.AgentsPrefix + testSourceID + "/x/"
	pkg := ljPatchedTrailingSlash(t, omnpkg.AgentsPrefix+testSourceID+"/xZ")
	for _, dir := range []string{"", filepath.Join(t.TempDir(), "payload")} {
		_, err := ljExtract(t, pkg, dir, nil)
		pe := ljPackageError(t, err, "unsafe_path")
		if pe.Detail["reason"] != "trailing_slash" || pe.Detail["file"] != name {
			t.Fatalf("details %v, want reason trailing_slash file %q", pe.Detail, name)
		}
	}
}

// ljPatchedTrailingSlash builds a valid package plus one empty regular entry
// named placeholder (ending in "Z"), then turns that trailing "Z" into "/".
func ljPatchedTrailingSlash(t *testing.T, placeholder string) []byte {
	t.Helper()
	m, files := validManifest(testSourceID, true)
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	write := func(n string, body []byte) {
		hdr := &tar.Header{Name: n, Size: int64(len(body)), Typeflag: tar.TypeReg, Mode: 0o600, Format: tar.FormatUSTAR}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	write(omnpkg.ManifestEntry, manifestEntry(t, m, nil, nil, 0).Body)
	for _, n := range sortedKeys(files) {
		write(n, files[n])
	}
	if err := tw.Flush(); err != nil { // pad the previous entry first
		t.Fatal(err)
	}
	off := raw.Len()
	write(placeholder, nil)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	b := raw.Bytes()
	hdr := b[off : off+512]
	if string(hdr[:len(placeholder)]) != placeholder {
		t.Fatal("fixture: placeholder header not found")
	}
	hdr[len(placeholder)-1] = '/'
	copy(hdr[148:156], "        ")
	sum := 0
	for _, c := range hdr {
		sum += int(c)
	}
	copy(hdr[148:156], fmt.Sprintf("%06o\x00 ", sum))
	var out bytes.Buffer
	zw, err := zstd.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestLJExtractClashBeforeListing: rows 15, 17 and 18 as unlisted entries
// are refused at the second entry with the clash reason, never as
// manifest_mismatch, and no unlisted entry is created on disk.
func TestLJExtractClashBeforeListing(t *testing.T) {
	p := omnpkg.AgentsPrefix + testSourceID + "/"
	rows := []struct {
		row    string
		extra  []tarEntry
		reason string
	}{
		{"15", []tarEntry{{Name: p + "Notes.md", Body: []byte("a"), Typeflag: tar.TypeReg}, {Name: p + "notes.md", Body: []byte("b"), Typeflag: tar.TypeReg}}, "case_or_unicode_clash"},
		{"16b", []tarEntry{{Name: p + "café", Typeflag: tar.TypeReg}, {Name: p + "café", Typeflag: tar.TypeReg}}, "case_or_unicode_clash"},
		{"17", []tarEntry{{Name: p + "x", Typeflag: tar.TypeReg}, {Name: p + "x/y", Typeflag: tar.TypeReg}}, "file_directory_conflict"},
		{"18", []tarEntry{{Name: p + "x/", Typeflag: tar.TypeDir}, {Name: p + "x", Typeflag: tar.TypeReg}}, "file_directory_conflict"},
		{"listed vs unlisted", []tarEntry{{Name: p + "soul.md", Typeflag: tar.TypeReg}}, "case_or_unicode_clash"},
	}
	for _, r := range rows {
		t.Run(r.row, func(t *testing.T) {
			pkg, _, files := ljPackage(t, nil, nil, r.extra)
			dir := filepath.Join(t.TempDir(), "payload")
			_, err := ljExtract(t, pkg, dir, nil)
			pe := ljPackageError(t, err, "unsafe_path")
			last := r.extra[len(r.extra)-1].Name
			if pe.Detail["reason"] != r.reason || pe.Detail["file"] != last {
				t.Fatalf("details %v, want reason %s at %q", pe.Detail, r.reason, last)
			}
			for _, got := range ljTree(t, dir) {
				name := omnpkg.AgentsPrefix + testSourceID + "/"
				if got == "omnipus/" || got == "omnipus/agents/" || got == name {
					continue
				}
				if _, listed := files[got]; !listed {
					t.Fatalf("unlisted entry %q was created on disk", got)
				}
			}
		})
	}
}

// TestLJExtractUnlistedDeferred: row 17c. The first unlisted entry is
// reported only after the whole stream (a later unsafe name wins), it is never
// written, and the same bundle without it extracts.
func TestLJExtractUnlistedDeferred(t *testing.T) {
	p := omnpkg.AgentsPrefix + testSourceID + "/"
	stray := tarEntry{Name: p + "stray.md", Body: []byte("stray"), Typeflag: tar.TypeReg}

	pkg, _, _ := ljPackage(t, nil, []tarEntry{stray}, nil)
	dir := filepath.Join(t.TempDir(), "payload")
	_, err := ljExtract(t, pkg, dir, nil)
	pe := ljPackageError(t, err, "manifest_mismatch")
	if pe.Detail["file"] != stray.Name {
		t.Fatalf("details %v, want the stray file", pe.Detail)
	}
	if _, statErr := os.Stat(filepath.Join(dir, filepath.FromSlash(stray.Name))); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("unlisted entry was written (stat err %v)", statErr)
	}

	// The unlisted entry comes first, an unsafe name later: the immediate
	// check wins because the listing check waits for the end.
	pkg, _, _ = ljPackage(t, nil, []tarEntry{stray}, []tarEntry{{Name: p + "a:b", Typeflag: tar.TypeReg}})
	_, err = ljExtract(t, pkg, "", nil)
	ljPackageError(t, err, "unsafe_path")

	// A listed entry missing from the stream is also deferred.
	m, files := validManifest(testSourceID, true)
	entries := []tarEntry{manifestEntry(t, m, nil, nil, 0)}
	for _, name := range sortedKeys(files) {
		if name == soulPath(testSourceID) {
			continue
		}
		entries = append(entries, tarEntry{Name: name, Body: files[name], Typeflag: tar.TypeReg})
	}
	_, err = ljExtract(t, buildArchive(t, entries), "", nil)
	if pe = ljPackageError(t, err, "manifest_mismatch"); pe.Detail["file"] != soulPath(testSourceID) {
		t.Fatalf("details %v, want the missing SOUL.md", pe.Detail)
	}

	pkg, _, _ = ljPackage(t, nil, nil, nil)
	if _, err = ljExtract(t, pkg, filepath.Join(t.TempDir(), "payload"), nil); err != nil {
		t.Fatalf("same bundle without the stray entry: %v", err)
	}
}

func TestLJExtractHashAndSkip(t *testing.T) {
	tamper := func(files map[string][]byte) {
		files[soulPath(testSourceID)] = []byte("Answer in prose, every time.\n")
	}
	// Same length as the original, so only the SHA-256 differs.
	if len("Answer in prose, every time.\n") != len(testSoulBody) {
		t.Fatal("fixture: tampered body must keep the size")
	}
	pkg, _, _ := ljPackage(t, tamper, nil, nil)
	_, err := ljExtract(t, pkg, filepath.Join(t.TempDir(), "payload"), nil)
	if pe := ljPackageError(t, err, "checksum_mismatch"); pe.Detail["file"] != soulPath(testSourceID) {
		t.Fatalf("details %v, want SOUL.md", pe.Detail)
	}

	// An entry the install does not import is hashed but never written.
	notSoul := func(name string) bool { return name != soulPath(testSourceID) }
	_, err = ljExtract(t, pkg, filepath.Join(t.TempDir(), "payload"), notSoul)
	ljPackageError(t, err, "checksum_mismatch")

	clean, _, files := ljPackage(t, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "payload")
	rep, err := ljExtract(t, clean, dir, notSoul)
	if err != nil {
		t.Fatalf("extract with a skipped entry: %v", err)
	}
	for _, w := range rep.Written {
		if w == soulPath(testSourceID) {
			t.Fatal("skipped entry reported as written")
		}
	}
	if len(rep.Written) != len(files)-1 {
		t.Fatalf("written %v, want every listed file but SOUL.md", rep.Written)
	}
	if _, statErr := os.Stat(filepath.Join(dir, filepath.FromSlash(soulPath(testSourceID)))); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("skipped entry exists on disk (stat err %v)", statErr)
	}
}

func TestLJExtractEntryTypeAndCap(t *testing.T) {
	_, err := ljExtract(t, pkgWithTypedEntry(t, tar.TypeSymlink, "/etc/passwd"), "", nil)
	ljPackageError(t, err, "unsafe_entry_type")

	// DLJ-8: the cap follows the listing element's kind, here the agent
	// kind lowered to 4 bytes.
	restore := omnpkg.SetKindCapForTest(omnpkg.ElementTypeAgent, "", 4)
	defer restore()
	pkg, _, _ := ljPackage(t, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "payload")
	_, err = ljExtract(t, pkg, dir, nil)
	pe := ljPackageError(t, err, "package_too_large")
	if pe.Detail["limit"] != "file" || pe.Detail["type"] != omnpkg.ElementTypeAgent {
		t.Fatalf("details %v, want limit file, type agent", pe.Detail)
	}
	if _, statErr := os.Stat(filepath.Join(dir, filepath.FromSlash(soulPath(testSourceID)))); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("an over-cap entry was written (stat err %v)", statErr)
	}
}

// TestLJExtractReservesManifestTotal: r2 LJ-13 / LJ-S-34 / DLJ-20. The upload
// reserved its body before copying; the extraction grows that reservation by
// the manifest's file total before unpacking anything. One byte short is
// insufficient_disk with nothing unpacked; the exact amount proceeds.
func TestLJExtractReservesManifestTotal(t *testing.T) {
	pkg, m, _ := ljPackage(t, nil, nil, nil)
	var total int64
	for _, fi := range m.Files {
		total += fi.Size
	}
	body := int64(len(pkg))
	free := body + total + omnpkg.LedgerMarginBytes - 1
	restore := omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return free, nil })
	defer restore()

	l := omnpkg.NewDiskLedger(t.TempDir())
	res, err := l.Reserve(body)
	if err != nil {
		t.Fatalf("body reservation: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "payload")
	_, err = omnpkg.ExtractPackage(testCtx(t), bytes.NewReader(pkg), omnpkg.ExtractOptions{PayloadDir: dir, Reservation: res})
	pe := ljPackageError(t, err, "insufficient_disk")
	if pe.Detail["needed_bytes"] != strconv.FormatInt(total+omnpkg.LedgerMarginBytes, 10) {
		t.Fatalf("needed_bytes %q, want manifest total + margin %d", pe.Detail["needed_bytes"], total+omnpkg.LedgerMarginBytes)
	}
	if tree := ljTree(t, dir); len(tree) != 0 {
		t.Fatalf("something was unpacked before the reservation: %v", tree)
	}
	if res.Bytes() != body {
		t.Fatalf("a refused grow changed the reservation to %d", res.Bytes())
	}

	free++
	dir = filepath.Join(t.TempDir(), "payload")
	if _, err = omnpkg.ExtractPackage(testCtx(t), bytes.NewReader(pkg), omnpkg.ExtractOptions{PayloadDir: dir, Reservation: res}); err != nil {
		t.Fatalf("exactly body + total + margin must proceed: %v", err)
	}
	if res.Bytes() != body+total {
		t.Fatalf("reservation %d, want body + manifest total %d", res.Bytes(), body+total)
	}
}

// TestLJExtractManifestTotalChecked: the untrusted manifest total is checked
// arithmetic in both modes: a negative size is not a package, a total over the
// decoded cap is package_too_large before anything is read or reserved.
func TestLJExtractManifestTotalChecked(t *testing.T) {
	for _, c := range []struct {
		size  int64
		code  string
		limit string
	}{
		{-1, "not_a_package", ""},
		{omnpkg.CapDecodedBytes, "package_too_large", "decoded"},
	} {
		m, files := validManifest(testSourceID, true)
		fi := m.Files[instructionsPath(testSourceID)]
		fi.Size = c.size
		m.Files[instructionsPath(testSourceID)] = fi
		pkg := buildPackage(t, m, files)
		for _, dir := range []string{"", filepath.Join(t.TempDir(), "payload")} {
			_, err := ljExtract(t, pkg, dir, nil)
			pe := ljPackageError(t, err, c.code)
			if c.limit != "" && pe.Detail["limit"] != c.limit {
				t.Fatalf("size %d: details %v, want limit %s", c.size, pe.Detail, c.limit)
			}
		}
	}
}

func TestLJExtractCancelled(t *testing.T) {
	pkg, _, _ := ljPackage(t, nil, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := filepath.Join(t.TempDir(), "payload")
	_, err := omnpkg.ExtractPackage(ctx, bytes.NewReader(pkg), omnpkg.ExtractOptions{PayloadDir: dir})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if tree := ljTree(t, dir); len(tree) != 0 {
		t.Fatalf("a cancelled extraction wrote %v", tree)
	}
}

// TestLJExclusiveCreate: a file already at a payload path is never
// overwritten; the extraction fails instead (LJ-17, LJ-S-33).
func TestLJExclusiveCreate(t *testing.T) {
	pkg, _, _ := ljPackage(t, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "payload")
	planted := filepath.Join(dir, filepath.FromSlash(soulPath(testSourceID)))
	if err := os.MkdirAll(filepath.Dir(planted), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planted, []byte("planted"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ljExtract(t, pkg, dir, nil); err == nil {
		t.Fatal("extraction overwrote or ignored a file already at a payload path")
	}
	got, err := os.ReadFile(planted)
	if err != nil || string(got) != "planted" {
		t.Fatalf("planted file changed: %q, %v", got, err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
