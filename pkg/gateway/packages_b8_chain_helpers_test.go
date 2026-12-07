package gateway

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CA163/164: completion is proved by the real final workspace write, not just
// a successful HTTP envelope. The workspace kind publishes at phase30; its
// phase60 write itself publishes the final team (B6 kind table).
func b8AssertWorkspaceChainComplete(t *testing.T, f *b8GatewayFixture, ref, id string) {
	t.Helper()
	journal, err := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalDone, journal.State)
	var last []omnpkg.JournalItem
	for _, it := range journal.Items {
		if it.Ref == ref && it.Phase == omnpkg.PhaseLast {
			last = append(last, it)
		}
	}
	require.Len(t, last, 1, "exactly the requested workspace's final phase")
	require.Equal(t, id, last[0].Target)
	require.Equal(t, omnpkg.ItemStateWritten, last[0].State, "phase60 actually ran")
	require.NotEmpty(t, last[0].WrittenFingerprint, "no empty revision proves completion")
	actual, err := workspace.ReadImportState(f.api.homePath, id)
	require.NoError(t, err)
	require.Equal(t, actual.Combined, last[0].WrittenFingerprint, "the durable final fingerprint describes the actual final workspace")
}

// New IDs are nondeterministic. Bind each to its independently chosen source
// and name, then cross-check the actual published store and the item row.
func b8ChainCreatedIDs(t *testing.T, f *b8GatewayFixture, result gen.PackageImportResult, want map[string]string, ws string) map[string]string {
	t.Helper()
	require.Len(t, result.Created, len(want))
	got := make(map[string]string, len(want))
	seen := make(map[string]bool, len(want))
	for _, row := range result.Created {
		name, known := want[row.SourceId]
		require.True(t, known, "no unexpected source in Created: %s", row.SourceId)
		require.NotContains(t, got, row.SourceId, "no duplicate source")
		require.Equal(t, name, row.Name)
		require.Equal(t, "agent", row.Type)
		require.Equal(t, ws, row.WorkspaceId)
		require.NotEmpty(t, row.NewId)
		require.NotContains(t, want, row.NewId, "Add never reuses any source ID")
		require.False(t, seen[row.NewId], "each added agent gets its own ID")
		seen[row.NewId] = true
		got[row.SourceId] = row.NewId
		item := b8Row(t, result.Items, "agent:"+row.SourceId)
		require.Equal(t, "add", string(item.Action))
		require.NotNil(t, item.NewId)
		require.Equal(t, row.NewId, *item.NewId)
		stored, err := agentstore.New(f.api.homePath).Get(row.NewId)
		require.NoError(t, err, "Created means an actual published agent")
		require.Equal(t, row.NewId, stored.ID)
		require.Equal(t, name, stored.Name)
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), row.NewId+".pending"))
	}
	return got
}

func b8ChainPersonUndo(t *testing.T, f *b8GatewayFixture) {
	t.Helper()
	undone := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
	require.Equal(t, http.StatusOK, undone.Code, "actual person inverse; body=%s", undone.Body)
	var answer gen.PackageImportUndoResult
	require.NoError(t, json.Unmarshal(undone.Body, &answer))
	require.Empty(t, answer.KeptItems, "untouched owned additions and writes are all reversible")
}

func b8ChainCatalogIDs(t *testing.T, home string) []string {
	t.Helper()
	agents, skipped, err := agentstore.New(home).List()
	require.NoError(t, err)
	require.Empty(t, skipped, "unreadable records are not proof of absence")
	ids := make([]string, 0, len(agents))
	for _, agent := range agents {
		ids = append(ids, agent.ID)
	}
	return ids
}
