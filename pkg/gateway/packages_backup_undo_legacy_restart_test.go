package gateway

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	legacyUndoRoomPart     = "file:.omnipus"
	legacyUndoRoomFile     = "workspace-note.txt"
	legacyUndoRestartHome  = "OMNIPUS_TEST_LEGACY_UNDO_RESTART_HOME"
	legacyUndoRestartStage = "OMNIPUS_TEST_LEGACY_UNDO_RESTART_STAGE"
)

// An old pre-delete mark named a shared part, not the workspace it approved.
// A real Undo writes the mark for workspace A, then stops before record deletion.
// After approval, a person moves workspace B's room and edits workspace C's
// file. A fresh gateway must resume A without borrowing its mark for B or C.
func TestBackupWorkspaceUndoRestartDoesNotBorrowLegacyFolderMark(t *testing.T) {
	if home := os.Getenv(legacyUndoRestartHome); home != "" {
		staging := os.Getenv(legacyUndoRestartStage)
		require.NotEmpty(t, staging)
		bootLegacyWorkspaceUndo(t, home, filepath.Join(home, "backups", ".staging", staging))
		return
	}
	s := newExportMemoryServer(t)
	home := s.api.homePath
	refs := []string{"workspace:birch-deck", "workspace:cedar-quay", "workspace:willow-port"}
	ids, staging := importLegacyUndoRooms(t, s, refs)
	dir := filepath.Join(s.api.packageStagingBase(), staging)
	moved, edited, first := refs[0], refs[1], refs[2]
	cutLegacyWorkspaceUndo(t, s, dir, staging, first, ids[first])
	room := func(ref string) string { return filepath.Join(workspace.WorkspaceDir(home, ids[ref]), ".omnipus") }
	for _, ref := range refs {
		_, err := workspace.LoadRecord(home, ids[ref])
		require.NoError(t, err, "instrument: no workspace record removed at the mark: %s", ref)
	}
	aside := filepath.Join(t.TempDir(), "moved-memory")
	require.NoError(t, os.Rename(room(moved), aside))
	_, err := os.Lstat(room(moved))
	require.ErrorIs(t, err, os.ErrNotExist, "instrument: the unscoped absence mark could match a different room")
	const newText = "Changed after the person approved Undo.\n"
	require.NoError(t, os.WriteFile(room(edited), []byte(newText), 0o600))
	s.server.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBackupWorkspaceUndoRestartDoesNotBorrowLegacyFolderMark$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), legacyUndoRestartHome+"="+home, legacyUndoRestartStage+"="+staging)
	bootLog, bootErr := cmd.CombinedOutput()
	require.NoError(t, bootErr, "startup in a fresh process:\n%s", bootLog)
	require.Contains(t, string(bootLog), "legacy Undo recovery completed", "the child executed the actual startup passes")

	_, err = workspace.LoadRecord(home, ids[first])
	require.ErrorIs(t, err, os.ErrNotExist, "the approved unchanged workspace really was undone at restart")
	require.NoDirExists(t, workspace.WorkspaceDir(home, ids[first]))
	for _, ref := range []string{moved, edited} {
		_, loadErr := workspace.LoadRecord(home, ids[ref])
		require.NoError(t, loadErr, "the earlier workspace's absence mark must not excuse changes to %s", ref)
	}
	_, err = os.Lstat(room(moved))
	require.ErrorIs(t, err, os.ErrNotExist, "recovery does not undo the person's move")
	require.Equal(t, []byte(moved+" at approval\n"), fileBytes(t, filepath.Join(aside, legacyUndoRoomFile)))
	require.Equal(t, []byte(newText), fileBytes(t, room(edited)))
	var settled int
	for _, entry := range b2RecoveryAudit(t, home) {
		if entry.Details["staging_id"] != staging || entry.Details["pass"] != float64(2) {
			continue
		}
		settled++
		require.Equal(t, "rolled_back", entry.Details["outcome"])
		leftovers, ok := entry.Details["leftovers"].([]any)
		require.True(t, ok, "recovery names the kept workspace rows")
		require.ElementsMatch(t, []any{"changed_during_undo:" + moved, "changed_during_undo:" + edited}, leftovers)
	}
	require.Equal(t, 1, settled, "the actual running gateway settles this one restart in pass two")
}

func importLegacyUndoRooms(t *testing.T, s exportMemoryServer, refs []string) (map[string]string, string) {
	t.Helper()
	upload := builtInUpload(t, s, builtInBundle(t, 3,
		b8WorkspaceElement(t, "birch-deck", "Birch Deck", []string{}),
		b8WorkspaceElement(t, "cedar-quay", "Cedar Quay", []string{}),
		b8WorkspaceElement(t, "willow-port", "Willow Port", []string{})))
	dir := filepath.Join(s.api.packageStagingBase(), upload.StagingId)
	ids := map[string]string{}
	var seedErr error
	// At commit, before the baseline, seed the same legacy aggregate part
	// in all workspaces. Birch's is a room. Cedar and Willow use a regular
	// entry named .omnipus so the memory-note cleaner leaves it to the whole
	// workspace guard and the test isolates that guard's marks.
	func() {
		restore := fileutil.SetDirSyncFaultForTest(func(path string) error {
			if path != dir || len(ids) != 0 {
				return nil
			}
			j, err := omnpkg.ReadJournal(dir)
			if err != nil {
				seedErr = err
				return err
			}
			if j.State != omnpkg.JournalCommitted {
				return nil
			}
			for _, it := range j.Items {
				if it.Kind != omnpkg.ElementTypeWorkspace || it.Phase != omnpkg.PhaseLast {
					continue
				}
				entry := filepath.Join(workspace.WorkspaceDir(s.api.homePath, it.Target), ".omnipus")
				if it.Ref == refs[0] {
					if seedErr = os.MkdirAll(entry, 0o700); seedErr != nil {
						return seedErr
					}
					entry = filepath.Join(entry, legacyUndoRoomFile)
				}
				if seedErr = os.WriteFile(entry, []byte(it.Ref+" at approval\n"), 0o600); seedErr != nil {
					return seedErr
				}
				ids[it.Ref] = it.Target
			}
			return nil
		})
		defer restore()
		r := builtInApply(t, s, upload, "new", nil)
		require.Empty(t, r.Created, "instrument: no separate agent inverses")
	}()
	require.NoError(t, seedErr)
	require.Len(t, ids, len(refs))
	return ids, upload.StagingId
}

