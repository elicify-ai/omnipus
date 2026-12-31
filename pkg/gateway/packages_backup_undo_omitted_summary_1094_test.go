package gateway

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1094 FR-21 and the Undo guide: omitting the sole summary does not turn
// an untouched new workspace into something the person changed. Generate
// the incoming bundle: today's exporter would omit this summary itself.
func TestBackupMergeUndoRemovesWorkspaceWithOmittedSummary1094(t *testing.T) {
	s := newExportMemoryServer(t)
	home := s.api.homePath
	control := seedBackupUndo1094Control(t, s)
	builtInSeedAgent(t, s, builtInMiaID)
	const source, label = "juniper-observatory", "Juniper Observatory"
	const summaryLimit = 64 * 1024 // FR-21, not the separate limit for notes.
	preview := stageBackupUndo1094Summary(t, s, source, label, strings.Repeat("s", summaryLimit+1))
	result := builtInApply(t, s, preview, "merge", nil)
	id := backupUndo1094WorkspaceID(t, result, source, label)
	require.NotEqual(t, control.id, id, "setup: Merge must create a new workspace, not overwrite the control")
	require.Empty(t, result.Created, "setup: no agent was added by this import")
	var omitted int
	for _, w := range result.Warnings {
		if w.Code != "memory_summary_too_long" {
			continue
		}
		omitted++
		require.NotNil(t, w.Items, "setup: the real FR-21 result warning names the affected agent")
		require.Equal(t, []string{"Mia"}, *w.Items)
		require.Contains(t, w.Message, "the summary of Mia")
		require.Regexp(t, closureSummaryLimit, w.Message)
	}
	require.Equal(t, 1, omitted, "setup: exactly one FR-21 result warning for the sole incoming summary")
	record, err := workspace.LoadRecord(home, id)
	require.NoError(t, err, "setup: real Merge created the workspace record")
	require.Equal(t, label, record.Name)
	room := memrooms.ResolveWorkspaceSharedRoom(home, id)
	info, err := os.Lstat(room.Root)
	require.NoError(t, err, "setup: real Merge must have created the empty shared-memory room")
	require.True(t, info.IsDir(), "setup: the imported room is a directory")
	var files []string
	require.NoError(t, filepath.WalkDir(room.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, path)
		}
		return nil
	}), "setup: read the actual room, not a seeded empty directory")
	require.Empty(t, files, "setup: the room contains no summary, note, or other payload")
	control.equal(t, home, "after Merge")
	t.Log("setup confirmed: real Merge added the workspace and an empty shared-memory room; Mia's summary was omitted")

	u := builtInUndo(t, s, preview.StagingId)
	assert.Empty(t, u.KeptItems, "Undo must not keep an unchanged workspace or count omitted memory as kept")
	if assert.Len(t, u.RemovedItems, 1, "Undo counts exactly the new workspace, not a summary that was never written") {
		row := u.RemovedItems[0]
		assert.Equal(t, "workspace:"+source, row.Ref)
		assert.Equal(t, "workspace", row.Kind)
		assert.Equal(t, label, row.Name)
		assert.Equal(t, gen.PackageItemRowActionRemoved, row.Action)
	}
	assert.Nil(t, u.Leftovers, "Undo left no unverified additions")
	assert.Nil(t, u.LeftoverCount)
	assert.Nil(t, u.Warnings, "Undo must not repeat the import omission or report pending repair")
	state := builtInState(t, s, preview.StagingId)
	assert.Equal(t, "undone", string(state.State), "server readback agrees that Undo was complete")
	assert.Nil(t, state.UndoUntil, "the finished import is no longer offered for Undo")
	assertBackupUndo1094WorkspaceAbsent(t, home, id)
	control.equal(t, home, "after immediate Undo")
}

func stageBackupUndo1094Summary(t *testing.T, s exportMemoryServer, source, label, summary string) gen.PackageImportPreview {
	t.Helper()
	const builtInMemoryFormat = 4 // FR-17: this bundle carries built-in memory.
	memory := memoryRestoreSummaryElement(source, "Shared memory", builtInMiaID)
	memory.Files[memoryBackupSummaryPath(source, builtInMiaID)] = []byte(summary)
	archive := builtInBundle(t, builtInMemoryFormat, b8WorkspaceElement(t, source, label, []string{}), memory)
	upload := builtInUpload(t, s, archive)
	return builtInReplan(t, s, upload.StagingId, "merge")
}

func backupUndo1094WorkspaceID(t *testing.T, result gen.PackageImportResult, source, label string) string {
	t.Helper()
	require.NotNil(t, result.Items, "setup: import returned its item rows")
	var matches []gen.PackageItemRow
	for _, row := range *result.Items {
		if row.Ref == "workspace:"+source {
			matches = append(matches, row)
		}
	}
	require.Len(t, matches, 1, "setup: exactly one result row for the archive's workspace")
	row := matches[0]
	require.Equal(t, "workspace", row.Kind)
	require.Equal(t, "add", string(row.Action), "setup: requested Merge must resolve this workspace to Add")
	require.Equal(t, label, row.Name)
	require.NotNil(t, row.NewId, "setup: result binds the source workspace to its installed ID")
	require.NotEmpty(t, *row.NewId)
	return *row.NewId
}

type backupUndo1094Control struct {
	id, recordPath, notePath string
	record, note             []byte
}

func seedBackupUndo1094Control(t *testing.T, s exportMemoryServer) backupUndo1094Control {
	t.Helper()
	const id = "existing-wren-library"
	home := s.api.homePath
	room := seedMemoryBackupWorkspace(t, s, id, "Existing Wren Library")
	const noteID = "existing-wren-note"
	note := seedExportMemoryNote(t, room, "librarian", exportMemoryFact{id: noteID, body: "The existing library note stays intact.\n"})
	recordPath := workspace.WorkspaceDir(home, id) + ".json"
	return backupUndo1094Control{id: id, recordPath: recordPath, notePath: filepath.Join(room.MemoriesDir, noteID+".md"),
		record: fileBytes(t, recordPath), note: note}
}

func (c backupUndo1094Control) equal(t *testing.T, home, step string) {
	t.Helper()
	record, err := workspace.LoadRecord(home, c.id)
	require.NoError(t, err, "%s: existing workspace remains readable", step)
	assert.Equal(t, c.id, record.ID)
	assert.Equal(t, c.record, fileBytes(t, c.recordPath), "%s: unrelated workspace record is byte-identical", step)
	assert.Equal(t, c.note, fileBytes(t, c.notePath), "%s: unrelated note is byte-identical", step)
}

func assertBackupUndo1094WorkspaceAbsent(t *testing.T, home, id string) {
	t.Helper()
	_, err := workspace.LoadRecord(home, id)
	assert.ErrorIs(t, err, os.ErrNotExist, "Undo must remove the added workspace record")
	_, err = os.Lstat(workspace.WorkspaceDir(home, id))
	assert.ErrorIs(t, err, os.ErrNotExist, "Undo must remove the added workspace folder")
	_, err = os.Lstat(memrooms.ResolveWorkspaceSharedRoom(home, id).Root)
	assert.ErrorIs(t, err, os.ErrNotExist, "Undo must leave no added shared-memory room")
}
