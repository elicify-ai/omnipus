package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	stoppedChoiceInput = "[scope2162:stopped-helper-input]"
	stoppedChoicePad   = "  \n" + stoppedChoiceInput + "\n  "
	stoppedChoiceStart = "[scope2162:initial-stop-target]"
	stoppedChoiceLimit = 4096
)

type stoppedChoiceCall struct {
	Provider, Model string
	Limit, Copies   int
	Initial         bool
}

type stoppedChoiceFixture struct {
	*effortProductionTurn
	child *session.LifecycleRecord
	conn  *wsConn
	calls <-chan stoppedChoiceCall
}

func TestModelChoice2162Row40_RefusedRevivalKeepsPaddedPersonInputOnce(t *testing.T) {
	f := newStoppedChoiceFixture(t)
	generation := f.child.Generation
	f.send(t, stoppedChoicePad, "removed-provider", "removed-model", "refused", generation, agent.TurnEndStatusError, string(agent.CodeModelUnavailable))
	assert.Empty(t, f.calls, "the restarted helper's refused selection must not call a model")
	f.countSaved(t, 1, "after unavailable-model refusal")
	f.send(t, "[scope2162:next-valid-after-helper-refusal]", choice26PickRoute, choice26X, "next-valid", generation+1, agent.TurnEndStatusCompleted, "")
	f.countRequest(t, 1, "later valid request")
	f.countSaved(t, 1, "after the later valid request")
}

func TestModelChoice2162Row40b_ValidRevivalSendsPaddedPersonInputOnce(t *testing.T) {
	f := newStoppedChoiceFixture(t)
	f.send(t, stoppedChoicePad, choice26PickRoute, choice26X, "valid", f.child.Generation, agent.TurnEndStatusCompleted, "")
	f.countRequest(t, 1, "valid restart request")
	f.countSaved(t, 1, "after valid restart")
}

func TestModelChoice2162Row40c_SeparateEqualPersonInputsBothReachModel(t *testing.T) {
	f := newStoppedChoiceFixture(t)
	generation := f.child.Generation
	f.send(t, stoppedChoicePad, choice26PickRoute, choice26X, "first-deliberate", generation, agent.TurnEndStatusCompleted, "")
	f.countRequest(t, 1, "first deliberate message")
	f.countSaved(t, 1, "after first deliberate message")
	f.send(t, "\n "+stoppedChoiceInput+" \n", choice26PickRoute, choice26X, "second-deliberate", generation+1, agent.TurnEndStatusCompleted, "")
	f.countRequest(t, 2, "second deliberate message")
	f.countSaved(t, 2, "after second deliberate message")
}

