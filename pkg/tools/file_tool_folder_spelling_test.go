//go:build linux || darwin

package tools

// Shared helpers for the file-tool rows on folder-name spelling. The
// OS-specific files prepare the rows with real accents or a linked name.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func fileToolReviewCtx(w spellingWorld) context.Context {
	ctx := spellingToolContext(w.work, "judge")
	ctx = WithVerifierAdjudicationID(ctx, "spelling-review")
	return WithReadConfined(ctx, true)
}

func fileToolExecWithCWD(t *testing.T, w spellingWorld, command, cwd string) *ToolResult {
	t.Helper()
	res := w.tool.ExecuteAsync(w.ctx, map[string]any{
		"command": command, "cwd": cwd, "timeout_seconds": float64(20),
	}, nil)
	require.NotNil(t, res, "command returned no result: %s", command)
	return res
}

func fileToolReviewReads(t *testing.T, w spellingWorld, storedPath, otherPath, sentinel string) {
	t.Helper()
	ctx := fileToolReviewCtx(w)
	policy, err := ResolveTurnFSPolicy(ctx, w.work, true)
	require.NoError(t, err)
	require.True(t, policy.ReadConfined, "review turn policy must carry the read-only posture")
	read := NewReadFileTool(w.work, true, MaxReadFileSize)
	for _, p := range []string{storedPath, otherPath} {
		handle, resolveErr := ResolvePath(ctx, policy, "read_file", "", FSOpRead, p)
		require.NoErrorf(t, resolveErr, "review turn must read the connected folder through %s", p)
		if handle != nil {
			handle.Close()
		}
		res := read.Execute(ctx, map[string]any{"path": p})
		require.Falsef(t, res.IsError, "read_file refused in review turn for %s: %s", p, res.ForLLM)
		require.Contains(t, res.ForLLM, sentinel, "read_file missing content for %s", p)
	}
}

func fileToolReviewAllowedTwin(t *testing.T, w spellingWorld, storedPath string) {
	t.Helper()
	ctx := fileToolReviewCtx(w)
	own := filepath.Join(w.work, "review-own.txt")
	require.NoError(t, os.WriteFile(own, []byte("OWN-CONTENT"), 0o600))
	read := NewReadFileTool(w.work, true, MaxReadFileSize)
	res := read.Execute(ctx, map[string]any{"path": own})
	spellingAllowed(t, res, "review turn reads its own work folder")
	require.Contains(t, res.ForLLM, "OWN-CONTENT")

	twin := filepath.Join(filepath.Dir(storedPath), "normal-write-twin.txt")
	normalWrite := NewWriteFileTool(w.work, true).Execute(w.ctx, map[string]any{
		"path": twin, "content": "TWIN", "overwrite": true,
	})
	spellingAllowed(t, normalWrite, "ordinary turn writes the connected folder")
	spellingMustHaveContent(t, twin, "TWIN")
}
