package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1094, one failed folder sync right after Undo removed an imported
// workspace's empty memory folder.
//
// docs/export-import.md, "Undo this import": "If Omnipus stops in the middle
// of an undo, the next start finishes it by the same rules", "Taking back
// imported notes does not itself count as a workspace change." and "An item
// you changed after the import is kept, together with anything that holds it".
// PackageImportState.state (API contract): an interrupted undo "finishes when
// Omnipus next starts"; undone: "Undo this import" finished.

const backupUndoSyncFault1094BootHome = "OMNIPUS_TEST_1094_UNDO_SYNC_FAULT_BOOT_HOME"

type backupUndoSyncFault1094 struct {
	s                 exportMemoryServer
	control           backupUndo1094Control
	stage, source, id string
	room              memrooms.Room
}

func TestBackupUndoSyncFaultOnEmptyImportedRoomFinishesAsUndone1094(t *testing.T) {
	if bootedBackupUndoSyncFault1094(t) {
		return
	}
	// FR-21: the sole summary is over 64 KiB, so the room arrives empty.
	f := importBackupUndoSyncFault1094(t, func(t *testing.T, s exportMemoryServer, source, label string) gen.PackageImportPreview {
		return stageBackupUndo1094Summary(t, s, source, label, strings.Repeat("s", 64*1024+1))
	})
	_, err := os.Lstat(f.room.Root)
	require.NoError(t, err, "setup: the import created the workspace memory folder")
	f.interrupt(t)
	f.restart(t)
	f.requireUndone(t)
}

func TestBackupUndoSyncFaultAfterImportedNotesFinishesAsUndone1094(t *testing.T) {
	if bootedBackupUndoSyncFault1094(t) {
		return
	}
	f := importBackupUndoSyncFault1094(t, stageBackupUndoSyncFaultNotes1094)
	for _, fact := range []exportMemoryFact{exportMemoryFactOne, exportMemoryFactTwo} {
		require.Contains(t, string(fileBytes(t, filepath.Join(f.room.MemoriesDir, fact.id+".md"))), fact.body,
			"setup: the import wrote this note")
	}
	f.interrupt(t)
	f.restart(t)
	f.requireUndone(t)
}

// Control: what a person puts there between the fault and the next start is a
// real change. It stays, and so does the workspace that holds it.
func TestBackupUndoSyncFaultKeepsWorkspaceAPersonChangedBeforeRestart1094(t *testing.T) {
	if bootedBackupUndoSyncFault1094(t) {
		return
	}
	f := importBackupUndoSyncFault1094(t, stageBackupUndoSyncFaultNotes1094)
	f.interrupt(t)
	own := exportMemoryFact{id: "own-heron-note", body: "The person wrote this while Undo was unfinished.\n"}
	want := seedExportMemoryNote(t, f.room, "librarian", own)
	f.restart(t)

	state := builtInState(t, f.s, f.stage)
	assert.Equal(t, gen.PackageImportStateStatePartlyUndone, state.State, "a real change keeps an item")
	assert.Nil(t, state.UndoUntil, "Undo is not offered again")
	_, err := workspace.LoadRecord(f.s.api.homePath, f.id)
	assert.NoError(t, err, "the workspace holding the person's note is kept")
	got, err := os.ReadFile(filepath.Join(f.room.MemoriesDir, own.id+".md"))
	if assert.NoError(t, err, "the person's note is kept") {
		assert.Equal(t, want, got, "the person's note is byte-identical")
	}
	f.control.equal(t, f.s.api.homePath, "after recovery kept the changed workspace")
}

func stageBackupUndoSyncFaultNotes1094(t *testing.T, s exportMemoryServer, source, label string) gen.PackageImportPreview {
	t.Helper()
	memory := memoryRestoreSummaryElement(source, "Shared memory")
	for _, fact := range []exportMemoryFact{exportMemoryFactOne, exportMemoryFactTwo} {
		built := builtInMemoryElement(builtInMiaID, "Shared memory", fact)
		memory.Files[exportMemoryArchiveNote("workspace", source, fact)] =
			built.Files[exportMemoryArchiveNote("agent", builtInMiaID, fact)]
	}
	const builtInMemoryFormat = 4 // FR-17.
	archive := builtInBundle(t, builtInMemoryFormat, b8WorkspaceElement(t, source, label, []string{}), memory)
	upload := builtInUpload(t, s, archive)
	return builtInReplan(t, s, upload.StagingId, "merge")
}

