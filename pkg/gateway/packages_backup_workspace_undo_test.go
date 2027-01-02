package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type backupUndoRoom struct {
	source, workspaceID, sourceAgent, agentID string
	sharedNote, workFile                      string
}

type backupUndoFixture struct {
	dest      exportMemoryServer
	stagingID string
	result    gen.PackageImportResult
	rooms     []backupUndoRoom
	ownFile   string
}

const (
	backupUndoWork = "Imported workspace draft.\n"
	backupUndoOwn  = "Destination's own draft.\n"
)

func prepareBackupWorkspaceUndo(t *testing.T) backupUndoFixture {
	t.Helper()
	source := newExportMemoryServer(t)
	rooms := []backupUndoRoom{
		{source: "yellow-orchard", sourceAgent: "orchard-writer"},
		{source: "blue-pier", sourceAgent: "pier-writer"},
	}
	for _, r := range rooms {
		agentHome := source.seedAgent(t, r.sourceAgent, r.sourceAgent, "")
		require.NoError(t, workspace.SaveRecord(source.api.homePath, workspace.Workspace{
			ID: r.source, Name: r.source, Status: "active", CoreTeam: []string{r.sourceAgent},
		}))
		seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(agentHome), r.sourceAgent, exportMemoryFactOne)
		seedExportMemoryNote(t, memrooms.ResolveWorkspaceSharedRoom(source.api.homePath, r.source), r.sourceAgent, exportMemorySharedFact)
		reviewWriteFile(t, filepath.Join(workspace.WorkDir(source.api.homePath, r.source), "draft.txt"), backupUndoWork)
	}
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	dest, fallback := emptyExportMemoryDestination(t, source)
	ownFile := filepath.Join(workspace.WorkDir(dest.api.homePath, fallback), "own.txt")
	reviewWriteFile(t, ownFile, backupUndoOwn)
	upload := builtInUpload(t, dest, archive)
	result := builtInApply(t, dest, upload, "new", &fallback)
	require.Len(t, result.Created, len(rooms))
	for i := range rooms {
		r := &rooms[i]
		for _, agent := range result.Created {
			if agent.SourceId == r.sourceAgent {
				r.agentID, r.workspaceID = agent.NewId, agent.WorkspaceId
			}
		}
		require.NotEmpty(t, r.agentID, "fixture: imported agent")
		require.NotEmpty(t, r.workspaceID, "fixture: imported workspace")
		require.NotEqual(t, fallback, r.workspaceID, "fixture: the bundle created its own workspace")
		r.sharedNote = filepath.Join(memrooms.ResolveWorkspaceSharedRoom(dest.api.homePath, r.workspaceID).MemoriesDir, exportMemorySharedFact.id+".md")
		r.workFile = filepath.Join(workspace.WorkDir(dest.api.homePath, r.workspaceID), "draft.txt")
		require.Equal(t, backupUndoWork, string(fileBytes(t, r.workFile)))
		require.Contains(t, string(fileBytes(t, r.sharedNote)), exportMemorySharedFact.body)
		require.Contains(t, string(fileBytes(t, filepath.Join(builtInRoom(dest, r.agentID).MemoriesDir, exportMemoryFactOne.id+".md"))), exportMemoryFactOne.body)
	}
	require.NotEqual(t, rooms[0].workspaceID, rooms[1].workspaceID)
	return backupUndoFixture{dest: dest, stagingID: upload.StagingId, result: result, rooms: rooms, ownFile: ownFile}
}

func (f backupUndoFixture) journal(t *testing.T) omnpkg.JournalFile {
	t.Helper()
	j, err := omnpkg.ReadJournal(filepath.Join(f.dest.api.packageStagingBase(), f.stagingID))
	require.NoError(t, err)
	return j
}

func (f backupUndoFixture) assertRemoved(t *testing.T, r backupUndoRoom) {
	t.Helper()
	_, err := workspace.LoadRecord(f.dest.api.homePath, r.workspaceID)
	assert.ErrorIs(t, err, os.ErrNotExist, "Undo's own note removal must not keep the untouched workspace")
	assert.NoDirExists(t, workspace.WorkspaceDir(f.dest.api.homePath, r.workspaceID), "workspace folder including its work and shared memory is gone")
	assert.NoDirExists(t, filepath.Join(f.dest.api.homePath, "agents", r.agentID), "untouched imported agent and private notes are gone")
	assert.Equal(t, backupUndoOwn, string(fileBytes(t, f.ownFile)), "destination's own file stays byte-for-byte")
}