func newStoppedChoiceFixture(t *testing.T) *stoppedChoiceFixture {
	t.Helper()
	calls := make(chan stoppedChoiceCall, 16)
	parent := httptest.NewServer(openAIChatCompletion("ANSWER-scope2162-parent"))
	t.Cleanup(parent.Close)
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "workspace")
	window := 128000
	initialRelease := make(chan struct{})
	release := sync.OnceFunc(func() { close(initialRelease) })
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, DefaultModel: config.DefaultModel{Provider: choice26ParentRoute, Model: choice26ParentModel}, MaxTokens: stoppedChoiceLimit},
			List: []config.AgentConfig{
				{ID: choice26ParentAgent, Type: config.AgentTypeCore, Home: work, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: choice26ParentRoute, Primary: choice26ParentModel}},
				{ID: choice26HelperAgent, Type: config.AgentTypeCustom, Home: work, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: choice26HelperRoute, Primary: choice26HelperModel}},
			},
		},
		Providers: []*config.ModelConfig{
			{Provider: choice26ParentRoute, Protocol: "openai-compatible", Custom: true, APIBase: parent.URL + "/v1", Model: choice26ParentModel, Models: []string{choice26ParentModel}},
			stoppedChoiceProvider(t, choice26HelperRoute, choice26HelperModel, calls, initialRelease),
			stoppedChoiceProvider(t, choice26PickRoute, choice26X, calls, nil),
		},
	}
	defer release() // Release the provider even if the fixture fails before Stop.
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	f := newEffortProductionTurn(t, cfg)
	f.handler.home = home
	f.wc.userID = "scope2162-stop-owner"
	workspace := testHarnessWorkspaceMembershipID
	require.NoError(t, f.al.GetSessionStore().SetMeta(f.sid, session.MetaPatch{Owner: &f.wc.userID, WorkspaceID: &workspace}))
	cls := agent.NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())
	f.al.SetSteerAudienceDeps(agent.NewSteerAudienceResolver(cls), steer.NopBoundaryObserver{}, agent.NewSteerUpwardDeliverer())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	launcher := agent.NewSteerLauncher(f.al)
	child, err := launcher.Launch(ctx, steer.LaunchRequest{SteeringSessionID: f.sid, TargetAgentID: choice26HelperAgent, Task: stoppedChoiceStart,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "scope2162-stopped-helper"}})
	require.NoError(t, err)
	dispatched, err := launcher.Dispatch(ctx, child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, dispatched.State)
	select {
	case call := <-calls:
		require.Equal(t, stoppedChoiceCall{Provider: choice26HelperRoute, Model: choice26HelperModel, Limit: stoppedChoiceLimit, Initial: true}, call, "instrument: original native helper is at a real model request")
	case <-ctx.Done():
		t.Fatalf("initial helper never reached its model: %v", ctx.Err())
	}
	stopped, err := f.al.StopSession(ctx, agent.StopRequest{SessionID: child.SessionID, Channel: "webchat", By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: f.wc.userID}})
	require.NoError(t, err)
	require.NoError(t, stopped.RootErr)
	require.Empty(t, stopped.Report.Unreachable)
	require.Empty(t, f.al.AwaitStoppedTurns(ctx, []string{child.SessionID}), "the old execution must exit before the person writes")
	record := await2162LandedStop(t, f.al.GetSessionLifecycleStore(), child.SessionID)
	conn := makeTestConn()
	conn.userID, conn.sendCh = f.wc.userID, make(chan []byte, 1024)
	t.Cleanup(conn.close)
	bindTestConnToSession(f.handler, "scope2162-stopped-helper-chat", child.SessionID, conn)
	return &stoppedChoiceFixture{effortProductionTurn: f, child: record, conn: conn, calls: calls}
}

// AwaitStoppedTurns observes execution exit; the lifecycle commit can follow it.
func await2162LandedStop(t *testing.T, lifecycle *session.LifecycleStore, sid string) *session.LifecycleRecord {
	t.Helper()
	var landed *session.LifecycleRecord
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		record, err := lifecycle.Load(sid)
		if !assert.NoError(c, err) || !assert.NotNil(c, record) {
			return
		}
		stopped := assert.Equal(c, session.LifecycleStopped, record.State, "the real Stop must land before the test restarts the helper")
		fenceCleared := assert.Nil(c, record.Stop, "the Stop fence must have landed")
		if stopped && fenceCleared {
			landed = record
		}
	}, 5*time.Second, 10*time.Millisecond, "the actual Stop must land and clear its fence before the person writes")
	return landed
}

