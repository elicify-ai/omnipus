//go:build linux

package gateway

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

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
		// A nonempty instructions directory blocks the late file removal,
		// not the deletion of the agent's record.
		instructions := filepath.Join(run.api.homePath, "agents", publishedID, omnpkg.AgentInstructionsNm)
		if _, err := os.Stat(instructions); err == nil {
			require.NoError(t, os.Rename(instructions, instructions+".original"))
		} else {
			require.True(t, errors.Is(err, os.ErrNotExist), "inspect imported instructions: %v", err)
		}
		require.NoError(t, os.Mkdir(instructions, 0o700))
		blocker = filepath.Join(instructions, "keep.txt")
		require.NoError(t, os.WriteFile(blocker, []byte(kept), 0o600))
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
