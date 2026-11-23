package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/stretchr/testify/require"
)

// b2ApplyID is the client-supplied import_id every B2 apply and recovery test
// uses (spec B2-S-055: the client UUID is the durable operation identity).
const b2ApplyID = "66666666-6666-4666-8666-666666666666"

// b2ApplyIDBody is the apply request body naming b2ApplyID, with no plan digest.
func b2ApplyIDBody(t *testing.T, ws string) string {
	t.Helper()
	return b2ApplyBody(t, ws, b2ApplyID, "")
}

// b2DirNames lists the entry names of dir, sorted; an absent dir is empty.
func b2DirNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{}
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// b2RequireApplyItemsGone asserts that none of the record's items leaves a
// record, a pending record, a folder or a team entry behind.
func b2RequireApplyItemsGone(t *testing.T, api *restAPI, ws string, doc map[string]any) {
	t.Helper()
	rows, ok := doc["items"].([]any)
	require.True(t, ok, "the record lists its items")
	for _, raw := range rows {
		id := b2String(t, raw.(map[string]any), "new_id")
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(api.homePath), id+".json"))
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(api.homePath), id+".pending"))
		require.NoDirExists(t, filepath.Join(api.homePath, "agents", id))
		require.NotContains(t, workspaceTeam(t, api.homePath, ws), id)
		b2RequireNoEdges(t, api.homePath, ws, id)
	}
}
