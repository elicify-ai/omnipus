package gateway

import (
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// The actual shared lock implementation is a 64-shard pool. Pigeonhole,
// not a probability or timing guess, supplies two DISTINCT colliding IDs.
func b8CollidingWorkspaceIDs(t *testing.T) (string, string) {
	t.Helper()
	var pool task.StripedLock
	seen := map[*sync.Mutex]string{}
	for i := 0; i <= 64; i++ {
		id := fmt.Sprintf("b8-shard-%d", i)
		mu := pool.Get(id)
		if prior, ok := seen[mu]; ok {
			require.NotEqual(t, prior, id)
			require.Same(t, pool.Get(prior), pool.Get(id), "instrument uses the same canonical shard mapper as workspace.LockID")
			return prior, id
		}
		seen[mu] = id
	}
	t.Fatal("64-shard fixture failed its positive control")
	return "", ""
}

// B8T-09 / K-6. No test-owned mutex surrounds Apply. The real registered
// two-workspace import must return AND produce both expected instructions;
// an outer workspace lock carried into the next target would self-deadlock.
func TestB8Locks_SameShardWorkspaceTargets(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			a, b := b8CollidingWorkspaceIDs(t)
			for i, id := range []string{a, b} {
				require.NoError(t, workspace.SaveRecord(f.api.homePath, workspace.Workspace{ID: id, Name: fmt.Sprintf("B8 lock studio %d", i), Status: "active"}))
				require.NoError(t, workspace.WriteInstructions(f.api.homePath, id, "local instructions\n"))
			}
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"},
				b8WorkspaceElement(t, "src-a", "B8 lock studio 0", []string{}),
				b8WorkspaceElement(t, "src-b", "B8 lock studio 1", []string{}))
			b8UploadBundle(t, f, bundle)
			p := b8Preview(t, b8Replan(t, f, f.first, mode, nil))
			for i, ref := range []string{"workspace:src-a", "workspace:src-b"} {
				row := b8Row(t, p.Items, ref)
				require.Equal(t, mode, string(row.Action))
				require.NotNil(t, row.TargetId)
				require.Equal(t, []string{a, b}[i], *row.TargetId)
			}
			got := b8Apply(t, f, f.first, mode, p.PlanDigest, nil)
			require.Equal(t, http.StatusOK, got.Code, "real loop must finish without nested LockID; body=%s", got.Body)
			want := "imported instructions\n"
			if mode == "merge" {
				want = "local instructions\n"
			}
			for i, id := range []string{a, b} {
				require.Equal(t, want, string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, id), "AGENT.md"))))
				state, err := workspace.ReadState(f.api.homePath, id)
				require.NoError(t, err)
				require.Equal(t, fmt.Sprintf("B8 lock studio %d", i), state.Workspace.Name, "Replace preserves the target's name")
			}
		})
	}
}
