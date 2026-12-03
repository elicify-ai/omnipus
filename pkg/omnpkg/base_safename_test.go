package omnpkg_test

// BASE-T16 — one safe-file-name check (spec-base.md BASE-16, S16, scenario
// BASE-S-19, dataset DBASE-6). Oracles: S16's signatures
// (SafeFileName(name) (ok bool, reason string); SafePackagePath(p)
// (ok bool, reason string), each segment through SafeFileName) and the ADR
// D-E3.4 refused-name classes DBASE-6 lists. The spec names exact reasons for
// four classes (BASE-S-19: colon, reserved_name, trailing_dot_or_space,
// dot_segment); the remaining classes are asserted as refused with a
// non-empty reason — the spec fixes the refusal, not every token.

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestBaseSafeFileName(t *testing.T) {
	t.Run("ordinary_names_accepted", func(t *testing.T) {
		// DBASE-6: ordinary names, Unicode letters and names starting with a
		// dot are accepted (hidden-name handling is the caller's).
		for _, name := range []string{"notes", "My Skill 2.md", "Résumé.md", ".hidden", "a-b_c.tar.gz"} {
			ok, reason := omnpkg.SafeFileName(name)
			require.True(t, ok, "%q must be accepted (reason %q)", name, reason)
			require.Empty(t, reason, "an accepted name carries no reason")
		}
	})

	t.Run("refused_classes_with_frozen_reasons", func(t *testing.T) {
		// BASE-S-19 names these reason tokens exactly.
		cases := []struct{ name, reason string }{
			{"b:c.md", "colon"},
			{"b:c", "colon"},
			{"CON", "reserved_name"},
			{"con", "reserved_name"},
			{"con.txt", "reserved_name"},
			{"COM1", "reserved_name"},
			{"lpt9", "reserved_name"},
			{"NUL", "reserved_name"},
			{"x.", "trailing_dot_or_space"},
			{"x ", "trailing_dot_or_space"},
		}
		for _, c := range cases {
			ok, reason := omnpkg.SafeFileName(c.name)
			require.False(t, ok, "%q must be refused", c.name)
			require.Equal(t, c.reason, reason, "%q: the frozen reason token", c.name)
		}
	})

	t.Run("refused_classes_with_a_reason", func(t *testing.T) {
		// DBASE-6 classes the spec refuses without naming the token: empty,
		// NUL and other control characters, backslash.
		for _, name := range []string{"", "a\x00b", "a\x01b", "a\\b"} {
			ok, reason := omnpkg.SafeFileName(name)
			require.False(t, ok, "%q must be refused", name)
			require.NotEmpty(t, reason, "%q: a refusal carries its reason", name)
		}
	})
}

func TestBaseSafePackagePath(t *testing.T) {
	t.Run("accepted_paths", func(t *testing.T) {
		// BASE-S-19 row 1.
		ok, reason := omnpkg.SafePackagePath("omnipus/skills/a/b.md")
		require.True(t, ok, "the spec's accepted path must pass (reason %q)", reason)
		require.Empty(t, reason)
	})

	t.Run("frozen_reasons", func(t *testing.T) {
		cases := []struct{ path, reason string }{
			{"omnipus/skills/a/b:c.md", "colon"},
			{"omnipus/skills/a/CON.md", "reserved_name"},
			{"omnipus/skills/a/x.", "trailing_dot_or_space"},
			{"omnipus/skills/../x", "dot_segment"},
			{"omnipus/skills/./x", "dot_segment"},
		}
		for _, c := range cases {
			ok, reason := omnpkg.SafePackagePath(c.path)
			require.False(t, ok, "%q must be refused", c.path)
			require.Equal(t, c.reason, reason, "%q: the frozen reason token", c.path)
		}
	})

	t.Run("path_level_classes_refused", func(t *testing.T) {
		// DBASE-6: absolute, empty segment, trailing "/", backslash, NUL.
		for _, p := range []string{
			"/etc/passwd",
			"omnipus//skills/x",
			"omnipus/skills/",
			`omnipus\skills\x`,
			"omnipus/skills/\x00x",
		} {
			ok, reason := omnpkg.SafePackagePath(p)
			require.False(t, ok, "%q must be refused", p)
			require.NotEmpty(t, reason, "%q: a refusal carries its reason", p)
		}
	})

	t.Run("every_segment_is_checked", func(t *testing.T) {
		// S16: each segment goes through SafeFileName — a reserved name deep
		// in the path is refused, not only the last one.
		ok, reason := omnpkg.SafePackagePath("omnipus/CON/x.md")
		require.False(t, ok, "a middle segment is checked too")
		require.Equal(t, "reserved_name", reason)
	})

	t.Run("no_second_copy_of_the_refused_name_list", func(t *testing.T) {
		// BASE-16: no other function carries the refused-name list. The two
		// entry points agree on every class: whatever one refuses, the other
		// refuses when it appears as a segment.
		for _, name := range []string{"CON", "b:c", "x.", "..", "a\x00b"} {
			_, nameReason := omnpkg.SafeFileName(name)
			_, pathReason := omnpkg.SafePackagePath("p/" + name + "/f.md")
			if name == ".." {
				require.Equal(t, "dot_segment", pathReason, "the parent segment is a path-level rule")
				continue
			}
			require.NotEmpty(t, nameReason, "%q refused by SafeFileName", name)
			require.NotEmpty(t, pathReason, "%q refused by SafePackagePath as a segment", name)
			require.True(t, strings.Contains(pathReason, nameReason) || strings.Contains(nameReason, pathReason) || nameReason == pathReason,
				"the segment reason and the name reason agree for %q (%q vs %q)", name, nameReason, pathReason)
		}
	})
}
