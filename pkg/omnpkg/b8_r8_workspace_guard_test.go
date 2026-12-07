package omnpkg_test

// Report8 tasks1–2; base P2/U2a/U2f, B6 D6-12. These target the real
// workspace inverse, not a fake inverse or the phase30 delete cascade.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func TestB8R8WP5M6_ApplyingWorkspaceKeepsBeforeImageUnused(t *testing.T) {
	for _, mode := range []string{omnpkg.ItemActionReplace, omnpkg.ItemActionMerge} {
		for _, phase := range []int{omnpkg.PhaseWorkspace, omnpkg.PhaseLast} {
			t.Run(fmt.Sprintf("%s/phase%d", mode, phase), func(t *testing.T) {
				h := b8WP5NewHost(t)
				require.NoError(t, workspace.SaveRecord(h.home, workspace.Workspace{ID: "s1", Name: "Before", Status: "active"}))
				require.NoError(t, workspace.WriteInstructions(h.home, "s1", "before image instructions"))
				before := b8WP5RawOf(t, h.home, "s1")
				image, err := json.Marshal(before)
				require.NoError(t, err)
				w, err := h.run.Private.Create("workspace-before")
				require.NoError(t, err)
				_, err = w.Write(image)
				require.NoError(t, err)
				require.NoError(t, w.Close())
				// A valid inverse image is deliberately available: disabling the
				// keep must reach a real, destructive restoration, not a setup error.
				require.NoError(t, workspace.SaveRecord(h.home, workspace.Workspace{ID: "s1", Name: "Other writer", Status: "active"}))
				require.NoError(t, workspace.WriteInstructions(h.home, "s1", "unprovable later instructions"))
				live := b8WP5RawOf(t, h.home, "s1")
				require.False(t, b8WP5SameRaw(before, live), "control: before-image and live target really differ")
				it := omnpkg.JournalItem{Ref: "workspace:src", Kind: omnpkg.ElementTypeWorkspace,
					Target: "s1", Action: mode, Phase: phase, State: omnpkg.ItemStateApplying, Before: "workspace-before"}
				require.NoError(t, b8WP5Kind(t, omnpkg.ElementTypeWorkspace).Undo(context.Background(), h, it),
					"WP5 M6: a correct unverified keep is success, not an inverse error")
				want := it
				want.State, want.KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptUnverifiedItem
				require.Equal(t, []omnpkg.JournalItem{want}, h.checkpoints,
					"WP5 M6: applying in-place item must checkpoint kept/unverified_item, never undone")
				require.True(t, b8WP5SameRaw(live, b8WP5RawOf(t, h.home, "s1")),
					"WP5 M6: applying Replace/Merge must leave live bytes unchanged; before-image is unused")
			})
		}
	}
}

// The footprint is an explicit Host edge double, computed from real fixture
// files. This is not a claim about the gateway's full cascade/footprint parity.
func b8R8FolderFixture(t *testing.T) (*b8WP5Host, omnpkg.JournalItem, map[string]string) {
	t.Helper()
	h := b8WP5NewHost(t)
	b8WP5WithJim(h)
	el, p := b8WP5Bundle("Folder only")
	kp, err := b8WP5Plan(t, h, el, p)
	require.NoError(t, err)
	it := b8WP5ByPhase(kp.Items)[omnpkg.PhaseBeforeAgents]
	require.NotNil(t, it)
	require.Equal(t, omnpkg.ItemActionAdd, it.Action)
	require.NoError(t, b8WP5Kind(t, omnpkg.ElementTypeWorkspace).Write(context.Background(), h, it, p))
	require.Equal(t, omnpkg.ItemStateWritten, it.State)
	require.False(t, workspace.Exists(h.home, it.Target), "control: phase30 has not written a record or run its cascade")
	mount, err := workspace.MountStorePath(h.home, it.Target)
	require.NoError(t, err)
	delegation, err := workspace.DelegationStorePath(h.home, it.Target)
	require.NoError(t, err)
	paths := map[string]string{
		"file:note.txt":      filepath.Join(workspace.WorkspaceDir(h.home, it.Target), "note.txt"),
		"mount:" + it.Target: mount, "delegation:" + it.Target: delegation,
	}
	for part, name := range paths {
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o700))
		require.NoError(t, os.WriteFile(name, []byte("approved bytes of "+part), 0o600))
	}
	h.ws.footprint = func(id string) omnpkg.UndoParts {
		require.Equal(t, it.Target, id)
		parts := omnpkg.UndoParts{}
		for part, name := range paths {
			body, err := os.ReadFile(name)
			require.NoError(t, err)
			sum := sha256.Sum256(body)
			parts[part] = hex.EncodeToString(sum[:])
		}
		return parts
	}
	h.checkpoints = nil // Fixture publication is not an Undo checkpoint.
	return h, *it, paths
}

