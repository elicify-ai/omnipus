package gateway

import (
	"os"
	"path/filepath"
	"strconv"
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
	return backupUndoFixture{dest: dest, stagingID: upload.StagingId, rooms: rooms, ownFile: ownFile}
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

func TestBackupWorkspaceUndoDoesNotReportMixedPhaseWorkspaceRemoved(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	r := f.rooms[0]
	lateFile := filepath.Join(workspace.WorkspaceDir(f.dest.api.homePath, r.workspaceID), "person-edit.txt")
	const late = "Person's file created while Undo was running.\n"
	var writeErr error
	called := false
	t.Cleanup(omnpkg.SetMemoryUndoStepForTest(func(moment, rel string) {
		if !called && moment == omnpkg.MemoryUndoMovedAside && strings.HasSuffix(rel, exportMemorySharedFact.id+".md") {
			called = true
			writeErr = os.WriteFile(lateFile, []byte(late), 0o600)
		}
	}))
	u := builtInUndo(t, f.dest, f.stagingID)
	require.True(t, called, "fixture: person edit arrived after the decide pass during an actual note removal")
	require.NoError(t, writeErr)
	require.Equal(t, late, string(fileBytes(t, lateFile)))
	ref := "workspace:" + r.source
	var phases = map[int]string{}
	for _, it := range f.journal(t).Items {
		if it.Ref == ref {
			phases[it.Phase] = it.State
		}
	}
	require.Equal(t, map[int]string{10: omnpkg.ItemStateKept, 30: omnpkg.ItemStateKept, 60: omnpkg.ItemStateUndone}, phases,
		"fixture: the workspace has both settled and kept phases")
	var removed []string
	for _, row := range u.RemovedItems {
		removed = append(removed, row.Ref)
	}
	assert.NotContains(t, removed, ref, "no mixed-phase workspace can be reported as removed")
	assert.Contains(t, backupUndoKeptRefs(u), ref, "mixed-phase workspace is reported as kept")
	audits := readPackageAuditEntries(t, f.dest.api.homePath)
	require.NotEmpty(t, audits)
	details := audits[len(audits)-1].Details
	require.Equal(t, "undo", details["request"])
	removedAudit, ok := details["removed"].(string)
	require.True(t, ok, "fixture: audit has refs for the other removed items")
	assert.NotContains(t, strings.Split(removedAudit, ","), ref, "audit must not record a mixed-phase workspace as removed")
	assert.Equal(t, strconv.Itoa(len(u.RemovedItems)), details["removed_count"])
	assert.Equal(t, strconv.Itoa(len(u.KeptItems)), details["kept_count"])
}
