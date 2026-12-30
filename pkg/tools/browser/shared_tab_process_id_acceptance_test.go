package browser

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Round 3 §13: the runner takes the first published ID from two fresh
// browser-package processes. This probe also checks stability within a start.
func TestSharedTabIDFromFreshProcessListing(t *testing.T) {
	const set = "restart-fixture"
	m := &BrowserManager{sessions: map[string]*sessionEntry{
		set: {tabs: []*tabEntry{{url: "about:blank"}}},
	}}
	first, active, err := m.ListTabs(set)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Zero(t, active)
	require.NotEmpty(t, first[0].ID)
	require.Equal(t, "about:blank", first[0].URL)

	second, active, err := m.ListTabs(set)
	require.NoError(t, err)
	require.Zero(t, active)
	require.Equal(t, first, second, "listing again does not change an open tab's ID")
	id, err := json.Marshal(first[0].ID)
	require.NoError(t, err)
	t.Logf("FIRST_TAB_ID %s", id)
}
