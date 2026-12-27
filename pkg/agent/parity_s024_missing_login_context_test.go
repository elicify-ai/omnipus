package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// S-024.18 / FR-024: the shipped Researcher, its operator-granted permission,
// and its actual delegated session exercise three different asking contexts.
// The model is scripted; policy resolution, launch, tools, page and cards are real.
func TestParity_S024_18_Researcher_Default_AllowedChat_AllowedHelper(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	seed := &config.Config{}
	coreagent.SeedConfig(seed)
	cfg, err := w.al.GetConfig().Clone()
	require.NoError(t, err)
	var researcher *config.AgentConfig
	for _, candidate := range seed.Agents.List {
		if candidate.ID == string(coreagent.IDResearcher) {
			shipped := candidate
			researcher = &shipped
			break
		}
	}
	require.NotNil(t, researcher, "fixture: use the shipped Researcher, not an invented policy map")
	cfg.Agents.List = append(cfg.Agents.List, *researcher)
	seedTestWorkspaceMembershipForIDs(t, []string{"mia", "researcher"})
	seedDefaultDelegationGraph(t, config.OmnipusHomeDir(), []string{"mia", "researcher"})
	_, err = w.al.UpsertAgentFast(cfg, "researcher")
	require.NoError(t, err, "fixture: register and wire the seeded Researcher")
	// Upsert rebuilds the browser wiring. Restore this fixture's real headless
	// browser and local-site access before a Researcher turn starts.
	w.mountBrowser(t)
	policy, known := w.al.ResolveRegisteredToolPolicy("researcher", "request_secret")
	require.True(t, known, "fixture: the Researcher's default policy is registered")
	require.Equal(t, string(config.ToolPolicyDeny), policy, "fixture: no operator grant in the first case")

	site := parityFireSite(pages)
	m40b := "browser_type: " + fmt.Sprintf("no login is saved for %s, and you can't ask for one here. Say so in your answer: a person can store it in a chat with this agent, if request_secret is allowed in its settings, or an agent that may ask can do this step.", site)
	m40 := "browser_type: " + fmt.Sprintf("no login is saved for %s. Ask for it now with request_secret and website \"%s\"; you go on after the person has answered.", site, site)

	t.Run("default_permissions_own_chat_M40b_no_card_empty_field", func(t *testing.T) {
		sid := newTestSteeringSessionOwnedBy(t, w.al, testHarnessWorkspaceMembershipID, "researcher")
		s02418InstallScript(w, sid, pages.MainURL("/login"))
		s02418DispatchChat(t, w, sid)
		s02418AssertResult(t, w, sid, m40b)
	})

	// A person's permission change is applied through the real instance wiring.
	// Every other shipped Researcher policy remains unchanged.
	cfg, err = w.al.GetConfig().Clone()
	require.NoError(t, err)
	for i := range cfg.Agents.List {
		if cfg.Agents.List[i].ID == "researcher" {
			cfg.Agents.List[i].Tools.Builtin.Policies["request_secret"] = config.ToolPolicyAllow
		}
	}
	_, err = w.al.UpsertAgentFast(cfg, "researcher")
	require.NoError(t, err, "fixture: apply the person's request_secret grant")
	w.mountBrowser(t) // The permission save also rebuilds the browser wiring.
	policy, known = w.al.ResolveRegisteredToolPolicy("researcher", "request_secret")
	require.True(t, known)
	require.Equal(t, string(config.ToolPolicyAllow), policy)

	t.Run("allowed_own_chat_M40", func(t *testing.T) {
		sid := newTestSteeringSessionOwnedBy(t, w.al, testHarnessWorkspaceMembershipID, "researcher")
		s02418InstallScript(w, sid, pages.MainURL("/login"))
		s02418DispatchChat(t, w, sid)
		s02418AssertResult(t, w, sid, m40)
	})
	t.Run("same_allowed_researcher_real_helper_of_mia_M40b_no_card", func(t *testing.T) {
		parent := w.chatSession(t)
		launcher := NewSteerLauncher(w.al)
		child, err := launcher.Launch(context.Background(), steer.LaunchRequest{
			SteeringSessionID: parent, TargetAgentID: "researcher",
			Task: "inspect the shop sign-in", Label: "shop sign-in helper",
			Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "s024-18-helper"},
		})
		require.NoError(t, err, "fixture: the real launcher creates Mia's Researcher helper")
		require.NotEqual(t, parent, child.SessionID, "fixture: helper has its own transcript")
		meta, err := w.al.GetSessionStore().GetMeta(child.SessionID)
		require.NoError(t, err)
		require.Equal(t, "researcher", meta.AgentID)
		require.Empty(t, meta.TaskID, "fixture: a helper of a chat, not a task run")
		s02418InstallScript(w, child.SessionID, pages.MainURL("/login"))
		_, err = launcher.Dispatch(context.Background(), child.SessionID, child.Generation)
		require.NoError(t, err, "fixture: dispatch reconstructs the real helper's context")
		s02418AssertResult(t, w, child.SessionID, m40b)
	})
}

