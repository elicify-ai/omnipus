package skills

// Report8 task4 / WP6 M2 / B3R-03 step1 and D3-13. The writer is the
// process edge: its first write deterministically changes the live file
// AFTER admission and BEFORE the real tar pack walks it. No sleep or
// production-code mutation is used; both the tar and its Close complete.

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type b8R8CaptureWriter struct {
	bytes.Buffer
	first          func() error
	writes, closes int
}

func (w *b8R8CaptureWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 1 && w.first != nil {
		if err := w.first(); err != nil {
			return 0, err
		}
	}
	return w.Buffer.Write(p)
}

func (w *b8R8CaptureWriter) Close() error {
	w.closes++
	return nil
}

func TestB8R8WP6M2_TornBeforeImageReturnsTargetChanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit bool
	}{
		{"changed_during_pack", true},
		{"unchanged_control", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := installForTest(t, root, "notes")
			before, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
			require.NoError(t, err)
			gen, err := ReadGeneration(dir)
			require.NoError(t, err)
			rev, err := ContentRevision(dir)
			require.NoError(t, err)
			after := append(append([]byte(nil), before...), []byte("\nOUTSIDE_EDIT_DURING_PACK\n")...)
			w := &b8R8CaptureWriter{}
			mutations := 0
			w.first = func() error {
				if !tc.edit {
					return nil
				}
				mutations++
				return os.WriteFile(filepath.Join(dir, "SKILL.md"), after, 0o644)
			}
			decisions, creates := 0, 0
			got, captureErr := CaptureForReplace(root, SkillHistoryRoot(root), "notes", func(g, r string) (bool, error) {
				decisions++
				require.Equal(t, gen, g)
				require.Equal(t, rev, r)
				return true, nil
			}, func() (io.WriteCloser, error) {
				creates++
				return w, nil
			})
			require.Equal(t, 1, decisions)
			require.Equal(t, 1, creates, "control: restore admission succeeded; the real pack began")
			require.Positive(t, w.writes)
			require.Equal(t, 1, w.closes, "control: not a writer/Close error masquerading as a torn revision")
			if tc.edit {
				require.Equal(t, 1, mutations)
				require.ErrorIs(t, captureErr, ErrReplaceTargetChanged,
					"WP6 M2: torn before-image must return ErrReplaceTargetChanged from packed != rev")
				require.False(t, got.Captured, "WP6 M2: a torn image must never be accepted as captured")
			} else {
				require.Equal(t, 0, mutations)
				require.NoError(t, captureErr)
				require.True(t, got.Captured)
			}
			require.Equal(t, gen, got.Generation)
			require.Equal(t, rev, got.Revision)

			// Check the actual packed bytes, not a test-owned revision algorithm.
			tr := tar.NewReader(bytes.NewReader(w.Bytes()))
			entries := map[string][]byte{}
			var names []string
			for {
				hdr, nextErr := tr.Next()
				if nextErr == io.EOF {
					break
				}
				require.NoError(t, nextErr, "control: a complete readable tar, not a failed copy")
				require.Equal(t, byte(tar.TypeReg), hdr.Typeflag)
				require.NotContains(t, entries, hdr.Name)
				entries[hdr.Name], err = io.ReadAll(tr)
				require.NoError(t, err)
				names = append(names, hdr.Name)
			}
			require.Equal(t, []string{".meta", "SKILL.md"}, names)
			var meta BeforeImageMeta
			require.NoError(t, json.Unmarshal(entries[".meta"], &meta))
			require.Equal(t, BeforeImageMeta{Generation: gen, Revision: rev}, meta)
			want := before
			if tc.edit {
				want = after
			}
			require.Equal(t, want, entries["SKILL.md"], "control: the outside edit occurred INSIDE the pack, not before capture")
		})
	}
}
