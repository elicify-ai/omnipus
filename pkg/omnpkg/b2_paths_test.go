package omnpkg_test

import (
	"archive/tar"
	"bytes"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B2-S-033, D2 rows 1–14. Valid controls are whole valid v1 bundles, not
// malformed archives that merely happen to miss the unsafe-name check.
func TestB2PathsUnsafeNames(t *testing.T) {
	cases := []struct{ name, path, reason string }{
		{"D2_01_absolute", "/etc/x", "absolute"},
		{"D2_02_parent", "omnipus/agents/a/../../x", "dot_segment"},
		{"D2_03_dot", "omnipus/./agents/a/SOUL.md", "dot_segment"},
		{"D2_04_empty", "omnipus//agents/a/SOUL.md", "dot_segment"},
		{"D2_05_slash", "omnipus/agents/a/SOUL.md/", "trailing_slash"},
		{"D2_06_backslash", `omnipus\agents\a\SOUL.md`, "backslash"},
		{"D2_08_escape", "omnipus/agents/a/\x1b.txt", "control_char"},
		{"D2_09_colon", "omnipus/agents/a/SOUL.md:x", "colon"},
		{"D2_10_reserved", "omnipus/agents/CON/agent.json", "reserved_name"},
		{"D2_11_reserved_extension", "omnipus/agents/a/com1.txt", "reserved_name"},
		{"D2_12_dot_suffix", "omnipus/agents/a./agent.json", "trailing_dot_or_space"},
		{"D2_13_space_suffix", "omnipus/agents/a /agent.json", "trailing_dot_or_space"},
		{"D2_14_drive", "C:x/agent.json", "drive_letter"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries, doc := b2ArchiveParts(t, 1, 1)
			_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			require.NoError(t, err, "D2 accepted control")
			entries = append(entries, tarEntry{Name: tc.path})
			_, err = omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			b2WantError(t, err, "unsafe_path", map[string]string{"file": tc.path, "reason": tc.reason})
		})
	}
	t.Run("D2_07_NUL_direct_name_guard", func(t *testing.T) {
		// archive/tar rejects embedded NUL at fixture creation; exercise the name
		// predicate directly rather than crediting a fixture-builder error as RED.
		require.False(t, omnpkg.UnsafeEntryPath("omnipus/agents/a/SOUL.md"))
		require.True(t, omnpkg.UnsafeEntryPath("omnipus/agents/a/\x00x"), "D2 row 7")
	})
}

// B2-S-034: archive-wide immediate refusal must beat deferred unlisted-file
// refusal, including when neither member of the colliding pair is listed.
func TestB2PathsCanonicalClashes(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, reason string
		directory                   bool
	}{
		{"D2_15_case", "omnipus/agents/b2-agent-00/SOUL.md", "omnipus/agents/b2-agent-00/soul.md", "case_or_unicode_clash", false},
		{"D2_16b_NFC_NFD", "omnipus/x/caf\u00e9", "omnipus/x/cafe\u0301", "case_or_unicode_clash", false},
		{"D2_17_file_prefix", "omnipus/agents/a/x", "omnipus/agents/a/x/y", "file_directory_conflict", false},
		{"D2_18_directory_file", "omnipus/agents/a/x/", "omnipus/agents/a/x", "file_directory_conflict", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries, doc := b2ArchiveParts(t, 1, 1)
			_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			require.NoError(t, err)
			if tc.name != "D2_15_case" {
				flag := byte(tar.TypeReg)
				if tc.directory {
					flag = tar.TypeDir
				}
				entries = append(entries, tarEntry{Name: tc.first, Typeflag: flag})
			}
			entries = append(entries, tarEntry{Name: tc.second})
			_, err = omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			b2WantError(t, err, "unsafe_path", map[string]string{"file": tc.second, "reason": tc.reason})
		})
	}
}

// B2-S-035 is a guard for landed behaviour; no claim that it is new RED.
func TestB2PathsEntryTypes(t *testing.T) {
	for _, tc := range []struct {
		name string
		flag byte
	}{
		{"symlink", tar.TypeSymlink}, {"hardlink", tar.TypeLink}, {"fifo", tar.TypeFifo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries, doc := b2ArchiveParts(t, 1, 1)
			_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			require.NoError(t, err)
			entries = append(entries, tarEntry{Name: "omnipus/agents/a/linked", Typeflag: tc.flag, Linkname: "outside"})
			_, err = omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			b2WantError(t, err, "unsafe_entry_type", nil)
		})
	}
}