func importBackupUndoSyncFault1094(t *testing.T,
	stage func(*testing.T, exportMemoryServer, string, string) gen.PackageImportPreview,
) backupUndoSyncFault1094 {
	t.Helper()
	s := newExportMemoryServer(t)
	control := seedBackupUndo1094Control(t, s)
	builtInSeedAgent(t, s, builtInMiaID)
	const source, label = "heron-map-room", "Heron Map Room"
	preview := stage(t, s, source, label)
	result := builtInApply(t, s, preview, "merge", nil)
	id := backupUndo1094WorkspaceID(t, result, source, label)
	require.NotEqual(t, control.id, id, "setup: Merge added a new workspace")
	return backupUndoSyncFault1094{
		s: s, control: control, stage: preview.StagingId, source: source, id: id,
		room: memrooms.ResolveWorkspaceSharedRoom(s.api.homePath, id),
	}
}

// interrupt runs the person's Undo and fails one strict sync of the workspace
// folder: the first one made while the journal records a person Undo and the
// memory folder is already gone.
func (f backupUndoSyncFault1094) interrupt(t *testing.T) {
	t.Helper()
	home := f.s.api.homePath
	dir := filepath.Join(f.s.api.packageStagingBase(), f.stage)
	owner := workspace.WorkspaceDir(home, f.id)
	var fired atomic.Bool
	restore := fileutil.SetDirSyncFaultForTest(func(path string) error {
		if path != owner || fired.Load() {
			return nil
		}
		if _, err := os.Lstat(f.room.Root); !errors.Is(err, os.ErrNotExist) {
			return nil
		}
		j, err := omnpkg.ReadJournal(dir)
		if err != nil {
			return err
		}
		if j.State != omnpkg.JournalRollingBack || j.UndoPolicy != omnpkg.UndoPerson {
			return nil
		}
		fired.Store(true)
		return errors.New("test: one failed sync of the workspace folder")
	})
	defer restore()
	got := f.s.call(t, http.MethodPost, builtInImportRoute+"/"+f.stage+"/undo", "application/json", nil)
	require.True(t, fired.Load(), "instrument: Undo synced the workspace folder after removing its memory folder; status=%d body=%s", got.Code, got.Body)
	require.Equal(t, http.StatusInternalServerError, got.Code, "the fault interrupts Undo; body=%s", got.Body)
	var reply gen.ErrorResponse
	require.NoError(t, json.Unmarshal(got.Body, &reply))
	require.NotNil(t, reply.Code)
	require.Equal(t, "import_rollback_incomplete", *reply.Code)
	j, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State, "setup: the next start has an Undo to finish")
	require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy)
	_, err = os.Lstat(f.room.Root)
	require.ErrorIs(t, err, os.ErrNotExist, "setup: Undo removed the memory folder")
	_, err = workspace.LoadRecord(home, f.id)
	require.NoError(t, err, "setup: the workspace is not removed yet")
	t.Logf("marks after the fault: %v", j.UndoMarks)
}

// restart finishes startup recovery in a fresh process on the same home.
func (f backupUndoSyncFault1094) restart(t *testing.T) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), backupUndoSyncFault1094BootHome+"="+f.s.api.homePath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "fresh process must reach real gateway startup recovery:\n%s", out)
	require.Contains(t, string(out), "current Undo startup reached listener bind", "instrument: the child ran startup recovery")
}

func bootedBackupUndoSyncFault1094(t *testing.T) bool {
	t.Helper()
	home := os.Getenv(backupUndoSyncFault1094BootHome)
	if home == "" {
		return false
	}
	rel, err := filepath.Rel(os.TempDir(), home)
	require.NoError(t, err)
	require.True(t, filepath.IsLocal(rel) && strings.HasPrefix(rel, t.Name()), "child only boots this test's temporary fixture")
	bootBackupUndoCurrent1094(t, home)
	return true
}

func (f backupUndoSyncFault1094) requireUndone(t *testing.T) {
	t.Helper()
	home := f.s.api.homePath
	state := builtInState(t, f.s, f.stage)
	assert.Equal(t, gen.PackageImportStateStateUndone, state.State, "only Undo touched the folder, so nothing is kept as changed")
	assert.Nil(t, state.UndoUntil, "the finished import is no longer offered for Undo")
	assertBackupUndo1094WorkspaceAbsent(t, home, f.id)
	requireBackupPersonUndoJournalOnly1094(t, filepath.Join(f.s.api.packageStagingBase(), f.stage))
	var finished int
	for _, entry := range b2RecoveryAudit(t, home) {
		if entry.Details["staging_id"] != f.stage || entry.Details["outcome"] != "rolled_back" {
			continue
		}
		finished++
		assert.NotContains(t, entry.Details, "leftovers")
		assert.NotContains(t, entry.Details, "leftover_count")
	}
	assert.Equal(t, 1, finished, "exactly one terminal recovery outcome for this import")
	f.control.equal(t, home, "after startup recovery")
}
