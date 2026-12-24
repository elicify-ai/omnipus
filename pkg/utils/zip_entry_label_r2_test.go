package utils

// #1963 backend tests round 2 (test author lane, GLM). These pin the two
// pkg/utils behaviors the checker's report (checker-be-code-report-v1.md
// sections 4 and 6) named as the root of rows 3 and F1:
//
//   - entryLabel's bound: an error text carries at most the normalized first
//     200 bytes of an entry name plus "...", valid UTF-8, never the full
//     overlong suffix. Symlink entries are rejected before any disk write, so
//     the boundary rows are filesystem-independent.
//     Mutant: changing maxEntryLabelBytes (or dropping its ToValidUTF8) moves
//     or breaks the cut this test pins.
//
//   - F1 (RED on this head): with strict ZIP-path checking
//     (GODEBUG=zipinsecurepath=0), a traversal archive is the ARCHIVE's fault
//     and must be classified ErrZipRejected with the offending entry kept —
//     the same family as every other archive-originated refusal. Today
//     zip.OpenReader returns "zip: insecure file path", isCorruptZip does not
//     know it, and the raw error escapes with the entry name lost.
//     archive/zip reads the setting dynamically (godebug.New in the pinned
//     toolchain, whose own zip tests drive it with t.Setenv), so the
//     in-process change takes effect.

import (
	"archive/zip"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExtractZipFileWithLimitsEntryLabelIsBounded pins the 200-byte label cut
// through a rule that fires before any disk write (symlink rejection).
func TestExtractZipFileWithLimitsEntryLabelIsBounded(t *testing.T) {
	const cut = 200
	for _, tc := range []struct {
		name      string
		entryName string
		label     string
		full      bool
	}{
		{name: "ascii_199_full_label", entryName: strings.Repeat("a", 199), label: strings.Repeat("a", 199), full: true},
		{name: "ascii_200_full_label", entryName: strings.Repeat("a", 200), label: strings.Repeat("a", 200), full: true},
		{name: "ascii_201_cut_at_200", entryName: strings.Repeat("a", 201), label: strings.Repeat("a", cut) + "...", full: false},
		// Byte 200 lands inside a 4-byte emoji: the cut drops the partial
		// byte and the label stays valid UTF-8.
		{name: "multibyte_cut_at_200", entryName: strings.Repeat("a", 199) + "\U0001F3AFtail", label: strings.Repeat("a", 199) + "...", full: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "1573r2-label.zip")
			f, err := os.Create(archive)
			require.NoError(t, err)
			zw := zip.NewWriter(f)
			h := &zip.FileHeader{Name: tc.entryName, Method: zip.Deflate}
			h.SetMode(fs.ModeSymlink | 0o777)
			w, createErr := zw.CreateHeader(h)
			require.NoError(t, createErr)
			_, writeErr := w.Write([]byte("/etc/1573r2-label-target"))
			require.NoError(t, writeErr)
			require.NoError(t, zw.Close())
			require.NoError(t, f.Close())

			err = ExtractZipFileWithLimits(archive, t.TempDir(), ZipExtractionLimits{MaxEntries: 8, MaxExpandedBytes: 1 << 20})
			require.Error(t, err, "a symlink entry is always rejected")
			msg := err.Error()
			assert.Contains(t, msg, `"`+tc.label+`"`,
				"the error must carry the bounded entry label inside quotes; got %q", msg)
			assert.True(t, utf8.ValidString(msg),
				"the error must stay valid UTF-8 after the label cut")
			if !tc.full {
				assert.NotContains(t, msg, tc.entryName,
					"the error must not leak the full overlong name")
				assert.NotContains(t, msg, "tail",
					"the error must not leak the name's suffix")
			}
			assert.Contains(t, msg, "symlink", "the error must name the symlink rule")
		})
	}
}

// TestExtractZipFileWithLimitsStrictZipPathIsZipRejected (checker finding F1,
// RED on this head): under GODEBUG=zipinsecurepath=0 the traversal archive's
// open failure must be an ErrZipRejected (the archive's own fault) naming the
// offending entry — not the raw "failed to open ZIP: zip: insecure file path".
func TestExtractZipFileWithLimitsStrictZipPathIsZipRejected(t *testing.T) {
	strict := "zipinsecurepath=0"
	if cur := os.Getenv("GODEBUG"); cur != "" {
		strict = cur + ",zipinsecurepath=0"
	}
	t.Setenv("GODEBUG", strict)

	archive := filepath.Join(t.TempDir(), "1573r2-strict.zip")
	f, err := os.Create(archive)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	h := &zip.FileHeader{Name: "../1573r2-escape.txt", Method: zip.Deflate}
	h.SetMode(0o644)
	w, createErr := zw.CreateHeader(h)
	require.NoError(t, createErr)
	_, writeErr := w.Write([]byte("1573r2-strict-escape-attempt"))
	require.NoError(t, writeErr)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	err = ExtractZipFileWithLimits(archive, t.TempDir(), ZipExtractionLimits{MaxEntries: 8, MaxExpandedBytes: 1 << 20})
	require.Error(t, err, "the traversal archive must not extract")
	require.ErrorIs(t, err, ErrZipRejected,
		"an insecure entry name is the archive's fault and must be an ErrZipRejected, not a raw open error; got %q", err)
	assert.Contains(t, err.Error(), "../1573r2-escape.txt",
		"the rejection must keep the offending entry name")
}
