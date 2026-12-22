package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func ca198AbsentRecord(t *testing.T, x *ca197UndoFixture) {
	t.Helper()
	path := filepath.Join(agentstore.New(x.f.api.homePath).Dir(), x.id+".json")
	// Model the commissioned external deletion/crash state without deleting any
	// fixture file: retain the original under a name the store does not load.
	require.NoError(t, os.Rename(path, path+".ca198-retained"))
	require.NoFileExists(t, path)
	require.FileExists(t, path+".ca198-retained")
}

func ca198RunEntry(t *testing.T, x *ca197UndoFixture, entry string) (*gen.PackageImportUndoResult, omnpkg.JournalFile) {
	t.Helper()
	if entry == "live" {
		x.u.act()
		answer := ca197Answer(t, x)
		j, err := omnpkg.ReadJournal(x.u.dir)
		require.NoError(t, err)
		return &answer, j
	}
	x.u.close() // recovery opens its own real private store, never a fake remover
	var final omnpkg.JournalFile
	observed := false
	// WriteJournal uses the strict rename+directory-sync writer; the ordinary
	// after-rename seam does not observe it. Read after rename, before sync.
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir == x.u.dir {
			j, err := omnpkg.ReadJournal(x.u.dir)
			require.NoError(t, err)
			if j.State == omnpkg.JournalRolledBack {
				final, observed = j, true
			}
		}
		return nil // observation only: never inject or swallow a product error
	}))
	require.NoError(t, x.f.api.recoverImportsBeforeRoster(packageCtx(t)))
	require.True(t, observed, "real recovery finalized its journal before production retired staging")
	return nil, final
}

// CA198(a) / U2f: an absent record marked by this undo is own progress, not a
// reason to fail. The record's absence cannot bypass cleanup of other approved,
// unchanged parts; both live Undo and actual boot recovery use the same rule.
func TestCA198AgentUndo_MarkedAbsentRecordIsRemoved(t *testing.T) {
	for _, entry := range []string{"live", "recovery"} {
		t.Run(entry, func(t *testing.T) {
			x := ca197PrepareUndo(t)
			part := packageAgentPart(x.id, "revision")
			require.NoError(t, x.u.loop.Guard(x.u.agents[0].approved).Mark(map[string]string{part: omnpkg.UndoEndAbsent}))
			before, err := omnpkg.ReadJournal(x.u.dir)
			require.NoError(t, err)
			require.Equal(t, []string{omnpkg.UndoEndAbsent}, before.UndoMarks[part], "real synced own-progress mark precedes absence")
			ca198AbsentRecord(t, x)
			answer, final := ca198RunEntry(t, x, entry)
			require.Equal(t, omnpkg.JournalRolledBack, final.State)
			require.Equal(t, []string{omnpkg.UndoEndAbsent}, final.UndoMarks[part])
			if answer != nil {
				require.Empty(t, answer.KeptItems)
				require.Len(t, answer.RemovedItems, 1)
				require.Equal(t, "agent:"+specSourceID, answer.RemovedItems[0].Ref)
				require.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
			}
			require.NoFileExists(t, filepath.Join(agentstore.New(x.f.api.homePath).Dir(), x.id+".json"))
			require.NoDirExists(t, filepath.Join(x.sessions.BaseDir(), x.sid), "CA198: absent record alone cannot bypass the remaining unchanged approved session's guarded cleanup")
		})
	}
}

// CA198(b): someone else's record deletion grants no authority over a person's
// edited imported file. Marks are the attribution evidence; no invented wire
// actor/deleted-by field is assumed by this test.
func TestCA198AgentUndo_UnmarkedAbsentRecordKeepsEditedFile(t *testing.T) {
	for _, entry := range []string{"live", "recovery"} {
		t.Run(entry, func(t *testing.T) {
			x := ca197PrepareUndo(t)
			part := packageAgentPart(x.id, "revision")
			before, err := omnpkg.ReadJournal(x.u.dir)
			require.NoError(t, err)
			require.NotContains(t, before.UndoMarks, part)
			path := filepath.Join(x.f.api.homePath, "agents", x.id, omnpkg.AgentInstructionsNm)
			require.FileExists(t, path, "control: edit an actual imported file, not an unrelated addition")
			person := []byte("person's instructions edited after approval; keep exactly these bytes\n")
			ca198AbsentRecord(t, x)
			require.NoError(t, os.WriteFile(path, person, 0o600))
			afterOutside, outsideErr := omnpkg.ReadJournal(x.u.dir)
			require.NoError(t, outsideErr)
			require.Equal(t, before, afterOutside, "outside actions neither mark this undo's progress nor change its approval")
			answer, final := ca198RunEntry(t, x, entry)
			require.NotContains(t, final.UndoMarks, part, "CA198: no false claim that this undo removed an already-absent record")
			require.FileExists(t, path, "CA198: record absence cannot authorize deleting the edited imported file")
			require.Equal(t, person, fileBytes(t, path))
			require.Len(t, final.Items, 1, "kept owner/file reason survives actual live or recovery settlement")
			require.Equal(t, "agent:"+specSourceID, final.Items[0].Ref)
			require.Equal(t, omnpkg.ItemStateKept, final.Items[0].State)
			require.Equal(t, "changed_during_undo", final.Items[0].KeptReason)
			if answer != nil {
				require.Len(t, answer.KeptItems, 1)
				require.Equal(t, "agent:"+specSourceID, answer.KeptItems[0].Ref)
				require.Equal(t, "changed_during_undo", string(answer.KeptItems[0].Reason))
			}
		})
	}
}