func stoppedChoiceProvider(t *testing.T, route, model string, calls chan<- stoppedChoiceCall, initialRelease <-chan struct{}) *config.ModelConfig {
	t.Helper()
	answer := openAIChatCompletion("ANSWER-scope2162-helper")
	var first sync.Once
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string `json:"model"`
			Limit    int    `json:"max_tokens"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		} // not-wire-format: external provider wire fixture
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read helper request: %v", err)
			http.Error(w, "unreadable request", http.StatusBadRequest)
			return
		}
		if err = json.Unmarshal(raw, &request); err != nil {
			t.Errorf("decode helper request: fixture requires string content and cannot count multipart content: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		call := stoppedChoiceCall{Provider: route, Model: request.Model, Limit: request.Limit}
		for _, msg := range request.Messages {
			if msg.Role != "user" {
				continue
			}
			// Provider normalization can join several user inputs into one message.
			call.Copies += strings.Count(msg.Content, stoppedChoiceInput)
			call.Initial = call.Initial || strings.Contains(msg.Content, stoppedChoiceStart)
		}
		select {
		case calls <- call:
		case <-r.Context().Done():
			return
		}
		hold := false
		first.Do(func() { hold = initialRelease != nil })
		if hold {
			select {
			case <-r.Context().Done():
			case <-initialRelease:
			}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		answer(w, r)
	}))
	t.Cleanup(peer.Close)
	return &config.ModelConfig{Provider: route, Protocol: "openai-compatible", Custom: true, APIBase: peer.URL + "/v1", Model: model, Models: []string{model}}
}

func (f *stoppedChoiceFixture) send(t *testing.T, text, provider, model, clientID string, generation int, outcome agent.TurnEndStatus, wantCode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sid := f.child.SessionID
	lifecycle := f.al.GetSessionLifecycleStore()
	before, err := lifecycle.Load(sid)
	require.NoError(t, err)
	require.NotNil(t, before)
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	f.handler.handleChatMessageWithChoice(ctx, "scope2162-stopped-helper-chat", sid, text, choice26HelperAgent,
		nil, model, frameEffortChoice{provider: provider}, testHarnessWorkspaceMembershipID, "scope2162-"+clientID, nil, nil, f.conn)
	var codes []string
	done := false
	for !done {
		select {
		case event := <-sub.C:
			// Use the producing helper, not the payload's routing session.
			if event.Meta.SessionKey != sid || event.Meta.AgentID != f.child.AgentID {
				continue
			}
			switch payload := event.Payload.(type) {
			case agent.ErrorPayload:
				if event.Kind == agent.EventKindError && payload.Message != "" {
					codes = append(codes, payload.Code)
				}
			case agent.TurnEndPayload:
				if event.Kind == agent.EventKindTurnEnd {
					require.Equal(t, outcome, payload.Status, "the restarted helper must enter its turn, not refuse at admission")
					done = true
				}
			}
		case <-ctx.Done():
			t.Fatalf("never saw the helper's turn end for %s (child %s, generation %d): %v", clientID, sid, generation, ctx.Err())
		}
	}
	if wantCode == "" {
		require.Empty(t, codes, "a healthy revived turn must not emit an error")
	} else {
		require.Contains(t, codes, wantCode, "refusal must come from model selection after revival")
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		record, loadErr := lifecycle.Load(sid)
		if assert.NoError(c, loadErr) && assert.NotNil(c, record) {
			// D2: resume from a landed Stop keeps the generation but runs anew.
			assert.Equal(c, generation, record.Generation)
			assert.True(c, record.Terminal(), "the actual new execution must settle")
			if assert.NotNil(c, record.ExecutionID, "the completed run must have a durable execution identity") {
				assert.NotEmpty(c, record.ExecutionID.RunID)
				if before.ExecutionID != nil {
					assert.NotEqual(c, before.ExecutionID.RunID, record.ExecutionID.RunID, "a new execution must not reuse the previous run's ID")
				}
			}
		}
		assert.Nil(c, f.al.GetActiveTurnBySession(sid), "no old turn may remain registered before the next send")
	}, 5*time.Second, 10*time.Millisecond, "helper %s must finish generation %d", clientID, generation)
}

func (f *stoppedChoiceFixture) countSaved(t *testing.T, want int, step string) {
	t.Helper()
	history, err := f.al.GetSessionStore().ReadArchive(t.Context(), f.child.SessionID)
	require.NoError(t, err)
	copies := 0
	// ReadArchive returns individual stored model rows, without the provider's joins.
	for _, msg := range history {
		if msg.Role == "user" && strings.TrimSpace(msg.Content) == stoppedChoiceInput {
			copies++
		}
	}
	assert.Equal(t, want, copies, "%s: normalized input count in the helper's durable model history", step)
}

func (f *stoppedChoiceFixture) countRequest(t *testing.T, want int, step string) {
	t.Helper()
	require.Len(t, f.calls, 1, "%s must make exactly one helper provider request", step)
	call := <-f.calls
	assert.Equal(t, choice26PickRoute, call.Provider, "%s: actual provider", step)
	assert.Equal(t, choice26X, call.Model, "%s: actual model", step)
	assert.Equal(t, stoppedChoiceLimit, call.Limit, "%s: actual answer limit", step)
	assert.Equal(t, want, call.Copies, "%s: normalized input count in the actual model request", step)
}
