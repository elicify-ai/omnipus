//go:build linux

package gateway

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewDeletion_PersonUndoStopsPreviewDespiteLaterFileError(t *testing.T) {
	f, id, reloads := undoRaceImported(t)
	before := *reloads
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	wirePreviewDeletionRegistry(f.api, reg)
	fixture := previewprocess.New(t, t.TempDir())
	process, _ := fixture.Start("serve", "0", "", id)
	preview := registerPreviewForDelete(t, reg, id, process, fixture.Port())
	require.NotNil(t, reg.Lookup(preview.Token), "control: the preview resolves before undo")

	// Allow lookup and removal of the approved files and the record, but
	// refuse the later directory listing that checks for leftover files.
	require.NotZero(t, os.Getuid(), "fixture needs a non-root runner")
	folder := filepath.Join(f.api.homePath, "agents", id)
	blocker := filepath.Join(folder, "keep.txt")
	require.NoError(t, os.WriteFile(blocker, []byte("keep"), 0o600))
	require.NoError(t, os.Chmod(folder, 0o300))
	t.Cleanup(func() { require.NoError(t, os.Chmod(folder, 0o700)) })

	got := undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil)
	er := requirePackageStatus(t, got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, "remove", packageDetail(er, "failed_step"))
	require.Equal(t, id, packageDetail(er, "agent_id"))
	assert.Equal(t, []string{omnpkg.LeftoverAgentFolder}, packageDetailStrings(er, "leftovers"))
	assert.Empty(t, (*er.Details)["removed_items"], "the answer must not claim a clean removal")
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"))
	require.FileExists(t, blocker)
	assert.Equal(t, before+1, *reloads, "the removed record must no longer appear in the live agent list")

	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, func() bool {
		return reg.Lookup(preview.Token) == nil && process.Exited()
	}), "a person undo must stop the preview even if folder cleanup fails")
	require.NoError(t, previewprocess.BindError(preview.Port), "the preview port must be reusable")
}

func TestPreviewDeletion_ImportUndoStopsPreviewDespiteLaterFileError(t *testing.T) {
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	f := previewprocess.New(t, t.TempDir())
	var preview *sandbox.DevServerRegistration
	var process *previewprocess.Process
	var blocker string
	const kept = "a file in the import folder"
	run, _ := b2UsedRun(t, 2, func(_ *testing.T, run *b2UndoRun) {
		wirePreviewDeletionRegistry(run.api, reg)
	}, func(t *testing.T, run *b2UndoRun, publishedID string) {
		process, _ = f.Start("serve", "0", "", publishedID)
		preview = registerPreviewForDelete(t, reg, publishedID, process, f.Port())
		require.NotNil(t, reg.Lookup(preview.Token), "control: the published agent's preview resolves")
		// A folder without write permission blocks the late file removal,
		// not the deletion of the agent's record, which lives elsewhere.
		require.NotZero(t, os.Getuid(), "control: permissions do not bind the superuser")
		folder := filepath.Join(run.api.homePath, "agents", publishedID)
		blocker = filepath.Join(folder, "keep.txt")
		require.NoError(t, os.WriteFile(blocker, []byte(kept), 0o600))
		require.NoError(t, os.Chmod(folder, 0o500))
		t.Cleanup(func() { require.NoError(t, os.Chmod(folder, 0o700)) })
	})
	require.NotNil(t, preview, "control: the first agent was published")
	require.Len(t, run.calls, 2, "control: the second publication triggered undo")
	er := requirePackageStatus(t, run.got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, run.staging, packageDetail(er, "staging_id"))
	require.Equal(t, "remove", packageDetail(er, "failed_step"), "reply must still report the failed removal")
	require.Equal(t, preview.AgentID, packageDetail(er, "agent_id"))
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(run.api.homePath), preview.AgentID+".json"), "the agent is already gone")
	content, err := os.ReadFile(blocker)
	require.NoError(t, err)
	require.Equal(t, kept, string(content), "control: the blocked files were not removed")

	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, func() bool {
		return reg.Lookup(preview.Token) == nil && process.Exited()
	}), "removing the agent must revoke its preview and end its process even when file cleanup fails")
	require.NoError(t, previewprocess.BindError(preview.Port), "the removed agent's preview port must be reusable")
}