func backupUndoKeptRefs(u gen.PackageImportUndoResult) []string {
	refs := make([]string, 0, len(u.KeptItems))
	for _, row := range u.KeptItems {
		refs = append(refs, row.Ref)
	}
	return refs
}

func TestBackupWorkspaceUndoDoesNotTreatOwnNoteRemovalAsAnEdit(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	u := builtInUndo(t, f.dest, f.stagingID)
	for _, r := range f.rooms {
		f.assertRemoved(t, r)
	}
	assert.Empty(t, u.KeptItems)
	assert.Len(t, u.RemovedItems, 10, "two workspaces, two agents, four memory owners, two work-file entries")
	for _, it := range f.journal(t).Items {
		assert.Equal(t, omnpkg.ItemStateUndone, it.State, "every imported phase was undone: %s phase %d", it.Kind, it.Phase)
	}
}

func TestBackupWorkspaceUndoOnlyKeepsThePersonEditedNoteAndItsOwners(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	kept, untouched := f.rooms[0], f.rooms[1]
	raw := append(fileBytes(t, kept.sharedNote), []byte("Person's correction.\n")...)
	require.NoError(t, os.WriteFile(kept.sharedNote, raw, 0o600))
	u := builtInUndo(t, f.dest, f.stagingID)
	f.assertRemoved(t, untouched)
	require.Equal(t, raw, fileBytes(t, kept.sharedNote), "person's edited note was retained exactly")
	assert.NoFileExists(t, kept.workFile, "unrelated work file in the kept workspace was undone")
	w, err := workspace.LoadRecord(f.dest.api.homePath, kept.workspaceID)
	require.NoError(t, err)
	assert.Equal(t, []string{kept.agentID}, w.CoreTeam, "keep the agent that is on the kept workspace's team")
	assert.ElementsMatch(t, []string{"workspace:" + kept.source, "agent:" + kept.sourceAgent, "agent_memory:workspace:" + kept.source}, backupUndoKeptRefs(u))
}

func TestBackupWorkspaceUndoKeepsNewFileInsideMemoryFolder(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	kept, untouched := f.rooms[0], f.rooms[1]
	lateFile := filepath.Join(filepath.Dir(filepath.Dir(kept.sharedNote)), "person-edit.txt")
	const late = "Person's file saved to the memory folder during Undo.\n"
	var writeErr error
	called := false
	t.Cleanup(omnpkg.SetMemoryUndoStepForTest(func(moment, rel string) {
		if !called && moment == omnpkg.MemoryUndoMovedAside && strings.HasSuffix(rel, exportMemorySharedFact.id+".md") {
			called = true
			writeErr = os.WriteFile(lateFile, []byte(late), 0o600)
		}
	}))
	u := builtInUndo(t, f.dest, f.stagingID)
	require.True(t, called, "fixture: a file arrived inside the checked memory folder during note removal")
	require.NoError(t, writeErr)
	assert.Equal(t, late, string(fileBytes(t, lateFile)))
	f.assertRemoved(t, untouched)
	marks := f.journal(t).UndoMarks
	assert.NotContains(t, marks, omnpkg.WorkspaceMemoryFolderPart(kept.workspaceID), "an unrelated file kept the room; no mark may bless that tree")
	assert.Contains(t, marks[omnpkg.WorkspaceMemoryFolderPart(untouched.workspaceID)], omnpkg.UndoEndAbsent, "only the room Undo removed is marked absent")
	assertBackupUndoLateWriteOutcome(t, f, u)
}

func TestBackupWorkspaceUndoReadsLegacyFolderBaseline(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	j := f.journal(t)
	legacy := 0
	for _, it := range j.Items {
		if it.Kind != omnpkg.ElementTypeWorkspace || it.Baseline == nil {
			continue
		}
		key := omnpkg.WorkspaceMemoryFolderPart(it.Target)
		if sum, ok := it.Baseline[key]; ok {
			it.Baseline["file:.omnipus"] = sum
			delete(it.Baseline, key)
		}
		require.NotEmpty(t, it.Baseline["file:.omnipus"], "fixture: exact older baseline part")
		legacy++
	}
	require.Equal(t, len(f.rooms), legacy)
	require.NoError(t, omnpkg.WriteJournal(filepath.Join(f.dest.api.packageStagingBase(), f.stagingID), j))
	u := builtInUndo(t, f.dest, f.stagingID)
	assert.Empty(t, u.KeptItems)
	for _, r := range f.rooms {
		f.assertRemoved(t, r)
	}
}
