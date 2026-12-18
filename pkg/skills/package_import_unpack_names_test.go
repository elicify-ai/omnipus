package skills

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// D3-13 (spec-b3-skills.md): .meta first, then regular files with exact
// bytes and modes, in a fresh folder. This is the archive-fixture control.
func TestUnpackBeforeImageValidSingleFile(t *testing.T) {
	t.Run("valid_single_file", func(t *testing.T) {
		const content = "---\nname: undo-test\ndescription: Undo test fixture\n---\nOriginal instructions.\n"
		entries := []unpackNamesEntry{{name: "SKILL.md", kind: tar.TypeReg, body: content}}
		archive, wantMeta := unpackNamesArchive(t, entries)
		parent, target, marker, before := unpackNamesParent(t)

		gotMeta, err := UnpackBeforeImage(bytes.NewReader(archive), target)
		if err != nil {
			t.Fatalf("valid single-file before-image refused: %v", err)
		}
		if gotMeta != wantMeta {
			t.Errorf("unpacked metadata = %#v, want exact fixture metadata %#v", gotMeta, wantMeta)
		}
		// The fixture parent and marker use the same requested 0700/0644
		// modes as D3-13. Their observed modes also account for Windows'
		// permission representation, without consulting the unpack result.
		wantTree := make(map[string]unpackNamesTreeEntry, len(before)+2)
		for name, entry := range before {
			wantTree[name] = entry
		}
		wantTree["target"] = unpackNamesTreeEntry{mode: before["."].mode}
		wantTree["target/SKILL.md"] = unpackNamesTreeEntry{mode: before["marker.txt"].mode, body: content}
		unpackNamesAssertTree(t, parent, wantTree)
		unpackNamesAssertMarker(t, marker)
	})
}

// D3-13 requires regular-file entries and the authoring path contract of
// validateRelPath; skills-spec-r15.md §7.2 requires portable, contained
// authoring names. CA ruling 219 permits caller-owned scratch on refusal:
// only the target folder and earlier valid entries may remain; the refused
// entry is not created and everything outside the target stays unchanged.
// The ordered case checks state AFTER return, not absence of transient I/O.
func TestUnpackBeforeImageRefusalsLeaveParentUnchanged(t *testing.T) {
	const content = "original file bytes\n"
	regular := func(name string) unpackNamesEntry {
		return unpackNamesEntry{name: name, kind: tar.TypeReg, body: content}
	}
	cases := []struct {
		name    string
		entries []unpackNamesEntry
	}{
		{"valid_then_parent_escape", []unpackNamesEntry{regular("SKILL.md"), regular("../x")}},
		{"parent_escape", []unpackNamesEntry{regular("../x")}},
		{"embedded_parent_escape", []unpackNamesEntry{regular("a/../../x")}},
		{"absolute_name", []unpackNamesEntry{regular("/abs/x")}},
		{"drive_letter_name", []unpackNamesEntry{regular(`C:\x`)}},
		{"control_character", []unpackNamesEntry{regular("a/\x01x")}},
		{"empty_name", []unpackNamesEntry{regular("")}},
		{"dot_leading_component", []unpackNamesEntry{regular("a/.hidden/x")}},
		{"symbolic_link", []unpackNamesEntry{{name: "link", kind: tar.TypeSymlink, linkname: "marker.txt"}}},
		{"hard_link", []unpackNamesEntry{{name: "link", kind: tar.TypeLink, linkname: "marker.txt"}}},
		{"directory", []unpackNamesEntry{{name: "folder", kind: tar.TypeDir}}},
		{"duplicate_name", []unpackNamesEntry{regular("SKILL.md"), regular("SKILL.md")}},
		{"case_fold_duplicate", []unpackNamesEntry{regular("SKILL.md"), regular("skill.md")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unpackNamesAssertRefusal(t, tc.entries)
		})
	}
}

// Kept separate as the OM-2 brief requires for a baseline-accepted name.
// §7.2 and validateRelPath's contract require Windows-safe components on
// EVERY platform; accepting this as a literal Unix filename violates that
// contract even though it does not traverse a Unix directory separator.
func TestUnpackBeforeImageRejectsBackslashSeparatorBeforeWriting(t *testing.T) {
	t.Run("backslash_separator", func(t *testing.T) {
		unpackNamesAssertRefusal(t, []unpackNamesEntry{{
			name: `a\..\b`, kind: tar.TypeReg, body: "original file bytes\n",
		}})
	})
	t.Run("backslash_without_dots", func(t *testing.T) {
		unpackNamesAssertRefusal(t, []unpackNamesEntry{{
			name: `a\b`, kind: tar.TypeReg, body: "original file bytes\n",
		}})
	})
}

