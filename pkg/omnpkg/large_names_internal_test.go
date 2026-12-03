package omnpkg

// LJT-15 (spec-large-files-jobs.md LJ-15, dataset DLJ-2 rows 1 to 14, and
// base BASE-S-19): every refused name gives its reason; the accepted
// controls pass. The check runs through checkEntryName, the one seam the
// extraction calls; once BE1's SafePackagePath exists (CA F6) the seam calls
// it and this test proves that function instead. Expected reasons come from
// the spec's table, not from the implementation.

import "testing"

func TestLJNamesRefusedWithReason(t *testing.T) {
	cases := []struct {
		row    string
		name   string
		isDir  bool
		reason string
	}{
		{"1 absolute", "/etc/x", false, "absolute"},
		{"2 dot-dot", "a/../../x", false, "dot_segment"},
		{"3 dot folder", "./", true, "dot_segment"},
		{"4 empty segment", "a//b", false, "empty_segment"}, // CA ruling 3 Dec 17:25Z
		{"5 file with trailing slash", "omnipus/agents/a/x/", false, "trailing_slash"},
		{"6 backslash", `omnipus\agents\a`, false, "backslash"},
		{"7 NUL", "omnipus/a\x00b", false, "control_char"},
		{"8 escape U+001B", "omnipus/a\x1bb", false, "control_char"},
		{"8b DEL U+007F", "omnipus/a\x7fb", false, "control_char"},
		{"9 colon", "omnipus/a:b", false, "colon"},
		{"10 CON", "omnipus/CON", false, "reserved_name"},
		{"11 com1.txt", "omnipus/com1.txt", false, "reserved_name"},
		{"11b lpt9 lower case with two extensions", "omnipus/lpt9.tar.gz", false, "reserved_name"},
		{"11c aux folder", "omnipus/Aux/", true, "reserved_name"},
		{"12 trailing dot", "omnipus/x.", false, "trailing_dot_or_space"},
		{"13 trailing space", "omnipus/x ", false, "trailing_dot_or_space"},
		{"14 drive letter", "C:x", false, "drive_letter"},
		{"empty name", "", false, "empty"}, // as BE1 SafePackagePath (NameReasonEmpty)
		// BASE-S-19 rows.
		{"base colon", "omnipus/skills/a/b:c.md", false, "colon"},
		{"base reserved", "omnipus/skills/a/CON.md", false, "reserved_name"},
		{"base trailing dot", "omnipus/skills/a/x.", false, "trailing_dot_or_space"},
		{"base dot segment", "omnipus/skills/../x", false, "dot_segment"},
	}
	for _, c := range cases {
		t.Run(c.row, func(t *testing.T) {
			ok, reason := checkEntryName(c.name, c.isDir)
			if ok {
				t.Fatalf("%q accepted, want refused with %s", c.name, c.reason)
			}
			if reason != c.reason {
				t.Fatalf("%q: reason %q, want %q", c.name, reason, c.reason)
			}
		})
	}
}

func TestLJNamesAcceptedControls(t *testing.T) {
	cases := []struct {
		name  string
		isDir bool
	}{
		{"omnipus/agents/5f0c1a2b/SOUL.md", false},
		{"omnipus/skills/a/b.md", false},
		{"omnipus/agents/a/", true},
		{"omnipus/com10.txt", false},     // COM10 is not reserved
		{"omnipus/CONSOLE.md", false},    // only the whole stem is reserved
		{"omnipus/conx", false},          // prefix of a reserved word
		{"omnipus/.hidden", false},       // a leading dot is allowed
		{"omnipus/a.b.c", false},         // inner dots are allowed
		{"omnipus/café/notes.md", false}, // non-ASCII is allowed
		{"omnipus/a b/c", false},         // an inner space is allowed
	}
	for _, c := range cases {
		if ok, reason := checkEntryName(c.name, c.isDir); !ok {
			t.Errorf("%q refused with %q, want accepted", c.name, reason)
		}
	}
}
