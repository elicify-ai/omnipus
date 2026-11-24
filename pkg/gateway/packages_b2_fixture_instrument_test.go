package gateway

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// Instrument test for the shared-session fixture of the work-removal tests
// (CHECK F1; spec B2-S-064 "shared-session run" and DB2-35 "chats shared with
// other agents: kept"). It needs no import, so it passes on the base: it shows
// that the fixture's shared chat is, for the live session store the cleanup
// reads, a chat that names two agents, and that its own chat names one.
//
// The classification below is the one the normal delete's session step applies
// (sysagent/tools/agent.go::cascadeDeleteAgentSessions): list the sessions that
// name the agent through the loop's one live store, delete one whose AgentIDs is
// exactly the agent, keep any other. The first version of the fixture edited
// meta.json only; the live store kept its cached one-agent entry, so the cleanup
// would have deleted the "shared" chat and the test would still have been green.
func TestPackagesB2UseChatFixtureIsSeenAsOwnOrSharedByTheLiveStore(t *testing.T) {
	api := packageAPI(t)
	const id = "b2-fixture-agent"
	store := api.agentLoop.GetSessionStore()
	require.NotNil(t, store)

	own := b2UseChat(t, api, id, false)
	shared := b2UseChat(t, api, id, true)

	listed, err := store.ListSessionsFiltered(func(m *session.UnifiedMeta) bool {
		for _, agent := range m.AgentIDs {
			if agent == id {
				return true
			}
		}
		return false
	})
	require.NoError(t, err)
	agentsByFolder := map[string][]string{}
	for _, m := range listed {
		agentsByFolder[filepath.Join(store.BaseDir(), m.ID)] = m.AgentIDs
	}
	require.Equal(t, map[string][]string{own: {id}, shared: {id, b2OtherAgent}}, agentsByFolder,
		"the live store names one agent for the agent's own chat and two for the shared chat: the cleanup deletes the first and keeps the second")
}
