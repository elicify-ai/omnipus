package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	choice26ParentAgent   = "mia"
	choice26HelperAgent   = "ray"
	choice26ParentRoute   = "scope26-parent"
	choice26ParentModel   = "scope26-parent-model"
	choice26HelperRoute   = "scope26-configured"
	choice26HelperModel   = "scope26-configured-model"
	choice26PickRoute     = "scope26-picked"
	choice26X             = "scope26-picked-x"
	choice26Y             = "scope26-picked-y"
	choice26Initial       = "[scope26:initial-help]"
	choice26InitialResult = "[scope26:initial-result]"
	choice26Running       = "[scope26:old-instruction]"
	choice26RunningResult = "[scope26:old-answer]"
	choice26Next          = "[scope26:new-instruction]"
	choice26Result        = "[scope26:result-for-owner]"
	choice26Barrier       = "[scope26:intake-barrier]"
	choice26OwnerSaw      = "[scope26:owner-saw-result]"
	choice26ClientID      = "scope26-new-helper-input"
)

type choice26Call struct {
	Provider, Model, Input string
	NewInputCount          int
}

// Stop after the old turn's last steering poll, before the dispatched helper
// can drain pending input or commit a final. In this window the helper is
// still the running generation, not a row-24 terminal revival.
type choice26Boundary struct {
	mu               sync.Mutex
	target           string
	entered, release chan struct{}
}

func (g *choice26Boundary) arm(target string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.target = target
}

func (g *choice26Boundary) Observe(boundary steer.Boundary, id string, _ steer.Audience) {
	g.mu.Lock()
	gate := g.target != "" && boundary == steer.BoundaryFinalReply && id == g.target
	if gate {
		g.target = ""
		close(g.entered)
	}
	g.mu.Unlock()
	if gate {
		<-g.release
	}
}