func s02418InstallScript(w *parityFireWorld, sid, address string) {
	w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-18-open", "browser_navigate", fmt.Sprintf(`{"url":%q}`, address))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-18-type", "browser_type", `{"selector":"#password","saved_login":"password"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-18-read-field", "browser_evaluate", `{"js":"document.getElementById('password').value === ''"}`)}},
		{Content: "The missing-login check is finished.", FinishReason: "stop"},
	})
}

func s02418DispatchChat(t *testing.T, w *parityFireWorld, sid string) {
	t.Helper()
	const text = "inspect the shop sign-in"
	scope := "agent:researcher:session:" + sid
	require.NoError(t, w.al.GetSessionStore().AppendTranscript(sid, session.TranscriptEntry{
		ID: "s024-18-person-" + sid, Role: "user", AgentID: "researcher", Content: text, Timestamp: time.Now().UTC(),
	}))
	require.True(t, w.al.dispatchSessionWorker(scope, bus.InboundMessage{
		Channel: "webchat", ChatID: "chat-" + sid, Content: text, SessionID: sid, SessionKey: scope,
	}), "fixture: a real turn in the Researcher's own chat is admitted")
}

func s02418AssertResult(t *testing.T, w *parityFireWorld, sid, want string) {
	t.Helper()
	// Observe this session's exact final response. The shared chat settle
	// helper addresses Mia's worker and cannot observe Researcher or a helper.
	require.Eventually(t, func() bool {
		entries, err := w.al.GetSessionStore().ReadTranscript(sid)
		if err != nil {
			return false
		}
		for _, entry := range entries {
			if entry.Role == "assistant" && entry.Content == "The missing-login check is finished." {
				return true
			}
		}
		return false
	}, 60*time.Second, 25*time.Millisecond, "fixture: this Researcher session's real scripted turn reached its final answer")
	var field struct {
		Result bool `json:"result"`
	}
	raw := w.provider.resultForCall(sid, "s024-18-read-field")
	require.NotEmpty(t, raw, "fixture: the real password field was inspected before this turn ended")
	require.NoError(t, json.Unmarshal([]byte(talk51Unframed(t, raw)), &field))
	require.True(t, field.Result, "S-024.18: the real password field stays empty")
	interaction, err := w.al.GetSessionStore().ResolveInteractionContext(sid)
	require.NoError(t, err)
	require.Empty(t, w.al.SecretRequests().Snapshot(interaction.Owner, sid), "S-024.18: typing a missing login did not raise a card")
	result := w.provider.resultForCall(sid, "s024-18-type")
	require.NotEmpty(t, result, "fixture: the registered browser_type call reached the next model request")
	require.Equal(t, want, talk51Unframed(t, result), "S-024.18: exact M-40 or M-40b for this permission and chat context")
}