// D3-13 requires .meta first. Valid JSON under the wrong entry name keeps
// the name check independent of JSON parsing and content-revision checks.
func TestUnpackBeforeImageRejectsMissingMetaFirst(t *testing.T) {
	t.Run("missing_meta", func(t *testing.T) {
		raw, err := json.Marshal(BeforeImageMeta{
			Generation: "missing-meta-test-generation", Revision: PackageRevision(nil),
		})
		if err != nil {
			t.Fatalf("encode wrong-name metadata fixture: %v", err)
		}
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		if headerErr := tw.WriteHeader(&tar.Header{
			Name: "SKILL.md", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(raw)),
		}); headerErr != nil {
			t.Fatalf("encode first SKILL.md header without .meta: %v", headerErr)
		}
		if _, writeErr := tw.Write(raw); writeErr != nil {
			t.Fatalf("encode first SKILL.md body without .meta: %v", writeErr)
		}
		if closeErr := tw.Close(); closeErr != nil {
			t.Fatalf("finish archive without .meta: %v", closeErr)
		}
		tr := tar.NewReader(bytes.NewReader(buf.Bytes()))
		hdr, err := tr.Next()
		if err != nil {
			t.Fatalf("decode first fixture header without .meta: %v", err)
		}
		if hdr.Name != "SKILL.md" || hdr.Typeflag != tar.TypeReg || hdr.Size != int64(len(raw)) {
			t.Fatalf("first header = %#v, want regular SKILL.md with %d bytes", hdr, len(raw))
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("decode first fixture body without .meta: %v", err)
		}
		if !bytes.Equal(body, raw) {
			t.Fatalf("first fixture body = %q, want exact metadata bytes %q", body, raw)
		}
		if _, tarErr := tr.Next(); !errors.Is(tarErr, io.EOF) {
			t.Fatalf("fixture end = %v, want EOF proving no .meta or other entry", tarErr)
		}
		parent, target, marker, before := unpackNamesParent(t)
		_, err = UnpackBeforeImage(bytes.NewReader(buf.Bytes()), target)
		if !errors.Is(err, ErrBeforeImageCorrupt) {
			t.Errorf("first entry SKILL.md without .meta: error = %v, want refusal wrapping ErrBeforeImageCorrupt", err)
		} else {
			t.Logf("missing-meta refusal sentinel verified: %v", err)
		}
		unpackNamesAssertRefusalTree(t, parent, before, nil)
		unpackNamesAssertMarker(t, marker)
	})
}

func unpackNamesAssertRefusal(t *testing.T, entries []unpackNamesEntry) {
	t.Helper()
	archive, _ := unpackNamesArchive(t, entries)
	parent, target, marker, before := unpackNamesParent(t)

	_, err := UnpackBeforeImage(bytes.NewReader(archive), target)
	if !errors.Is(err, ErrBeforeImageCorrupt) {
		t.Errorf("entries %#v: error = %v, want refusal wrapping ErrBeforeImageCorrupt", entries, err)
	} else {
		t.Logf("refusal sentinel verified for entries %#v: %v", entries, err)
	}
	// Keep checking state even when the error assertion fails: a generic
	// I/O error must not conceal a write outside target.
	unpackNamesAssertRefusalTree(t, parent, before, entries)
	unpackNamesAssertMarker(t, marker)
}

type unpackNamesEntry struct {
	name     string
	kind     byte
	body     string
	linkname string
}