func cutLegacyWorkspaceUndo(t *testing.T, s exportMemoryServer, dir, staging, first, firstID string) {
	t.Helper()
	before, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalDone, before.State)
	for _, it := range before.Items {
		if it.Phase != omnpkg.PhaseLast {
			continue
		}
		require.NotEmpty(t, it.Baseline[omnpkg.WorkspaceMemoryFolderPart(it.Target)])
		access := packageWorkspaceAccess{d: runtimeDeps(s.api)}
		live, footprintErr := access.WorkspaceFootprint(t.Context(), it.Target, nil)
		require.NoError(t, footprintErr)
		require.Equal(t, it.Baseline, live, "instrument: workspace is unchanged before Undo: %s", it.Ref)
	}
	firstPart := omnpkg.WorkspaceMemoryFolderPart(firstID)
	cut := errors.New("test stopped the first workspace delete's write-ahead mark")
	var j omnpkg.JournalFile
	w := httptest.NewRecorder()
	func() {
		restore := fileutil.SetDirSyncFaultForTest(func(path string) error {
			if path != dir {
				return nil
			}
			pending, readErr := omnpkg.ReadJournal(dir)
			if readErr != nil {
				return readErr
			}
			if pending.State != omnpkg.JournalRollingBack || pending.UndoPolicy != omnpkg.UndoPerson || len(pending.UndoMarks[firstPart]) == 0 {
				return nil
			}
			j = pending // captured after rename, before directory sync or workspace deletion
			return cut
		})
		defer restore()
		req := httptest.NewRequest(http.MethodPost, builtInImportRoute+"/"+staging+"/undo", nil).WithContext(packageCtx(t))
		s.api.handlePackageImportUndo(w, req)
	}()
	require.Equal(t, http.StatusInternalServerError, w.Code, "instrument: stop before delete: %s", w.Body)
	require.Equal(t, omnpkg.JournalRollingBack, j.State, "instrument: captured the write-ahead checkpoint for %s", first)
	// Re-encode the actual footprints and write-ahead mark in the released
	// format; neither an approval nor a mark is invented for any other owner.
	j.CompletedResult = nil
	require.Equal(t, []string{omnpkg.UndoEndAbsent}, j.UndoMarks[firstPart])
	j.UndoMarks[legacyUndoRoomPart] = j.UndoMarks[firstPart]
	delete(j.UndoMarks, firstPart)
	baselines, approvals := 0, 0
	for i := range j.Items {
		it := &j.Items[i]
		key := omnpkg.WorkspaceMemoryFolderPart(it.Target)
		require.NotContains(t, j.UndoMarks, key, "only the legacy mark survives on disk")
		if it.Baseline != nil {
			require.NotEmpty(t, it.Baseline[key])
			it.Baseline[legacyUndoRoomPart] = it.Baseline[key]
			delete(it.Baseline, key)
			baselines++
		}
		require.NotEmpty(t, it.Approved[key])
		it.Approved[legacyUndoRoomPart] = it.Approved[key]
		delete(it.Approved, key)
		approvals++
	}
	require.Equal(t, 3, baselines, "three real workspace baselines")
	require.Equal(t, 9, approvals, "three approved phases of each workspace")
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	legacy, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, j, legacy, "the restart reads the old carriers together from disk")
}

func bootLegacyWorkspaceUndo(t *testing.T, home, dir string) {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, occupied.Close()) })
	address, ok := occupied.Addr().(*net.TCPAddr)
	require.True(t, ok)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: address.Port},
		Sandbox: config.OmnipusSandboxConfig{AuditLog: true},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}},
	}
	require.NoError(t, os.MkdirAll(cfg.Agents.Defaults.Home, 0o700))
	store := newUnlockedStore(t, home)
	t.Cleanup(store.Close)
	bootRecoverImports(context.Background(), home, cfg, nil, withBootCredentials(store))
	j, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "phase-30 workspace removal still needs the running gateway")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State)
	require.Equal(t, []string{omnpkg.UndoEndAbsent}, j.UndoMarks[legacyUndoRoomPart])
	messageBus := bus.NewMessageBus()
	loop := mustAgentLoop(t, cfg, messageBus, &restMockProvider{})
	require.NotNil(t, loop.AuditLogger())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rs, err := setupAndStartServices(ctx, cfg, credentials.SecretBundle{}, loop, messageBus, home,
		store, &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	if engine := agent.GetPlanEngine(loop); engine != nil {
		t.Cleanup(engine.Stop)
	}
	if err == nil {
		stopAndCleanupServices(rs, 5*time.Second, false)
		t.Fatal("instrument: the occupied port did not stop the actual listener")
	}
	require.ErrorContains(t, err, "bind shared HTTP server")
	t.Cleanup(gatewayMailSessionsFor(home).Close)
	require.NoDirExists(t, dir, "the restarted gateway's second pass ran and settled the Undo before binding")
	t.Log("legacy Undo recovery completed")
}