func TestB8R8WP5M8_PersonFolderLateEditAndMarks(t *testing.T) {
	for _, edited := range []bool{true, false} {
		t.Run(fmt.Sprintf("later_edit_%t", edited), func(t *testing.T) {
			h, it, paths := b8R8FolderFixture(t)
			approved, err := h.ws.WorkspaceFootprint(context.Background(), it.Target, nil)
			require.NoError(t, err)
			require.Len(t, approved, 3, "control: actual file, mount and delegation bytes are approved")
			var marks []map[string]string
			h.run.UndoPolicy = omnpkg.UndoPerson
			h.run.Guard = &omnpkg.UndoGuard{Approved: approved, Mark: func(ends map[string]string) error {
				for _, name := range paths {
					_, statErr := os.Stat(name)
					require.NoError(t, statErr, "WP5 M8: marks must be durable BEFORE any file/store removal")
				}
				copyEnds := map[string]string{}
				for part, end := range ends {
					copyEnds[part] = end
				}
				marks = append(marks, copyEnds)
				return nil
			}}
			if edited {
				require.NoError(t, os.WriteFile(paths["file:note.txt"], []byte("person's write AFTER approval"), 0o600))
			}
			err = b8WP5Kind(t, omnpkg.ElementTypeWorkspace).Undo(context.Background(), h, it)
			if edited {
				require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval,
					"WP5 M8: person Undo must refuse a later-edited NEW workspace folder")
				require.Empty(t, marks, "WP5 M8: refused folder removal must write no absent marks")
				require.Empty(t, h.checkpoints, "refusal must not checkpoint the item undone")
				for part, name := range paths {
					body, readErr := os.ReadFile(name)
					require.NoError(t, readErr, "WP5 M8: later-edited folder and both stores must survive")
					want := "approved bytes of " + part
					if part == "file:note.txt" {
						want = "person's write AFTER approval"
					}
					require.Equal(t, want, string(body))
				}
			} else {
				require.NoError(t, err)
				wantMarks := map[string]string{}
				for part, name := range paths {
					wantMarks[part] = omnpkg.UndoEndAbsent
					_, statErr := os.Lstat(name)
					require.ErrorIs(t, statErr, os.ErrNotExist, "control: actual untouched folder/store removed")
				}
				require.Equal(t, []map[string]string{wantMarks}, marks,
					"WP5 M8: untouched folder must mark the exact removed file/mount/delegation parts")
				want := it
				want.State = omnpkg.ItemStateUndone
				require.Equal(t, []omnpkg.JournalItem{want}, h.checkpoints)
			}
			require.Empty(t, h.ws.calls, "phase10 test must not hide behind DeleteWorkspace's separate guard")
		})
	}
}

func TestB8R8WP5M8_PersonLoopKeepsLaterEditedFolder(t *testing.T) {
	h, it, paths := b8R8FolderFixture(t)
	loop := b8WP5PersonLoop(t, h, []omnpkg.JournalItem{it})
	require.NoError(t, os.WriteFile(paths["file:note.txt"], []byte("person's late file edit"), 0o600))
	require.Empty(t, loop.UndoPerson(context.Background()))
	items := loop.Items()
	require.Len(t, items, 1)
	require.Equal(t, omnpkg.ItemStateKept, items[0].State, "WP5 M8: person loop must keep the late-edited folder item")
	require.Equal(t, omnpkg.UndoKeptChangedDuringUndo, items[0].KeptReason)
	require.Empty(t, loop.UndoMarks(), "WP5 M8: refusal writes no removal intent")
	body, err := os.ReadFile(paths["file:note.txt"])
	require.NoError(t, err)
	require.Equal(t, "person's late file edit", string(body))
	require.Empty(t, h.ws.calls)
}
