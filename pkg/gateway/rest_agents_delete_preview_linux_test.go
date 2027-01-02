//go:build linux

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewDeletion_AgentDeleteReturnsBeforeStoppingOnlyItsOwnPreview(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	api := newTestRestAPIWithHome(t)
	api.agentLoop.SetReloadFunc(func() error {
		defer api.agentLoop.ClearReloadPending()
		return api.refreshConfigAndRewireServices(api.configPath())
	})
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	wirePreviewDeletionRegistry(api, reg)

	// Same request method, URL, revision and handler as the person-facing
	// delete. Authentication is outside the scope of this lifecycle test.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/agents", api.HandleAgents)
	mux.HandleFunc("/api/v1/agents/", api.HandleAgents)
	victim := createPreviewDeletionAgent(t, mux, "Deleted Preview Agent")
	other := createPreviewDeletionAgent(t, mux, "Retained Preview Agent")

	victimFixture := previewprocess.New(t, t.TempDir())
	leader, _ := victimFixture.Start("tree-serve-ignore-child", "0", "spawn", victim.Id)
	victimFixture.Ready("parent")
	victimFixture.Release("spawn")
	listener := victimFixture.Ready("child")
	victimPreview := registerPreviewForDelete(t, reg, victim.Id, leader, victimFixture.Port())

	otherFixture := previewprocess.New(t, t.TempDir())
	otherProcess, _ := otherFixture.Start("serve", "0", "", other.Id)
	otherPreview := registerPreviewForDelete(t, reg, other.Id, otherProcess, otherFixture.Port())

	path := "/api/v1/agents/" + url.PathEscape(victim.Id) + "?" + url.Values{"revision": {victim.Revision}}.Encode()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, path, nil))
	listenerEndedAtReply := listener.Exited()
	require.Equal(t, http.StatusOK, w.Code, "DELETE result: %s", w.Body.String())
	var deletion gen.ConfigurationMutationState
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &deletion))
	require.Equal(t, gen.ConfigurationMutationStatePersistenceStatusComplete, deletion.PersistenceStatus)
	require.Equal(t, gen.ConfigurationMutationStateActivationStatusActive, deletion.ActivationStatus)
	assert.False(t, listenerEndedAtReply, "DELETE waited for an uncooperative preview child to finish stopping")

	// The child ignores TERM; allow the documented 3 s + 2 s stop phases
	// and one second of dispatch headroom after the deletion reply.
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	assert.NoError(t, previewprocess.Until(ctx, func() bool {
		return leader.Exited() && listener.Exited() && reg.Lookup(victimPreview.Token) == nil
	}), "deletion must retire its own registration and stop both its leader and child")
	assert.NoError(t, previewprocess.BindError(victimPreview.Port), "deleted agent's preview port must be bindable")
	assert.False(t, otherProcess.Exited(), "unrelated agent's preview process stopped")
	live := reg.Lookup(otherPreview.Token)
	require.NotNil(t, live, "unrelated agent's preview registration disappeared")
	assert.Equal(t, other.Id, live.AgentID)
	body, err := previewprocess.HTTPBody(otherPreview.Port)
	require.NoError(t, err, "unrelated agent's preview must still answer")
	assert.Equal(t, other.Id, body)
}

func wirePreviewDeletionRegistry(api *restAPI, reg *sandbox.DevServerRegistry) {
	api.devServers = reg
	api.agentLoop.WireTier13Deps(agent.Tier13Deps{DevServerRegistry: reg})
}

func createPreviewDeletionAgent(t *testing.T, handler http.Handler, name string) gen.Agent {
	t.Helper()
	data, err := json.Marshal(map[string]string{
		"name": name, "type": "Main", "model": "claude-sonnet-4-6", "soul": "Preview lifecycle fixture.",
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code, "create fixture agent: %s", w.Body.String())
	var created gen.Agent
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotEmpty(t, created.Id)
	require.NotEmpty(t, created.Revision)
	return created
}

func registerPreviewForDelete(t *testing.T, reg *sandbox.DevServerRegistry, agentID string, leader *previewprocess.Process, port int32) *sandbox.DevServerRegistration {
	t.Helper()
	previewprocess.RequireListening(t, port, agentID)
	const command = "npm run dev"
	entry, err := reg.Register(agentID, port, leader.PID, command, 2)
	require.NoError(t, err)
	// Let the PID-scoped fixture own cleanup even if a test assertion aborts.
	t.Cleanup(func() { reg.ConfirmReservation(entry.Token, 0, command) })
	return entry
}
