//go:build linux

package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewDeletion_ImportRollbackStopsPublishedAgentPreviewAndPreservesAnswer(t *testing.T) {
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	f := previewprocess.New(t, t.TempDir())
	var preview *sandbox.DevServerRegistration
	var process *previewprocess.Process

	// The second publication fails after the first agent is live. Only the
	// publication fault is injected; the apply, rollback and response are real.
	run, audit := b2UsedRun(t, 2, func(_ *testing.T, run *b2UndoRun) {
		wirePreviewDeletionRegistry(run.api, reg)
	}, func(t *testing.T, _ *b2UndoRun, publishedID string) {
		process, _ = f.Start("serve", "0", "", publishedID)
		preview = registerPreviewForDelete(t, reg, publishedID, process, f.Port())
		require.NotNil(t, reg.Lookup(preview.Token), "preview must be registered before rollback")
	})
	require.NotNil(t, preview, "the apply must reach the second publication with a live preview")
	require.Len(t, run.calls, 2, "the apply must fail at the second publication")

	// Preserve the established 500 import_rolled_back response, staging ID,
	// removed-agent row and work counts. The preview is not a work count.
	removedID, row := b2RequireRemovedWithWork(t, run, audit)
	require.Equal(t, preview.AgentID, removedID)
	b2RequireWorkCounts(t, row, b2WorkExpect(nil))

	// Stopping is asynchronous. Wait for both the registration and actual
	// listener process to disappear, then prove the port can be rebound.
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, func() bool {
		return reg.Lookup(preview.Token) == nil && process.Exited()
	}), "rollback must retire the discarded agent's preview and stop its process")
	require.NoError(t, previewprocess.BindError(preview.Port), "the removed agent's preview port must be reusable")
}
