// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

const (
	cardTool     = "request_secret"
	helperTask   = "SLV-HELPER"
	moreToolsRow = "More tools"
)

// S-052.53: on a fresh installation every agent a person chats with sees the card
// for a login from its first request on. A worker may not raise it and never sees it.
func TestParity_S052_53_AFreshAgentSeesTheCardForALogin(t *testing.T) {
	nsGuardProcess(t)
	home := t.TempDir()
	model := &slvModel{}
	st := nsBootWith(t, home, model)
	slvWireTurnServices(t, st)

	create := st.api.configSnapshotMiddleware(http.HandlerFunc(st.api.HandleAgents))
	w := nsCall(create.ServeHTTP, http.MethodPost, "/api/v1/agents", `{"name":"Shopper","type":"Main","soul":"You shop."}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	created := decodeAgentResp(t, w.Body.Bytes()).Id
	workspaces, err := listWorkspaceFiles(st.rc.homePath)
	require.NoError(t, err)
	require.Len(t, workspaces, 1)
	workspaces[0].CoreTeam = append(workspaces[0].CoreTeam, created)
	require.NoError(t, writeWorkspaceFile(st.rc.homePath, workspaces[0]))
	// The model of the test is set at a start, so the new agent gets it at the next one.
	st.stop()
	st = nsBootWith(t, home, model)
	slvWireWebServe(t, st)
	slvWireTurnServices(t, st)

	for _, agentID := range []string{"mia", "jim", "omnipus", created} {
		requests := slvAsk(t, st, model, agentID)
		require.NotEmpty(t, requests, agentID)
		def, ok := requests[0].defNamed(cardTool)
		require.True(t, ok, "%s: %v", agentID, requests[0].defNames())
		require.NotEmpty(t, def.Function.Parameters, agentID)
		require.Empty(t, requests[0].listing(cardTool), agentID)
	}

	// The helper starts as delegate starts it: a chat of Jim in the workspace, then launch and dispatch.
	loop := st.rc.agentLoop
	classifier := agent.NewSteerRecordClassifier(loop.GetSessionLifecycleStore(), loop.GetSessionStore())
	loop.SetSteerAudienceDeps(agent.NewSteerAudienceResolver(classifier), steer.NopBoundaryObserver{}, agent.NewSteerUpwardDeliverer())
	parent, err := loop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "jim")
	require.NoError(t, err)
	require.NoError(t, loop.GetSessionStore().SetMeta(parent.ID, session.MetaPatch{WorkspaceID: &workspaces[0].ID}))
	launcher := agent.NewSteerLauncher(loop)
	child, err := launcher.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parent.ID, TargetAgentID: "worker", Label: "helper", Task: helperTask,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "help"},
	})
	require.NoError(t, err)
	_, err = launcher.Dispatch(context.Background(), child.SessionID, child.Generation)
	require.NoError(t, err)
	var helper slvRequest
	require.Eventually(t, func() bool {
		model.mu.Lock()
		defer model.mu.Unlock()
		for _, r := range model.reqs {
			if text := r.text(); len(r.defs) > 0 && strings.Contains(text, helperTask) && !strings.Contains(text, slvPrompt) {
				helper = r
				return true
			}
		}
		return false
	}, 60*time.Second, 50*time.Millisecond, "the helper starts\n%s", st.logs)
	_, ok := helper.defNamed(slvFullTool)
	require.True(t, ok, "%v", helper.defNames())
	require.Contains(t, helper.text(), moreToolsRow)
	_, ok = helper.defNamed(cardTool)
	require.False(t, ok, "%v", helper.defNames())
	require.Empty(t, helper.listing(cardTool))
}

// A level that is already saved stays as it is.
func TestParity_S052_53_ASavedLevelStays(t *testing.T) {
	nsGuardProcess(t)
	h := &upgradefix.Home{Dir: t.TempDir()}
	levels := func() string {
		st := nsBootWith(t, h.Dir, &slvModel{})
		defer st.stop()
		return string(uwPermissions(t, st.api).Visibility[cardTool])
	}
	require.Equal(t, config.VisibilityFull, levels())

	path := h.Path(upgradefix.ConfigRel)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, json.Unmarshal(raw, &document))
	saved, ok := document["sandbox"].(map[string]any)["tool_visibility"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, config.VisibilityFull, saved[cardTool])
	saved[cardTool] = config.VisibilityHidden
	raw, err = json.Marshal(document)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	require.Equal(t, config.VisibilityHidden, levels())
}
