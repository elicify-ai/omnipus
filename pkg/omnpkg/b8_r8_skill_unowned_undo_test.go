package omnpkg_test

// Report8 task5 / WP6 M10 / B3R-05, D3-7. Invoke the REAL kind directly:
// an ImportLoop would skip a planned item before reaching this branch.

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestB8R8WP6M10_PlannedReplaceRemainsUnownedAndNoKeptCheckpoint(t *testing.T) {
	for _, state := range []string{omnpkg.ItemStatePlanned, omnpkg.ItemStateApplying} {
		t.Run(state, func(t *testing.T) {
			h, _, kp, generation, revision := b8WP6PlanReplace(t)
			require.Len(t, kp.Items, 1)
			planned := kp.Items[0]
			require.Equal(t, omnpkg.ItemStatePlanned, planned.State)
			require.Empty(t, planned.KeptReason)
			require.Equal(t, omnpkg.ItemActionReplace, planned.Action)
			require.Empty(t, h.cps, "control: planning writes no checkpoint")
			it := planned
			it.State = state
			require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, it))
			if state == omnpkg.ItemStatePlanned {
				require.Empty(t, h.cps,
					"WP6 M10: planned Replace is not owned; no kept state or KeptReason may be checkpointed")
			} else {
				want := it
				want.State, want.KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptUnverifiedItem
				require.Equal(t, []omnpkg.JournalItem{want}, h.cps,
					"control: the same checkpoint instrument sees the applying-to-kept transition")
			}
			require.Equal(t, generation, b8WP6Gen(t, h, "notes"), "not owned: no removal or reinstall")
			require.Equal(t, revision, b8WP6Rev(t, h, "notes"), "not owned: no content restoration")
			for rel, want := range b8WP6LiveFiles {
				require.Equal(t, want, b8WP6Read(t, h, "notes", rel))
			}
		})
	}
}
