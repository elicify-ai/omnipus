package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	choiceExtHelper  = "scope-helper"
	choiceExtLarge   = 128000
	choiceExtSmall   = 16384 // FR-005b example: this window clamps 16,384 output tokens to 4,096.
	choiceExtLimit   = 16384
	choiceExtClamped = 4096
	choiceExtHistory = "SCOPE-2162-LONG-CHAT-HISTORY"
)

type choiceExtCall struct {
	choiceRequest
	Limit      int
	History    bool
	FileResult bool
}

type choiceExtPeer struct {
	mu    sync.Mutex
	calls map[string][]choiceExtCall
	reply func(*http.Request, string, int) (content, name, args string)
}

func (p *choiceExtPeer) serve(t *testing.T, provider string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string `json:"model"`
			Limit    int    `json:"max_tokens"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		} // not-wire-format: external provider wire fixture
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		got := choiceExtCall{choiceRequest: choiceRequest{Provider: provider, Model: request.Model}, Limit: request.Limit}
		marker := ""
		for _, msg := range request.Messages {
			text := string(msg.Content)
			if msg.Role == "tool" && strings.Contains(text, choiceProbe) {
				got.FileResult = true
			}
			if msg.Role != "user" {
				continue
			}
			if strings.Contains(text, choiceExtHistory) {
				got.History = true
			}
			if _, prompt, ok := strings.Cut(text, "[scope2162:"); ok {
				marker, _, _ = strings.Cut(prompt, "]")
			}
		}
		if marker == "" {
			t.Error("no marked input reached the provider")
			http.Error(w, "missing input", http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		p.calls[marker] = append(p.calls[marker], got)
		n := len(p.calls[marker])
		p.mu.Unlock()

		content, name, args := choiceAnswer, "", ""
		if p.reply != nil {
			content, name, args = p.reply(r, marker, n)
		}
		if r.Context().Err() != nil {
			return
		}
		message := map[string]any{"role": "assistant", "content": content}
		finish := "stop"
		if name != "" {
			message["tool_calls"] = []any{map[string]any{
				"id": "scope-" + marker + "-tool", "type": "function",
				"function": map[string]any{"name": name, "arguments": args},
			}}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"id": "scope-" + marker, "choices": []any{map[string]any{"message": message, "finish_reason": finish}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		}); err != nil {
			t.Errorf("write provider reply: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func (p *choiceExtPeer) assertCalls(t *testing.T, marker string, want ...choiceExtCall) {
	t.Helper()
	p.mu.Lock()
	got := append([]choiceExtCall(nil), p.calls[marker]...)
	p.mu.Unlock()
	t.Logf("%s provider requests: expected=%+v observed=%+v", marker, want, got)
	assert.Equal(t, want, got, marker+": exact outbound model, provider, limit and history")
}

func choiceExtExpected(provider, model string, limit int) choiceExtCall {
	return choiceExtCall{choiceRequest: choiceRequest{Provider: provider, Model: model}, Limit: limit}
}

type choiceExtFixture struct {
	choiceFixture
	home     string
	cfg      *config.Config
	bus      *bus.MessageBus
	boot     *session.BootEpochStore
	stopLoop func()
}

func newChoiceExtFixture(t *testing.T, p *choiceExtPeer) *choiceExtFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	stubMemory(t, false, true)
	work := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(work, 0o700))
	p.calls = make(map[string][]choiceExtCall)
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, DefaultModel: config.DefaultModel{Provider: choiceP1, Model: choiceDefault}, MaxTokens: choiceExtLimit},
			List: []config.AgentConfig{
				{ID: choiceAgent, Name: "Mia", Type: config.AgentTypeCore, Home: work, Model: &config.AgentModelConfig{Provider: choiceP1, Primary: choiceDefault}},
				{ID: choiceExtHelper, Name: "Fixture helper", Type: config.AgentTypeCore, Home: work, Model: &config.AgentModelConfig{Provider: choiceP1, Primary: choiceDefault}},
			},
		},
		Providers: []*config.ModelConfig{
			{Provider: choiceP1, Protocol: "openai-compatible", Custom: true, APIBase: p.serve(t, choiceP1), Model: choiceDefault, Models: []string{choiceDefault}},
			{Provider: choiceP2, Protocol: "openai-compatible", Custom: true, APIBase: p.serve(t, choiceP2), Model: choiceX, Models: []string{choiceX}},
		},
	}
	cfg.Context.DefaultContextWindow = intPtr(choiceExtLarge)
	cfg.Context.ModelOverrides = []config.ContextModelOverride{{Provider: choiceP2, Model: choiceX, ContextWindow: choiceExtSmall}}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	cfg.Sandbox.ToolPolicies["delegate"] = "allow"
	f := &choiceExtFixture{home: home, cfg: cfg}
	f.open(t)
	return f
}

func (f *choiceExtFixture) open(t *testing.T) {
	t.Helper()
	cfg, err := f.cfg.Clone()
	require.NoError(t, err)
	client, _, err := providers.CreateProviderFromConfig(cfg.Providers[0])
	require.NoError(t, err)
	b := bus.NewMessageBus()
	t.Cleanup(b.Close)
	al := mustNewAgentLoop(t, cfg, b, client)
	f.bus, f.al, f.store = b, al, al.GetSessionStore()
	f.stopLoop = sync.OnceFunc(func() { al.Stop(); al.Close() })
	t.Cleanup(f.stopLoop)
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(f.home, "inbox")), session.NewLifecycleStore(filepath.Join(f.home, "lifecycle")))
	f.boot = mintGenuineBootEpochForLoop(t, al)
	pwWireRuntime(t, al)
}

// Model transport and the final handoff are independent boundaries. This
// simulates exit after the final is committed but before publication; boot
// must publish the real persisted outcome, not a fixture-created wake.
type choiceExtLostHandoff struct{ steer.UpwardDeliverer }

func (d choiceExtLostHandoff) Deliver(ctx context.Context, event steer.UpwardEvent) (steer.Delivery, error) {
	if event.Outcome == steer.OutcomeFinalAnswer {
		return steer.Delivery{}, errors.New("test: transport unavailable before sending the committed final")
	}
	return d.UpwardDeliverer.Deliver(ctx, event)
}

func choiceExtHelperWake(t *testing.T, restart bool) {
	t.Helper()
	helpEntered, helpRelease := make(chan struct{}), make(chan struct{})
	p := &choiceExtPeer{reply: func(r *http.Request, marker string, n int) (string, string, string) {
		switch {
		case marker == "launcher" && n == 1:
			return "", "delegate", `{"action":"run","agent_id":"scope-helper","task":"[scope2162:helper]","label":"Fixture helper"}`
		case marker == "helper":
			if n == 1 {
				close(helpEntered)
			}
			select {
			case <-helpRelease:
			case <-r.Context().Done():
			}
			return choicePrompt("handback"), "", ""
		default:
			return choiceAnswer, "", ""
		}
	}}
	f := newChoiceExtFixture(t, p)
	if restart {
		f.al.SetSteerAudienceDeps(f.al.getSteerAudienceResolver(), steer.NopBoundaryObserver{}, choiceExtLostHandoff{f.al.getUpwardDeliverer()})
	}
	release := sync.OnceFunc(func() { close(helpRelease) })
	defer release()
	parent := f.chatSession(t)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(parent, session.MetaPatch{WorkspaceID: &ws}))
	f.turn(t, choiceChat(parent, "launcher", choiceP2, choiceX))
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	select {
	case <-helpEntered:
	case <-ctx.Done():
		t.Fatal("real delegate tool did not start its helper")
	}
	release()
	joinGoalFixtureRuns(t, f.al)
	children, err := f.al.GetSessionLifecycleStore().List(session.LifecycleFilter{SteeringSessionID: parent})
	require.NoError(t, err)
	require.Len(t, children, 1, "real delegate tool created exactly one child")
	child := children[0]
	require.Equal(t, session.LifecycleCompleted, child.State, "the helper committed a final result")
	require.NotNil(t, child.FinalDelivery)
	if restart {
		select {
		case msg := <-f.bus.InboundChan():
			t.Fatalf("final escaped before restart: %q", msg.Content)
		default:
		}
		before := f.store
		oldBoot := f.boot.Current()
		f.stopLoop()
		f.open(t)
		require.NotSame(t, before, f.store)
		require.Equal(t, before.BaseDir(), f.store.BaseDir(), "restart reopens the prior chat history")
		require.Greater(t, f.boot.Current(), oldBoot)
		r := SteerBootRecovery{Lifecycle: f.al.GetSessionLifecycleStore(), Sessions: f.store, Inbox: f.al.GetMessageInboxStore(),
			Classifier: NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.store), Deliverer: f.al.getUpwardDeliverer(), BootEpoch: f.boot,
			OperatorNotice: func(message string) { t.Log(message) }}
		require.NoError(t, r.Run(ctx), "boot must recover the committed, unpublished helper final")
	}
	select {
	case msg := <-f.bus.InboundChan():
		require.Equal(t, "system", msg.Channel)
		require.Equal(t, parent, msg.AsyncTranscriptSessionID)
		require.Equal(t, child.FinalDelivery.MessageID, msg.Metadata["steer_message_id"])
		require.Contains(t, msg.Content, choicePrompt("handback"), "actual completed helper result, not a new person message")
		f.turn(t, msg)
	case <-ctx.Done():
		t.Fatal("the committed helper final did not publish its real wake")
	}
	f.turn(t, choiceChat(parent, "new-person-message", "", ""))
	p.assertCalls(t, "launcher", choiceExtExpected(choiceP2, choiceX, choiceExtClamped), choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "helper", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
	p.assertCalls(t, "handback", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "new-person-message", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
}

func TestModelChoice2162Row8_HelperOutcomeKeepsChoiceUntilNextMessage(t *testing.T) {
	choiceExtHelperWake(t, false)
}

func TestModelChoice2162Row9_RecoveredHelperOutcomeKeepsChoiceUntilNextMessage(t *testing.T) {
	choiceExtHelperWake(t, true)
}

// This covers the ordinary background notifier. Goal follow-up producers are exercised separately in the goal continuation test.
func TestModelChoice2162Row13_BackgroundResultKeepsChatModel(t *testing.T) {
	p := &choiceExtPeer{}
	f := newChoiceExtFixture(t, p)
	sid := f.chatSession(t)
	first := choiceChat(sid, "picked-before-background", choiceP2, choiceX)
	f.turn(t, first)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	require.NoError(t, f.al.asyncNotifier.Notify(ctx, AsyncNotifyEvent{
		Channel: first.Channel, ChatID: first.ChatID, AgentID: choiceAgent,
		TranscriptSessionID: sid, SourceKind: "fixture_background_result", Content: choicePrompt("background-result"),
	}), "publish through the ordinary asynchronous result notifier")
	select {
	case msg := <-f.bus.InboundChan():
		require.Equal(t, sid, msg.AsyncTranscriptSessionID)
		require.Empty(t, msg.Metadata["steer_message_id"], "this is not the helper-wake branch")
		f.turn(t, msg)
	case <-ctx.Done():
		t.Fatal("background notifier did not publish its input")
	}
	p.assertCalls(t, "picked-before-background", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "background-result", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
}
