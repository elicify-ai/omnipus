package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPreviewBoot_SharesWebRegistryWithAgentLoop(t *testing.T) {
	api, _ := krbBoot(t, t.TempDir())
	require.NotNil(t, api.devServers, "real boot must provide a registry to the web API")
	const agentID = "mia"
	// Use a reservation without a PID: this test is about registry wiring,
	// not process signalling. The web token must disappear via the loop.
	entry, err := api.devServers.Register(agentID, 3000, 0, "preview boot fixture", 1)
	require.NoError(t, err)
	require.NotNil(t, api.devServers.Lookup(entry.Token), "the web registry must resolve the token before removal")

	api.agentLoop.EndAgentAllowances(agentID)
	require.Eventually(t, func() bool {
		return api.devServers.Lookup(entry.Token) == nil
	}, 3*time.Second, 10*time.Millisecond, "the agent loop must retire the token in the web registry")
}
