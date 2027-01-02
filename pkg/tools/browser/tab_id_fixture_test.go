package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func testListedTabIDAt(t *testing.T, result map[string]any, collection string, index int) string {
	t.Helper()
	entries, ok := result[collection].([]any)
	require.True(t, ok, "%s must be a list of reachable tabs", collection)
	require.Greater(t, len(entries), index)
	row, ok := entries[index].(map[string]any)
	require.True(t, ok)
	id, ok := row["id"].(string)
	require.True(t, ok, "the selected row must name a tab by ID")
	require.NotEmpty(t, id)
	return id
}

// testTabIDAt translates the target chosen by a positional fixture into the
// stable ID now required at the panel and tool boundaries. An empty result
// lets the command itself validate missing, canceled or fenced fixtures.
func testTabIDAt(m *BrowserManager, sid string, index int) string {
	tabs, _, _ := m.ListTabs(sid)
	if index < 0 || index >= len(tabs) {
		return ""
	}
	return tabs[index].ID
}
