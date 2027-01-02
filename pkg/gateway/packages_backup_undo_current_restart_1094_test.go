package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	backupUndoCurrent1094BootHome = "OMNIPUS_TEST_1094_CURRENT_UNDO_BOOT_HOME"
	backupUndoCurrent1094Test     = "^TestBackupWorkspaceUndoRestartFinishesCurrentCheckpoint1094$"
)

// #1094, S6 and the Undo guide: restart finishes a person's Undo under the
// same ownership rules. Removing this import's unchanged summary must not
// make the workspace look edited. Recovery reads the actual current journal.
func TestBackupWorkspaceUndoRestartFinishesCurrentCheckpoint1094(t *testing.T) {
	if home := os.Getenv(backupUndoCurrent1094BootHome); home != "" {
		rel, err := filepath.Rel(os.TempDir(), home)
		require.NoError(t, err)
		require.True(t, filepath.IsLocal(rel) && strings.HasPrefix(rel, t.Name()), "child only boots this test's temporary fixture")
		bootBackupUndoCurrent1094(t, home)
		return
	}
	s := newExportMemoryServer(t)
	home := s.api.homePath
	control := seedBackupUndo1094Control(t, s)
	builtInSeedAgent(t, s, builtInMiaID)
	const source, label, summary = "alder-reading-room", "Alder Reading Room", "The alder reading room opens at dawn.\n"
	preview := stageBackupUndo1094Summary(t, s, source, label, summary)
	result := builtInApply(t, s, preview, "merge", nil)
	id := backupUndo1094WorkspaceID(t, result, source, label)
	require.NotEqual(t, control.id, id, "setup: Merge added a workspace, rather than touching the existing one")
	require.Empty(t, result.Created, "setup: nothing imported an agent")
	room := memrooms.ResolveWorkspaceSharedRoom(home, id)
	require.Equal(t, []byte(summary), fileBytes(t, filepath.Join(room.Root, "carry-forward", builtInMiaID+".md")),
		"setup: this room and unchanged summary came from the import")
	committed := builtInState(t, s, preview.StagingId)
	require.Equal(t, "committed", string(committed.State), "setup: the original result is committed")
	require.NotNil(t, committed.Result, "setup: there is a completed result to retire")
	require.NotNil(t, committed.UndoUntil, "setup: the person currently has Undo")
	cutBackupUndoCurrent1094(t, s, preview.StagingId, source, id, room.Root)
	pending := builtInState(t, s, preview.StagingId)
	require.Equal(t, "applying", string(pending.State), "an interrupted Undo must not read back as committed")
	require.Nil(t, pending.Result, "no stale successful import result during recovery")
	require.Nil(t, pending.UndoUntil, "do not offer another Undo while the interrupted one is pending")
	duplicate := s.call(t, http.MethodPost, builtInImportRoute+"/"+preview.StagingId+"/undo", "application/json", nil)
	require.Equal(t, http.StatusConflict, duplicate.Code, "a second Undo cannot start while recovery is pending; body=%s", duplicate.Body)
	var refusal gen.ErrorResponse
	require.NoError(t, json.Unmarshal(duplicate.Body, &refusal), "decode the duplicate Undo refusal")
	require.NotNil(t, refusal.Code, "duplicate Undo refusal must have a machine-readable code")
	require.Equal(t, "import_in_progress", *refusal.Code, "startup still owns the interrupted Undo")
	control.equal(t, home, "at the current-format checkpoint")
	s.server.Close()
	t.Log("setup confirmed: memory is gone, workspace is still present, and the unmodified current journal records an unfinished person Undo")

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run="+backupUndoCurrent1094Test, "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), backupUndoCurrent1094BootHome+"="+home)
	bootLog, bootErr := cmd.CombinedOutput()
	require.NoError(t, bootErr, "fresh process must reach real gateway startup recovery:\n%s", bootLog)
	require.Contains(t, string(bootLog), "current Undo startup reached listener bind", "child executed boot recovery rather than no tests")

	assertBackupUndo1094WorkspaceAbsent(t, home, id)
	control.equal(t, home, "after real startup recovery")
	requireBackupPersonUndoJournalOnly1094(t, filepath.Join(s.api.packageStagingBase(), preview.StagingId))
	var finished int
	for _, entry := range b2RecoveryAudit(t, home) {
		if entry.Details["staging_id"] != preview.StagingId || entry.Details["outcome"] != "rolled_back" {
			continue
		}
		finished++
		require.NotContains(t, entry.Details, "leftovers", "finishing Undo did not keep an imported item")
		require.NotContains(t, entry.Details, "leftover_count", "finishing Undo did not report unverified leftovers")
	}
	require.Equal(t, 1, finished, "exactly one terminal recovery outcome for this import")
}

