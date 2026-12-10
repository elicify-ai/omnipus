package omnpkg_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// Queued row 1 / CA123. The loop is real; the edge kind reports exactly one
// relative path. The expected owner form is specified, not copied from output.
func TestImportUnverified_OwnedItemOwnerForm(t *testing.T) {
	cases := []struct {
		name, ref, owner string
		bad              bool
	}{
		{"owned_work_files", "work_files:ws1/work", "workspace:ws1", false},
		{"missing_owner", "work_files:ws1/work", "", true},
		{"ambiguous_owner", "work_files:ws1/work", "workspace:ws1/nested", true},
		{"empty_local_folder", "work_files:ws1/", "workspace:ws1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := newUnverifiedFixture(t, map[string][]string{})
			f.kind.paths[tc.ref] = []string{"u1.md"}
			it := omnpkg.JournalItem{
				Ref: tc.ref, Owner: tc.owner, Kind: "agent_memory",
				Phase: 20, State: omnpkg.ItemStateApplying,
			}
			loop := f.newLoop([]omnpkg.ItemKind{f.kind}, []omnpkg.JournalItem{it})
			require.Empty(t, loop.Undo(context.Background(), undoAll))
			require.Len(t, f.errs, 1, "exactly one real collector result")
			if tc.bad {
				require.ErrorIs(t, f.errs[0], omnpkg.ErrUnverifiedRefHasSlash,
					"CA123: ambiguous owner form refuses loudly")
				require.Empty(t, loop.UnverifiedAdditions(), "no ambiguous entry may be emitted")
				for _, saved := range f.saved {
					require.Empty(t, saved.Unverified, "invalid entry never reaches the journal")
				}
				return
			}
			require.NoError(t, f.errs[0])
			require.Equal(t, []string{"unverified_addition:workspace:ws1/work/u1.md"}, loop.UnverifiedAdditions())
			require.Len(t, f.saved, 1)
			require.Equal(t, []string{"u1.md"}, f.saved[0].Unverified)
			require.Equal(t, omnpkg.ItemStateUndone, f.saved[0].State)
			// Reload the persisted journal representation; the owner form must
			// be stable even when no further file is discovered on restart.
			f.kind.paths[tc.ref] = nil
			restarted := f.newLoop([]omnpkg.ItemKind{f.kind}, f.saved)
			require.Equal(t, []string{"unverified_addition:workspace:ws1/work/u1.md"}, restarted.UnverifiedAdditions())
		})
	}
}
