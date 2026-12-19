package gateway

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// cleanupPackageAgentSessions owns the store a real REST create published.
// These fixtures build their loop before config.json is loaded by the create
// path; that load can select a different home-keyed store from the one the
// original loop owns. AgentInstance.Close deliberately does not close borrowed
// session stores. Capture the actual handle now, even if a later undo removes
// the agent, and stop/join its stats flusher only after the test body finishes.
// No session store is opened, replaced or closed during the assertions.
func cleanupPackageAgentSessions(t *testing.T, api *restAPI, id string) {
	t.Helper()
	instance, ok := api.agentLoop.GetRegistry().GetAgent(id)
	require.True(t, ok, "#2174 cleanup instrument: REST create published agent %s", id)
	store := instance.Sessions
	require.NotNil(t, store, "#2174 cleanup instrument: published agent has its real session store")
	t.Cleanup(func() {
		require.NoError(t, store.Close(), "#2174: close the REST-created fixture's session store and join its stats flusher")
	})
}