// PackageRevision is used only to encode a well-formed .meta fixture, not
// as the refusal oracle. For non-regular cases it describes the ordinary
// empty file a missing type check could incorrectly write, so revision
// verification cannot by itself mask that missing check.
func unpackNamesArchive(t *testing.T, entries []unpackNamesEntry) ([]byte, BeforeImageMeta) {
	t.Helper()
	files := make([]PackageSkillFile, 0, len(entries))
	for _, entry := range entries {
		sum := sha256.Sum256([]byte(entry.body))
		files = append(files, PackageSkillFile{
			Path: entry.name, Size: int64(len(entry.body)), SHA256: hex.EncodeToString(sum[:]),
		})
	}
	meta := BeforeImageMeta{Generation: "undo-name-test-generation", Revision: PackageRevision(files)}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("encode before-image metadata fixture: %v", err)
	}
	all := make([]unpackNamesEntry, 0, len(entries)+1)
	all = append(all, unpackNamesEntry{name: ".meta", kind: tar.TypeReg, body: string(raw)})
	all = append(all, entries...)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, entry := range all {
		if err := tw.WriteHeader(&tar.Header{
			Name: entry.name, Typeflag: entry.kind, Linkname: entry.linkname,
			Mode: 0o644, Size: int64(len(entry.body)),
		}); err != nil {
			t.Fatalf("encode tar fixture header %q (type %d): %v", entry.name, entry.kind, err)
		}
		if _, err := tw.Write([]byte(entry.body)); err != nil {
			t.Fatalf("encode tar fixture body %q: %v", entry.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("finish before-image tar fixture: %v", err)
	}
	archive := buf.Bytes()
	// Test the instrument: tar encoding/decoding must preserve the exact
	// requested name, type, link text and bytes, including the empty name.
	// A decoder-level rejection would not prove the app's guard executed.
	tr := tar.NewReader(bytes.NewReader(archive))
	for i, entry := range all {
		hdr, err := tr.Next()
		if err != nil {
			t.Fatalf("read fixture header %d (%q) before invoking unpack: %v", i, entry.name, err)
		}
		if hdr.Name != entry.name || hdr.Typeflag != entry.kind || hdr.Linkname != entry.linkname {
			t.Fatalf("fixture header %d = %#v, want name %q/type %d/link %q", i, hdr, entry.name, entry.kind, entry.linkname)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read fixture body %q: %v", entry.name, err)
		}
		if string(body) != entry.body {
			t.Fatalf("fixture body %q = %q, want %q", entry.name, body, entry.body)
		}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("fixture end = %v, want exactly EOF after %d entries", err, len(all))
	}
	return archive, meta
}

const unpackNamesMarker = "parent marker must remain byte-for-byte unchanged\n"

func unpackNamesParent(t *testing.T) (parent, target, marker string, before map[string]unpackNamesTreeEntry) {
	t.Helper()
	// NO-DELETE: os.MkdirTemp intentionally has no cleanup registration.
	// Preserve each case's evidence rather than using t.TempDir cleanup.
	parent, err := os.MkdirTemp("", "unpack-before-image-names-")
	if err != nil {
		t.Fatalf("create private fixture parent: %v", err)
	}
	t.Logf("preserved fixture parent: %s", parent)
	marker = filepath.Join(parent, "marker.txt")
	if err := os.WriteFile(marker, []byte(unpackNamesMarker), 0o644); err != nil {
		t.Fatalf("create parent marker: %v", err)
	}
	if err := os.Chmod(marker, 0o644); err != nil {
		t.Fatalf("set parent marker mode: %v", err)
	}
	before = unpackNamesSnapshot(t, parent)
	if len(before) != 2 || before["marker.txt"].body != unpackNamesMarker || !before["."].mode.IsDir() {
		t.Fatalf("snapshot instrument missed known fixture entries: %#v", before)
	}
	return parent, filepath.Join(parent, "target"), marker, before
}

type unpackNamesTreeEntry struct {
	mode     fs.FileMode
	body     string
	linkname string
}

func unpackNamesSnapshot(t *testing.T, parent string) map[string]unpackNamesTreeEntry {
	t.Helper()
	tree := make(map[string]unpackNamesTreeEntry)
	err := filepath.WalkDir(parent, func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(parent, name)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := unpackNamesTreeEntry{mode: info.Mode()}
		switch {
		case info.Mode().IsRegular():
			data, readErr := os.ReadFile(name)
			if readErr != nil {
				return readErr
			}
			entry.body = string(data)
		case info.Mode()&os.ModeSymlink != 0:
			entry.linkname, err = os.Readlink(name)
			if err != nil {
				return err
			}
		}
		tree[filepath.ToSlash(rel)] = entry
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot entire parent tree %q: %v", parent, err)
	}
	return tree
}

// CA ruling 219: the complete parent tree may differ only by caller-owned
// scratch, containing at most the earlier valid entries, never the refused
// entry. A duplicate may leave the first file at that name, with its exact
// original bytes and mode. No other observed entry becomes an expectation.
func unpackNamesAssertRefusalTree(t *testing.T, parent string, before map[string]unpackNamesTreeEntry, entries []unpackNamesEntry) {
	t.Helper()
	got := unpackNamesSnapshot(t, parent)
	want := make(map[string]unpackNamesTreeEntry, len(before)+len(entries))
	for name, entry := range before {
		want[name] = entry
	}
	if _, exists := got["target"]; exists {
		want["target"] = unpackNamesTreeEntry{mode: before["."].mode}
		// Scratch and each earlier valid file are optional after refusal;
		// their permitted values come only from the original fixtures.
		for i := 0; i+1 < len(entries); i++ {
			entry := entries[i]
			name := "target/" + entry.name
			if _, exists := got[name]; exists {
				want[name] = unpackNamesTreeEntry{mode: before["marker.txt"].mode, body: entry.body}
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("refusal changed parent beyond allowed scratch: got %#v; want %#v", got, want)
	}
}

func unpackNamesAssertTree(t *testing.T, parent string, want map[string]unpackNamesTreeEntry) {
	t.Helper()
	got := unpackNamesSnapshot(t, parent)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parent tree changed: got %#v; want %#v", got, want)
	}
}

func unpackNamesAssertMarker(t *testing.T, marker string) {
	t.Helper()
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Errorf("read unchanged parent marker: %v", err)
	} else if string(got) != unpackNamesMarker {
		t.Errorf("parent marker changed: got %q; want %q", got, unpackNamesMarker)
	}
}