func choice26Provider(t *testing.T, route, model string, models []string, calls chan<- choice26Call) *config.ModelConfig {
	t.Helper()
	response := map[string]string{
		choice26Initial:       choice26InitialResult,
		choice26InitialResult: "[scope26:owner-saw-first-result]",
		choice26Running:       choice26RunningResult,
		choice26Next:          choice26Result,
		choice26Result:        choice26OwnerSaw,
		choice26Barrier:       "[scope26:barrier-answer]",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string `json:"model"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		} // not-wire-format: external model transport
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode helper provider request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		call := choice26Call{Provider: route, Model: request.Model}
		for _, msg := range request.Messages {
			if msg.Role != "user" {
				continue
			}
			call.NewInputCount += strings.Count(msg.Content, choice26Next)
			for _, marker := range []string{choice26Initial, choice26InitialResult, choice26Running, choice26Next, choice26Result, choice26Barrier} {
				if strings.Contains(msg.Content, marker) {
					call.Input = marker
				}
			}
		}
		select {
		case calls <- call:
		case <-r.Context().Done():
			return
		}
		answer, ok := response[call.Input]
		if !ok {
			t.Errorf("unrecognised helper provider input: %+v", call)
			http.Error(w, "missing provider marker", http.StatusBadRequest)
			return
		}
		key := "message"
		if request.Stream {
			key = "delta"
		}
		body, err := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"index": 0, key: map[string]string{"role": "assistant", "content": answer}, "finish_reason": "stop",
		}}})
		if err != nil {
			t.Errorf("encode helper provider response: %v", err)
			http.Error(w, "cannot encode", http.StatusInternalServerError)
			return
		}
		if request.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, err = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", body)
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, err = w.Write(body)
		}
		if err != nil {
			t.Errorf("write helper provider response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return &config.ModelConfig{Provider: route, Protocol: "openai-compatible", Custom: true, APIBase: server.URL + "/v1", Model: model, Models: models}
}

func choice26Setup(t *testing.T, calls chan<- choice26Call, gate *choice26Boundary) *effortProductionTurn {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "workspace")
	window := 128000
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, DefaultModel: config.DefaultModel{Provider: choice26ParentRoute, Model: choice26ParentModel}, MaxTokens: 4096},
			List: []config.AgentConfig{
				{ID: choice26ParentAgent, Type: config.AgentTypeCore, Home: work, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: choice26ParentRoute, Primary: choice26ParentModel}},
				{ID: choice26HelperAgent, Type: config.AgentTypeCustom, Home: work, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: choice26HelperRoute, Primary: choice26HelperModel}},
			},
		},
		Providers: []*config.ModelConfig{
			choice26Provider(t, choice26ParentRoute, choice26ParentModel, []string{choice26ParentModel}, calls),
			choice26Provider(t, choice26HelperRoute, choice26HelperModel, []string{choice26HelperModel}, calls),
			choice26Provider(t, choice26PickRoute, choice26X, []string{choice26X, choice26Y}, calls),
		},
	}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	f := newEffortProductionTurn(t, cfg)
	f.handler.home = home
	f.wc.userID = "scope26-owner"
	workspace := testHarnessWorkspaceMembershipID
	require.NoError(t, f.al.GetSessionStore().SetMeta(f.sid, session.MetaPatch{Owner: &f.wc.userID, WorkspaceID: &workspace}))
	cls := agent.NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())
	f.al.SetSteerAudienceDeps(agent.NewSteerAudienceResolver(cls), gate, agent.NewSteerUpwardDeliverer())
	return f
}

func TestModelChoice2162Row26_WorkingHelperUsesNextHumanChoice(t *testing.T) {
	for _, tc := range []struct{ name, old, next string }{
		{"26a_explicit_replacement", "", choice26Y},
		{"26b_omission_clears_old_pick", choice26X, ""},
	} {
		t.Run(tc.name, func(t *testing.T) { choice26WorkingHelper(t, tc.old, tc.next) })
	}
}

func choice26WorkingHelper(t *testing.T, old, next string) {
	t.Helper()
	calls := make(chan choice26Call, 16)
	gate := &choice26Boundary{entered: make(chan struct{}), release: make(chan struct{})}
	f := choice26Setup(t, calls, gate)
	release := sync.OnceFunc(func() { close(gate.release) })
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	read := func(want choice26Call) {
		t.Helper()
		select {
		case got := <-calls:
			t.Logf("working helper request: expected=%+v observed=%+v", want, got)
			require.Equal(t, want.Input, got.Input, "fixture must reach the intended real provider call in order")
			assert.Equal(t, want, got, "exact provider, model and new input count")
		case <-ctx.Done():
			t.Fatalf("no provider request for %s", want.Input)
		}
	}
	lifecycle := f.al.GetSessionLifecycleStore()
	launcher := agent.NewSteerLauncher(f.al)
	child, err := launcher.Launch(ctx, steer.LaunchRequest{SteeringSessionID: f.sid, TargetAgentID: choice26HelperAgent, Task: choice26Initial,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "scope26-native-helper"}})
	require.NoError(t, err)
	start, err := launcher.Dispatch(ctx, child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, start.State)
	read(choice26Call{choice26HelperRoute, choice26HelperModel, choice26Initial, 0})
	read(choice26Call{choice26ParentRoute, choice26ParentModel, choice26InitialResult, 0})
	choice26WaitParentAnswer(t, f, "[scope26:owner-saw-first-result]")

	helperConn := makeTestConn()
	helperConn.userID, helperConn.sendCh = f.wc.userID, make(chan []byte, 1024)
	t.Cleanup(helperConn.close)
	bindTestConnToSession(f.handler, "scope26-helper-chat", child.SessionID, helperConn)
	gatewaySend := func(text, model, clientID string) {
		choice := frameEffortChoice{}
		if model != "" {
			choice.provider = choice26PickRoute
		}
		f.handler.handleChatMessageWithChoice(ctx, "scope26-helper-chat", child.SessionID, text, choice26HelperAgent,
			nil, model, choice, testHarnessWorkspaceMembershipID, clientID, nil, nil, helperConn)
	}
	gate.arm(child.SessionID)
	gatewaySend(choice26Running, old, "scope26-old-helper-input")
	read(choice26ExpectedCall(old, choice26Running, 0))
	select {
	case <-gate.entered:
	case <-ctx.Done():
		t.Fatal("the helper did not reach its live finishing boundary")
	}
	running, err := lifecycle.Load(child.SessionID)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleRunning, running.State)
	require.Equal(t, child.Generation+1, running.Generation)

	gatewaySend(choice26Next, next, choice26ClientID)
	// The event pump takes the earlier helper send before this later parent
	// send. Its provider call proves intake advanced, without sleeping or
	// relying on the gateway's earlier "received" acknowledgement.
	f.handler.handleChatMessage(ctx, "effort-production", f.sid, choice26Barrier, choice26ParentAgent, nil, "", "", f.wc)
	read(choice26Call{choice26ParentRoute, choice26ParentModel, choice26Barrier, 0})
	choice26WaitParentAnswer(t, f, "[scope26:barrier-answer]")
	release()
	read(choice26ExpectedCall(next, choice26Next, 1))
	read(choice26Call{choice26ParentRoute, choice26ParentModel, choice26Result, 0})
	choice26WaitParentAnswer(t, f, choice26OwnerSaw)
	choice26CheckPersistence(t, f, child.SessionID, running.Generation)
	assert.Empty(t, calls, "no duplicated or unexpected provider call after the handback")
}

func choice26ExpectedCall(model, input string, count int) choice26Call {
	if model == "" {
		return choice26Call{choice26HelperRoute, choice26HelperModel, input, count}
	}
	return choice26Call{choice26PickRoute, model, input, count}
}

func choice26WaitParentAnswer(t *testing.T, f *effortProductionTurn, answer string) {
	t.Helper()
	// The steered-system wake does not use the ordinary outbound channel.
	// Its durable assistant entry proves the routed owner turn completed.
	require.Eventually(t, func() bool {
		rows, err := f.al.GetSessionStore().ReadTranscript(f.sid)
		if err != nil {
			t.Errorf("read actual owner transcript: %v", err)
			return false
		}
		for _, row := range rows {
			if row.Role == "assistant" && row.Content == answer {
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "owner's actual turn wrote its reply %s", answer)
}

func choice26CheckPersistence(t *testing.T, f *effortProductionTurn, childID string, generation int) {
	t.Helper()
	entries, err := f.al.GetSessionStore().ReadTranscript(childID)
	require.NoError(t, err)
	var input, oldAnswer, nextAnswer int
	for _, row := range entries {
		switch {
		case row.Role == "user" && row.Content == choice26Next:
			input++
			assert.Equal(t, choice26ClientID, row.ClientMessageID)
		case row.Role == "assistant" && row.Content == choice26RunningResult:
			oldAnswer++
		case row.Role == "assistant" && row.Content == choice26Result:
			nextAnswer++
		}
	}
	assert.Equal(t, 1, input, "the gateway's person message was durably stored once")
	assert.Equal(t, 1, oldAnswer, "the original working turn produced its own answer")
	assert.Equal(t, 1, nextAnswer, "the following helper turn produced exactly one answer")
	completed, err := f.al.GetSessionLifecycleStore().Load(childID)
	require.NoError(t, err)
	assert.Equal(t, generation, completed.Generation, "the live input did not mint another revival")
	assert.Equal(t, session.LifecycleCompleted, completed.State)
	inbox, err := f.al.GetMessageInboxStore().Entries(f.sid)
	require.NoError(t, err)
	var finalCopies int
	for _, entry := range inbox {
		if entry.Kind != session.InboxEntryMessage || entry.Message == nil {
			continue
		}
		kind, err := entry.Message.Discriminator()
		require.NoError(t, err)
		if kind != string(generated.SessionMessageHandbackKindHandback) {
			continue
		}
		handback, err := entry.Message.AsSessionMessageHandback()
		require.NoError(t, err)
		if handback.SessionId == childID && handback.ResultSoFar == choice26Result {
			assert.Equal(t, generated.SessionMessageHandbackModeFinal, handback.Mode)
			finalCopies++
		}
	}
	assert.Equal(t, 1, finalCopies, "real helper result is in the owner's durable inbox exactly once")
}
