package omnpkg_test

// LJT-16 (canonical part), spec-large-files-jobs.md LJ-16 and DLJ-2 row 16:
// the canonical key is NFC plus full case folding; ClashSet refuses a second
// entry with the same key (case_or_unicode_clash) and a file that is also a
// folder (file_directory_conflict). Pairs and controls come from the spec.

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestLJCanonicalKeyPairs(t *testing.T) {
	same := []struct{ row, a, b string }{
		{"case", "Notes.md", "notes.md"},
		{"NFC vs NFD", "café", "café"},
		{"sharp s full folding", "Straße", "STRASSE"},
		{"Kelvin sign", "K", "K"},
		{"path with folders", "Omnipus/Agents/X", "omnipus/agents/x"},
	}
	for _, c := range same {
		if omnpkg.CanonicalKey(c.a) != omnpkg.CanonicalKey(c.b) {
			t.Errorf("%s: %q and %q must share a key (%q vs %q)", c.row, c.a, c.b,
				omnpkg.CanonicalKey(c.a), omnpkg.CanonicalKey(c.b))
		}
	}
	differ := []struct{ row, a, b string }{
		{"accent control", "café", "cafe"},
		{"K vs k with acute", "K", "ḱ"},
		{"different names", "a", "b"},
		{"folder boundary", "ab/c", "a/bc"},
	}
	for _, c := range differ {
		if omnpkg.CanonicalKey(c.a) == omnpkg.CanonicalKey(c.b) {
			t.Errorf("%s: %q and %q must not share a key", c.row, c.a, c.b)
		}
	}
}

type ljAdd struct {
	name  string
	isDir bool
}

func ljAddAll(set *omnpkg.ClashSet, adds []ljAdd) (int, error) {
	for i, a := range adds {
		if err := set.Add(a.name, a.isDir); err != nil {
			return i, err
		}
	}
	return -1, nil
}

func TestLJCanonicalClashSet(t *testing.T) {
	refused := []struct {
		row    string
		adds   []ljAdd
		code   string
		reason string
	}{
		{"15 case clash", []ljAdd{{"o/a/Notes.md", false}, {"o/a/notes.md", false}}, "unsafe_path", "case_or_unicode_clash"},
		{"16 NFC/NFD", []ljAdd{{"o/café", false}, {"o/café", false}}, "unsafe_path", "case_or_unicode_clash"},
		{"16 sharp s", []ljAdd{{"o/Straße", false}, {"o/STRASSE", false}}, "unsafe_path", "case_or_unicode_clash"},
		{"16 Kelvin", []ljAdd{{"o/K", false}, {"o/K", false}}, "unsafe_path", "case_or_unicode_clash"},
		{"17 file then file under it", []ljAdd{{"o/x", false}, {"o/x/y", false}}, "unsafe_path", "file_directory_conflict"},
		{"17 file under, then the file", []ljAdd{{"o/x/y", false}, {"o/x", false}}, "unsafe_path", "file_directory_conflict"},
		{"17 case-folded folder vs file", []ljAdd{{"o/X", false}, {"o/x/y", false}}, "unsafe_path", "file_directory_conflict"},
		{"18 folder then file", []ljAdd{{"o/x/", true}, {"o/x", false}}, "unsafe_path", "file_directory_conflict"},
		{"18 file then folder", []ljAdd{{"o/x", false}, {"o/x/", true}}, "unsafe_path", "file_directory_conflict"},
		{"folders differing by case", []ljAdd{{"o/A/one", false}, {"o/a/two", false}}, "unsafe_path", "case_or_unicode_clash"},
		{"explicit folders differing by case", []ljAdd{{"o/A/", true}, {"o/a/", true}}, "unsafe_path", "case_or_unicode_clash"},
		// The landed reader refuses an exact repeat as unsafe_entry_type
		// "duplicate path" (archive_universal_checks_test); kept.
		{"exact duplicate file", []ljAdd{{"o/a", false}, {"o/a", false}}, "unsafe_entry_type", "duplicate path"},
		{"exact duplicate folder", []ljAdd{{"o/a/", true}, {"o/a/", true}}, "unsafe_entry_type", "duplicate path"},
	}
	for _, c := range refused {
		t.Run(c.row, func(t *testing.T) {
			at, err := ljAddAll(omnpkg.NewClashSet(), c.adds)
			if err == nil {
				t.Fatalf("accepted, want %s/%s", c.code, c.reason)
			}
			if at != len(c.adds)-1 {
				t.Fatalf("refused at entry %d, want the second of the pair (%d)", at, len(c.adds)-1)
			}
			pe := ljPackageError(t, err, c.code)
			if pe.Detail["reason"] != c.reason {
				t.Fatalf("reason %q, want %q", pe.Detail["reason"], c.reason)
			}
			if pe.Detail["file"] != c.adds[len(c.adds)-1].name {
				t.Fatalf("details.file %q, want the second entry %q", pe.Detail["file"], c.adds[len(c.adds)-1].name)
			}
		})
	}

	accepted := [][]ljAdd{
		{{"o/a/one", false}, {"o/a/two", false}, {"o/a/", true}}, // same folder, same spelling
		{{"o/a/", true}, {"o/a/b", false}},                       // explicit folder, then a file in it
		{{"o/café", false}, {"o/cafe", false}},                   // accent control
		{{"o/K", false}, {"o/ḱ", false}},                        // K vs k + combining acute
		{{"o/A1/Notes.md", false}, {"o/B2/notes.md", false}},     // same file name in different folders
		{{"o/ab", false}, {"o/a/b", false}},                      // not a folder prefix
	}
	for i, adds := range accepted {
		if at, err := ljAddAll(omnpkg.NewClashSet(), adds); err != nil {
			t.Errorf("control %d refused at entry %d: %v", i, at, err)
		}
	}
}