func cutBackupUndoCurrent1094(t *testing.T, s exportMemoryServer, staging, source, id, room string) {
	t.Helper()
	dir := filepath.Join(s.api.packageStagingBase(), staging)
	workspaceRef := "workspace:" + source
	memoryRef := "agent_memory:" + workspaceRef
	part := omnpkg.WorkspaceMemoryFolderPart(id)
	before, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "setup: read the committed journal before Undo")
	var baseline omnpkg.UndoParts
	var publishedRecordSteps int
	for _, it := range before.Items {
		if it.Ref == workspaceRef && it.Target == id && it.Phase == omnpkg.PhaseLast {
			baseline = it.Baseline
		}
		if it.Ref == workspaceRef && it.Phase == omnpkg.PhaseWorkspace {
			publishedRecordSteps++
			require.Equal(t, id, it.Target, "setup: the published record belongs to the imported workspace")
			require.Equal(t, omnpkg.ItemActionAdd, it.Action, "setup: Apply added the workspace record")
			require.Equal(t, omnpkg.ItemStatePublished, it.State, "setup: successful Apply published the workspace record")
		}
	}
	require.Equal(t, 1, publishedRecordSteps, "setup: exactly one published workspace record step before Undo")
	require.NotEmpty(t, baseline[part], "setup: the original workspace footprint includes its imported room")

	stop := errors.New("test stopped current Undo after the workspace memory step")
	var fired atomic.Bool
	got := func() packageHTTP {
		reset := fileutil.SetDirSyncFaultForTest(func(path string) error {
			if path != dir {
				return nil
			}
			j, readErr := omnpkg.ReadJournal(dir)
			if readErr != nil {
				return readErr
			}
			if fired.Load() {
				// Stop further act-path writes, but let the real HTTP error
				// handler sync its resumable rollback_incomplete record.
				if j.State == omnpkg.JournalRollbackIncomplete {
					return nil
				}
				return stop
			}
			if j.State != omnpkg.JournalRollingBack || j.UndoPolicy != omnpkg.UndoPerson ||
				!slices.Equal(j.UndoMarks[part], []string{omnpkg.UndoEndAbsent}) {
				return nil
			}
			if _, statErr := os.Lstat(room); !errors.Is(statErr, os.ErrNotExist) {
				return statErr // a present room is not the cut point
			}
			for _, it := range j.Items {
				if it.Ref == memoryRef && it.Target == id && it.State == omnpkg.ItemStateUndone {
					// The production rename already exposed this checkpoint.
					fired.Store(true)
					return stop
				}
			}
			return nil
		})
		defer reset()
		return s.call(t, http.MethodPost, builtInImportRoute+"/"+staging+"/undo", "application/json", nil)
	}()
	require.True(t, fired.Load(), "setup: authenticated Undo must reach the post-memory, pre-workspace checkpoint; status=%d body=%s", got.Code, got.Body)
	require.Equal(t, http.StatusInternalServerError, got.Code, "injected sync failure interrupted real Undo; body=%s", got.Body)
	var reply gen.ErrorResponse
	require.NoError(t, json.Unmarshal(got.Body, &reply), "decode the interrupted Undo response")
	require.NotNil(t, reply.Code, "interrupted Undo must have a machine-readable code")
	require.Equal(t, "import_rollback_incomplete", *reply.Code, "the route reports an Undo that startup must finish")
	require.NotNil(t, reply.Details, "interrupted Undo names the affected import")
	require.Equal(t, staging, (*reply.Details)["staging_id"], "the response identifies this interrupted Undo")

	_, err = os.Lstat(room)
	require.ErrorIs(t, err, os.ErrNotExist, "setup: the actual Undo removed the approved room")
	_, err = workspace.LoadRecord(s.api.homePath, id)
	require.NoError(t, err, "setup: the workspace was not already removed before startup")
	j, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "setup: the original checkpoint still exists on disk")
	require.Equal(t, staging, j.StagingID)
	require.Equal(t, omnpkg.JournalVersionItems, j.Version)
	require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State, "read the real error path's resumable journal, not the earlier rolling-back write")
	require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy)
	require.Equal(t, []string{omnpkg.UndoEndAbsent}, j.UndoMarks[part], "checkpoint proves this workspace's room was removed by Undo")
	require.NotContains(t, j.UndoMarks, partWorkspaceRecord, "checkpoint is before any mark authorizing removal of the workspace record itself")
	var ownerRows, recordSteps, memorySteps int
	for _, it := range j.Items {
		switch {
		case it.Ref == workspaceRef && it.Phase == omnpkg.PhaseLast:
			// The last phase carries the canonical baseline and approval,
			// but an added workspace has no independent inverse here.
			ownerRows++
			require.Equal(t, id, it.Target)
			require.Equal(t, omnpkg.ItemActionAdd, it.Action, "the workspace is owned by this import")
			require.Equal(t, baseline, it.Baseline, "Undo did not change the original workspace footprint")
			require.Equal(t, baseline[part], it.Approved[part], "the approved room was the unchanged imported room")
		case it.Ref == workspaceRef && it.Phase == omnpkg.PhaseWorkspace:
			// The Add inverse removes the record in this phase. A cut
			// before removal leaves the record in its post-Apply state.
			recordSteps++
			require.Equal(t, id, it.Target, "the pending record removal belongs to the imported workspace")
			require.Equal(t, omnpkg.ItemActionAdd, it.Action, "the pending inverse must remove an import-owned record")
			require.Equal(t, omnpkg.ItemStatePublished, it.State, "the published record still awaits removal")
		case it.Ref == memoryRef:
			memorySteps++
			require.Equal(t, id, it.Target)
			require.Equal(t, omnpkg.ItemStateUndone, it.State, "the memory step finished before the cut")
		}
	}
	require.Equal(t, 1, ownerRows, "exactly one canonical workspace footprint row")
	require.Equal(t, 1, recordSteps, "exactly one pending workspace record removal")
	require.Equal(t, 1, memorySteps, "exactly one completed shared-memory step")
}

func bootBackupUndoCurrent1094(t *testing.T, home string) {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	// Use the real two startup passes without accepting traffic. The second
	// pass is reached through setupAndStartServices before the occupied bind.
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
	messageBus := bus.NewMessageBus()
	loop := mustAgentLoop(t, cfg, messageBus, &restMockProvider{})
	require.NotNil(t, loop.AuditLogger(), "startup recovery has the real audit sink")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rs, err := setupAndStartServices(ctx, cfg, credentials.SecretBundle{}, loop, messageBus, home,
		store, &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	if engine := agent.GetPlanEngine(loop); engine != nil {
		t.Cleanup(engine.Stop)
	}
	if err == nil {
		stopAndCleanupServices(rs, 5*time.Second, false)
		t.Fatal("setup: the occupied port did not stop the actual listener")
	}
	require.ErrorContains(t, err, "bind shared HTTP server")
	t.Cleanup(gatewayMailSessionsFor(home).Close)
	t.Log("current Undo startup reached listener bind")
}
