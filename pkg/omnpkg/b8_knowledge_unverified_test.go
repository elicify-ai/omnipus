package omnpkg_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// Queued row 2 / CA142 and CA123: real knowledge Write and Undo, through
// the real ImportLoop collector. A failed immutable done-chunk write is the
// filesystem-edge fault; neither the writer nor the undo is mocked.
func TestB8KnowledgeUndo_UnrecordedFilesKeptAndReported(t *testing.T) {
	cases := []struct {
		name       string
		recorded   bool
		laterBytes string
	}{
		{"unrecorded_identical_bytes", false, "bundle note"},
		{"unrecorded_outside_edit", false, "person's later note"},
		{"recorded_addition_removed", true, "bundle note"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := wiHost(t, "s1")
			wiExisting(t, h.Home())
			// Pre-existing base avoids a folder-create receipt failing before
			// the note create. This unrelated file must never be removed.
			wiPut(t, h.Home(), "s1", "kb/retained.md", "local retained note")
			wiPut(t, h.Home(), "s1", "kb/.obsidian/settings.json", "local marker settings")
			el, p := wiKBElement("kb", []string{".obsidian"}, map[string]string{"u1.md": "bundle note"})
			it, _ := wiPlanOne(t, h, omnpkg.ElementTypeKnowledge, el, p, false)
			require.Equal(t, "knowledge:src1/kb", it.Ref)
			require.Equal(t, "workspace:src1", it.Owner)
			priv, ok := h.RunCtx.Private.(*fakePrivate)
			require.True(t, ok)
			k := wiKind(t, omnpkg.ElementTypeKnowledge)
			if !tc.recorded {
				h.RunCtx.Private = &chunkFailPrivate{fakePrivate: priv, failPrefix: it.Receipts + ".done-"}
			}
			err := k.Write(context.Background(), h, &it, p)
			h.RunCtx.Private = priv
			if tc.recorded {
				require.NoError(t, err)
				require.NotEmpty(t, wiDone(t, h, it), "control: recorded exclusive create has done evidence")
			} else {
				require.ErrorContains(t, err, "disk full", "fault must reach immutable done-chunk persistence")
				require.Empty(t, wiDone(t, h, it), "control: no successful create receipt")
			}
			body, present := wiRead(t, h.Home(), "s1", "kb/u1.md")
			require.True(t, present, "control: actual note was created before the receipt boundary")
			require.Equal(t, "bundle note", body)
			wiPut(t, h.Home(), "s1", "kb/u1.md", tc.laterBytes)

			loop := wiUndoLoop(t, h, k, it)
			errs := loop.Undo(context.Background(), undoAll)
			require.Empty(t, errs, "unverified additions do not make automatic Undo incomplete")
			body, present = wiRead(t, h.Home(), "s1", "kb/u1.md")
			if tc.recorded {
				require.False(t, present, "W5: proven owned addition is removed")
				require.Empty(t, loop.UnverifiedAdditions(), "a removed recorded addition is not unverified")
			} else {
				require.True(t, present, "W5: plan-only file survives regardless of byte equality")
				require.Equal(t, tc.laterBytes, body)
				// CA123: use Owner + item local folder + relative note name.
				// Never learn this string from the current shared-path result.
				require.Equal(t, []string{"unverified_addition:workspace:src1/kb/u1.md"}, loop.UnverifiedAdditions())
			}
			body, present = wiRead(t, h.Home(), "s1", "kb/retained.md")
			require.True(t, present)
			require.Equal(t, "local retained note", body)
			raw, err := os.ReadFile(filepath.Join(h.Home(), "authorM-undo-items.json"))
			require.NoError(t, err)
			var saved []omnpkg.JournalItem
			require.NoError(t, json.Unmarshal(raw, &saved))
			require.Len(t, saved, 1)
			require.Equal(t, omnpkg.ItemStateUndone, saved[0].State)
			if !tc.recorded {
				require.Len(t, saved[0].Unverified, 1, "collector persisted the single unproven note before returning")
			}
		})
	}
}
