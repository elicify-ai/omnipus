package omnpkg_test

// CA173 addenda 6/7; base P4/W1/W5/U1. Candidate membership is derived from
// the fixture's absent paths at each Plan, not from observed product output.
// Real registered kinds, real DirStore/ReceiptLog and real ImportLoop Undo.
// GREEN/failability and implementation mutations belong to independent CHECK.
import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func b8AssertCA173EPlan(t *testing.T, h *fakeHost, it omnpkg.JournalItem, want []string) []byte {
	t.Helper()
	planned, err := h.Run().Receipts(&it).Planned()
	require.NoError(t, err)
	require.ElementsMatch(t, want, planned, "CA173.6/W1: exact real plan membership and multiplicity, no order rule")
	r, err := h.Run().Private.Open(it.Receipts + ".plan")
	require.NoError(t, err, "W1: plan exists durably, not only in the current call's memory")
	raw, err := io.ReadAll(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	var saved []string
	require.NoError(t, json.Unmarshal(raw, &saved))
	require.ElementsMatch(t, want, saved, "W1: exact candidates in the actual private file")
	return raw
}

// Three input files, two plans, one successful create: the competitor before
// replan is not in the second plan; the one after replan is unverified. If
// receipts omit Identity, the second immutable plan collides or reuses the first.
func TestB8Receipts_ReplanIdentityUsesOnlySecondPlanCandidates(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		for _, identical := range []bool{false, true} {
			t.Run(fmt.Sprintf("identical_competitors_%v", identical), func(t *testing.T) {
				incoming := map[string]string{
					"before-replan.md": "bundle before", "after-replan.md": "bundle after", "owned.md": "bundle owned",
				}
				c := oeNew(t, kind, omnpkg.ItemActionMerge, map[string]string{"original.md": "original person's file"}, incoming)
				private := filepath.Join(t.TempDir(), "private")
				disk, closeDisk := oeDirStore(t, private)
				c.h.RunCtx.Private = disk
				first, _ := c.plan(t, false)
				require.Equal(t, omnpkg.ItemActionMerge, first.Action)
				require.NotEmpty(t, first.Identity)
				require.Contains(t, first.Receipts, first.Identity, "CA173.6: first plan name contains its Identity")
				wantFirst := []string{"f\t\t" + c.folder + "after-replan.md", "f\t\t" + c.folder + "before-replan.md", "f\t\t" + c.folder + "owned.md"}
				firstBytes := b8AssertCA173EPlan(t, c.h, first, wantFirst)
				require.Empty(t, wiDone(t, c.h, first), "P4: intent is never creation proof")
				before, after := "outside before replan", "outside after replan"
				if identical {
					before, after = incoming["before-replan.md"], incoming["after-replan.md"]
				}
				wiPut(t, c.h.Home(), "s1", c.folder+"before-replan.md", before)
				second, _ := c.plan(t, false) // Same payload, owner and private store: no new staging.
				require.Equal(t, omnpkg.ItemActionMerge, second.Action)
				require.NotEmpty(t, second.Identity)
				require.NotEqual(t, first.Identity, second.Identity, "CA173.6: replan mints a fresh Identity")
				require.NotEqual(t, first.Receipts, second.Receipts, "CA173.6: different identities never share a receipt log")
				require.Contains(t, second.Receipts, second.Identity, "CA173.6: second plan name contains its own Identity")
				wantSecond := []string{"f\t\t" + c.folder + "after-replan.md", "f\t\t" + c.folder + "owned.md"}
				secondBytes := b8AssertCA173EPlan(t, c.h, second, wantSecond)
				names, err := disk.List("")
				require.NoError(t, err)
				require.ElementsMatch(t, []string{first.Receipts + ".plan", second.Receipts + ".plan"}, names, "W1: two separate durable plans, no other private write")
				require.Equal(t, firstBytes, b8AssertCA173EPlan(t, c.h, first, wantFirst), "first plan remains immutable after replan")

				// Close/reopen before Write: the second plan must survive a fresh
				// Host and store, not be a cached choice on the first instance.
				h := oreReopen(t, c, private, closeDisk)
				require.Equal(t, firstBytes, b8AssertCA173EPlan(t, h, first, wantFirst))
				require.Equal(t, secondBytes, b8AssertCA173EPlan(t, h, second, wantSecond))
				require.Empty(t, wiDone(t, h, second))
				wiPut(t, h.Home(), "s1", c.folder+"after-replan.md", after)
				require.NoError(t, c.kind.Write(context.Background(), h, &second, c.payload), "W5: real Write uses the second journal item")
				require.Equal(t, omnpkg.ItemStateWritten, second.State)
				require.Equal(t, []string{"f\t" + wiSHA([]byte(incoming["owned.md"])) + "\t" + c.folder + "owned.md"}, wiDone(t, h, second), "P4/W5: only the successful exclusive create is done, neither competitor")
				require.Empty(t, wiDone(t, h, first), "old plan gains no ownership through a later Write")
				require.Equal(t, map[string]string{
					"original.md": "original person's file", "before-replan.md": before, "after-replan.md": after, "owned.md": incoming["owned.md"],
				}, oeTree(t, c.path("")), "instrument: real create and both retained competitors before Undo")
				loop := wiUndoLoop(t, h, c.kind, second)
				require.Empty(t, loop.Undo(context.Background(), undoAll), "U1: real automatic Undo is complete")
				roomPath := "work/after-replan.md"
				if kind == omnpkg.ElementTypeKnowledge {
					roomPath = "kb/after-replan.md" // CA123: knowledge's own room-relative folder, not work/kb.
				}
				require.Equal(t, []string{"unverified_addition:workspace:src1/" + roomPath}, loop.UnverifiedAdditions(), "CA173.6: ONLY second-plan candidate without done is reported; first-only competitor is excluded")
				require.Equal(t, map[string]string{
					"original.md": "original person's file", "before-replan.md": before, "after-replan.md": after,
				}, oeTree(t, c.path("")), "U1/P4: exactly owned.md removed, all original and unproven bytes retained")
				require.Equal(t, firstBytes, b8AssertCA173EPlan(t, h, first, wantFirst))
				require.Equal(t, secondBytes, b8AssertCA173EPlan(t, h, second, wantSecond), "W1: Write/Undo never replace either immutable plan")
			})
		}
	})
}

// CA173.6/.7: a SUCCESSFUL preview with actual addition candidates, not only
// a refusal. A write-in-preview mutant must be visible at Create and on disk.
func TestB8Receipts_PreviewPlansNoPrivateFiles(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionMerge, map[string]string{"original.md": "original person's file"}, map[string]string{"candidate.md": "bundle addition"})
		private := oplPrivate(t, c)
		before := oplTake(t, c.h.Home())
		c.h.RunCtx.Op = omnpkg.RunOpPreview
		it, _ := c.plan(t, true)
		require.Equal(t, omnpkg.ItemActionMerge, it.Action, "instrument: valid preview of an existing owner")
		require.NotEmpty(t, it.Identity)
		require.Contains(t, it.Receipts, it.Identity)
		private.untouched(t) // EXACTLY no Create/name/file bytes, not a plan exception.
		oplUnchanged(t, c.h.Home(), before)
		require.Empty(t, c.h.Checkpoints, "preview never advances an apply")
		require.NoFileExists(t, c.path("candidate.md"), "preview candidate remains absent")
	})
}
