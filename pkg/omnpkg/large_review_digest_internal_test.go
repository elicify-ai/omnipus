package omnpkg

// large_review_digest_internal_test.go — ReviewDigest, the review's half of
// the plan binding (large files DLJ-4, base I17, DLJ-17): the review runs
// the export's capture and stores its digest; the file route's export
// compares it. Reuses efWorld from large_export_file_internal_test.go.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLJReviewDigest(t *testing.T) {
	ctx := context.Background()
	agentsWithMemory := Selection{AgentIDs: []string{"b", "a"}, Types: []string{IncludeMemory}, TypesGiven: true}

	// notThere is a run folder path that does not exist yet: the review gets
	// a path, never a created folder.
	notThere := func(t *testing.T) string { return filepath.Join(t.TempDir(), "run") }
	requireAbsent := func(t *testing.T, dir string) {
		t.Helper()
		_, err := os.Lstat(dir)
		require.True(t, errors.Is(err, os.ErrNotExist), "nothing was created at %s (err %v)", dir, err)
	}

	t.Run("same_digest_as_the_export_of_the_same_world_and_nothing_written", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := notThere(t)
		got, err := ReviewDigest(ctx, h, src, agentsWithMemory, dir)
		require.NoError(t, err)
		require.Len(t, got, 64, "a sha256 hex digest")
		requireAbsent(t, dir)
		require.Equal(t, RunOpReview, h.rc.Op)
		require.Equal(t, []string{"a", "b"}, h.rc.Selection.AgentIDs, "the kinds read the resolved selection")

		h2, src2 := efWorld(t, 10)
		ef, err := ExportToFile(ctx, h2, src2, agentsWithMemory, t.TempDir(), ExportOptions{PlanDigest: got})
		require.NoError(t, err, "the export bound to the review's digest passes")
		require.Equal(t, got, ef.Digest)
	})

	t.Run("a_different_shape_gives_a_different_digest", func(t *testing.T) {
		h, src := efWorld(t, 10)
		withMemory, err := ReviewDigest(ctx, h, src, agentsWithMemory, notThere(t))
		require.NoError(t, err)
		h2, src2 := efWorld(t, 10)
		agentsOnly, err := ReviewDigest(ctx, h2, src2, Selection{AgentIDs: []string{"b", "a"}}, notThere(t))
		require.NoError(t, err)
		require.NotEqual(t, withMemory, agentsOnly)
		h3, src3 := efWorld(t, 10)
		_, err = ExportToFile(ctx, h3, src3, agentsWithMemory, t.TempDir(), ExportOptions{PlanDigest: agentsOnly})
		efCode(t, err, CodePlanStale)
	})

	t.Run("captures_beyond_the_memory_budget_create_the_private_folder_on_first_use", func(t *testing.T) {
		h, src := efWorld(t, 5<<20) // two 5 MiB memory captures: the second exceeds 8 MiB
		dir := notThere(t)
		got, err := ReviewDigest(ctx, h, src, agentsWithMemory, dir)
		require.NoError(t, err)
		ents, err := os.ReadDir(filepath.Join(dir, ExportPrivateDir))
		require.NoError(t, err)
		require.NotEmpty(t, ents, "the spilled capture lives in dir/private")
		h2, src2 := efWorld(t, 5<<20)
		ef, err := ExportToFile(ctx, h2, src2, agentsWithMemory, t.TempDir(), ExportOptions{PlanDigest: got})
		require.NoError(t, err)
		require.Equal(t, got, ef.Digest)
	})

	t.Run("core_agent_refused_nothing_written", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := notThere(t)
		_, err := ReviewDigest(ctx, h, src, Selection{AgentIDs: []string{"a", "core2", "core1"}}, dir)
		efCode(t, err, CodeCoreAgentNotExportable)
		var pe *PackageError
		require.True(t, errors.As(err, &pe))
		require.Equal(t, "core2", pe.Detail["agent_id"], "the first core agent in the request's order, as the export refuses it (B2)")
		requireAbsent(t, dir)
	})

	t.Run("cancelled_context_stops_with_nothing_written", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := notThere(t)
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		_, err := ReviewDigest(cctx, h, src, agentsWithMemory, dir)
		require.ErrorIs(t, err, context.Canceled)
		requireAbsent(t, dir)
	})

	t.Run("a_run_with_another_op_is_refused", func(t *testing.T) {
		h, src := efWorld(t, 10)
		h.rc.Op = RunOpExport
		_, err := ReviewDigest(ctx, h, src, agentsWithMemory, notThere(t))
		require.Error(t, err)
		require.True(t, strings.Contains(err.Error(), RunOpExport), "the refusal names the run's op: %v", err)
	})

	t.Run("the_export_without_a_spill_leaves_no_private_folder", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := t.TempDir()
		_, err := ExportToFile(ctx, h, src, agentsWithMemory, dir, ExportOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{ExportBundleName}, efDirEntries(t, dir), "only the bundle: the private folder is created on first use")
	})
}
