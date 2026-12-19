package omnpkg_test

// base_safe_name_test.go — BASE-16, Dataset DBASE-6 (epic #1094 landing 1,
// base S16): the one refused-name list every kind and the extraction use.
// Oracle: the DBASE-6 classes of spec-base.md, never read off the code.

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestBaseSafeFileName(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"", "empty"},
		{"/etc", "absolute"},
		{"a/", "trailing_slash"},
		{"a/b", "separator"},
		{".", "dot_segment"},
		{"..", "dot_segment"},
		{`a\b`, "backslash"},
		{"a\x00b", "control_char"},
		{"a\nb", "control_char"},
		{"a\x7fb", "control_char"},
		{"C:x", "colon"}, // a single name: any colon (CA ruling 32)
		{"a:b", "colon"},
		{"notes.", "trailing_dot_or_space"},
		{"notes ", "trailing_dot_or_space"},
		{"CON", "reserved_name"},
		{"con.txt", "reserved_name"},
		{"Lpt9.md", "reserved_name"},
		{"aux ", "trailing_dot_or_space"},
	} {
		ok, reason := omnpkg.SafeFileName(tc.name)
		require.False(t, ok, "%q must be refused", tc.name)
		require.Equal(t, tc.reason, reason, "%q", tc.name)
	}
	for _, name := range []string{"notes.md", "Ünïcödé 名前.txt", ".hidden", "console.md", "COM10", "a..b", "a b"} {
		ok, reason := omnpkg.SafeFileName(name)
		require.True(t, ok, "%q must be accepted (reason %q)", name, reason)
		require.Empty(t, reason)
	}
}

func TestBaseSafePackagePath(t *testing.T) {
	for _, tc := range []struct{ path, reason string }{
		{"", "empty"},
		{"/omnipus/a", "absolute"},
		{"omnipus//a", "empty_segment"},
		{"omnipus/a/", "trailing_slash"},
		{`omnipus\a`, "backslash"},
		{"C:x/a", "drive_letter"},
		{"C:x", "drive_letter"},  // the whole path starts with a drive (DS-14)
		{"omnipus/a:b", "colon"}, // DS-09
		{"omnipus/C:x", "colon"}, // a later segment is a single name (CA ruling 32)
		{"omnipus/../a", "dot_segment"},
		{"omnipus/./a", "dot_segment"},
		{"omnipus/ab:c", "colon"},
		{"omnipus/NUL.txt", "reserved_name"},
		{"omnipus/a.", "trailing_dot_or_space"},
		{"omnipus/a\x00", "control_char"},
	} {
		ok, reason := omnpkg.SafePackagePath(tc.path)
		require.False(t, ok, "%q must be refused", tc.path)
		require.Equal(t, tc.reason, reason, "%q", tc.path)
	}
	for _, p := range []string{"omnipus/skills/notes/SKILL.md", "omnipus/workspaces/w1/files/.hidden/Ünï.txt", "a"} {
		ok, reason := omnpkg.SafePackagePath(p)
		require.True(t, ok, "%q must be accepted (reason %q)", p, reason)
	}
}
