package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// #2162 and cli-minimization-spec.md US-2: a caller may select one turn's model;
// omission means the agent's configured model, not the last selection.
// IDs and replies are synthetic. Both providers use real HTTP adapters.
const (
	choiceAgent   = "mia"
	choiceP1      = "scope-fixture-p1"
	choiceP2      = "scope-fixture-p2"
	choiceDefault = "configured-model"
	choiceX       = "chat-x-model"
	choiceY       = "chat-y-model"
	choiceAnswer  = "provider fixture completed the turn"
	choiceProbe   = "scope-2162-real-file-result"
	choiceWait    = 15 * time.Second // failure bound, not a scheduling mechanism
)

type choiceRequest struct {
	Provider string
	Model    string
}

type choiceToolRound struct {
	first   chan struct{}
	release chan struct{}
}

type choicePeer struct {
	mu       sync.Mutex
	requests map[string][]choiceRequest
	gates    map[string]choiceToolRound // immutable after the peers start
	path     string
}

func (p *choicePeer) serve(t *testing.T, provider string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		var request struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		} // not-wire-format: test at an external model API boundary
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		var marker string
		var sawToolOutput bool
		for _, msg := range request.Messages {
			if msg.Role == "tool" && bytes.Contains(msg.Content, []byte(choiceProbe)) {
				sawToolOutput = true
			}
			if msg.Role == "user" {
				if _, prompt, ok := strings.Cut(string(msg.Content), "[scope2162:"); ok {
					marker, _, _ = strings.Cut(prompt, "]")
				}
			}
		}
		if marker == "" {
			t.Error("provider did not receive a fixture prompt")
			http.Error(w, "missing fixture prompt", http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		p.requests[marker] = append(p.requests[marker], choiceRequest{Provider: provider, Model: request.Model})
		n := len(p.requests[marker])
		p.mu.Unlock()

		message := map[string]any{"role": "assistant", "content": choiceAnswer}
		finish := "stop"
		if gate, toolTurn := p.gates[marker]; toolTurn {
			switch n {
			case 1:
				close(gate.first) // provider entered; this turn cannot advance until released
				select {
				case <-gate.release:
				case <-r.Context().Done():
					return
				}
				args, err := json.Marshal(map[string]string{"path": p.path})
				if err != nil {
					t.Errorf("encode tool arguments: %v", err)
					http.Error(w, "cannot encode tool arguments", http.StatusInternalServerError)
					return
				}
				message = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
					"id": "scope-read-" + marker, "type": "function",
					"function": map[string]any{"name": "read_file", "arguments": string(args)},
				}}}
				finish = "tool_calls"
			case 2:
				if !sawToolOutput {
					t.Errorf("%s: request 2 did not carry the real file tool result %q", marker, choiceProbe)
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"id": "scope-" + marker, "choices": []any{map[string]any{"message": message, "finish_reason": finish}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		}); err != nil {
			t.Errorf("write scripted provider reply: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (p *choicePeer) requireRequests(t *testing.T, expected map[string][]choiceRequest) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	t.Logf("provider requests: expected=%+v observed=%+v", expected, p.requests)
	require.Equal(t, expected, p.requests, "exact provider and model of every outbound call, grouped by the prompt carried on the wire")
}

type choiceFixture struct {
	al       *AgentLoop
	peer     *choicePeer
	store    *session.UnifiedStore
	entities *agentstore.Store
}

func newChoiceFixture(t *testing.T, gates map[string]choiceToolRound) *choiceFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	work := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(work, 0o700))
	peer := &choicePeer{requests: make(map[string][]choiceRequest), gates: gates, path: "choice-probe.txt"}
	first := peer.serve(t, choiceP1)
	second := peer.serve(t, choiceP2)
	window := 128000 // configured context length for the synthetic models, which have no catalog rows
	agentCfg := config.AgentConfig{
		ID: choiceAgent, Name: "Mia", Type: config.AgentTypeCore, Home: work,
		Model: &config.AgentModelConfig{Provider: choiceP1, Primary: choiceDefault}, ContextWindowOverride: &window,
	}
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, DefaultModel: config.DefaultModel{Provider: choiceP1, Model: choiceDefault}},
			List:     []config.AgentConfig{agentCfg},
		},
		Providers: []*config.ModelConfig{
			{Provider: choiceP1, Protocol: "openai-compatible", Custom: true, APIBase: first.URL + "/v1", Model: choiceDefault, Models: []string{choiceDefault, choiceX}},
			{Provider: choiceP2, Protocol: "openai-compatible", Custom: true, APIBase: second.URL + "/v1", Model: choiceDefault, Models: []string{choiceDefault, choiceY}},
		},
	}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	// Construct the loop's fallback transport from the same local-only rows.
	defaultClient, _, err := providers.CreateProviderFromConfig(cfg.Providers[0])
	require.NoError(t, err)
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustNewAgentLoop(t, cfg, msgBus, defaultClient)
	t.Cleanup(al.Close)
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "inbox")), session.NewLifecycleStore(filepath.Join(home, "lifecycle")))
	mintGenuineBootEpochForLoop(t, al)
	if len(gates) != 0 {
		// Use the real builtin tool and write only the fixture input in the
		// workspace it will actually read from.
		root, err := workspace.EnsureWorkDir(home, testHarnessWorkspaceMembershipID)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(root, peer.path), []byte(choiceProbe), 0o600))
	}
	entities := agentstore.New(home)
	require.NoError(t, entities.Create(choiceAgent, &agentCfg))
	return &choiceFixture{al: al, peer: peer, store: al.GetSessionStore(), entities: entities}
}

func (f *choiceFixture) chatSession(t *testing.T) string {
	t.Helper()
	meta, err := f.store.NewSession(session.SessionTypeChat, "webchat", choiceAgent)
	require.NoError(t, err)
	return meta.ID
}

func choicePrompt(marker string) string { return "[scope2162:" + marker + "]" }

func choiceChat(sid, marker, provider, model string) bus.InboundMessage {
	msg := bus.InboundMessage{
		Channel: "webchat", ChatID: "chat-" + sid, SessionID: sid, Content: choicePrompt(marker),
		Sender: bus.SenderInfo{CanonicalID: "webchat_user"}, GatewayUserID: "daniel",
		UserInitiated: true, OperatorPrompt: true,
	}
	if model != "" {
		msg.Metadata = map[string]string{"model_name": model}
		if provider != "" {
			msg.Metadata["provider"] = provider
		}
	}
	return msg
}

func (f *choiceFixture) turn(t *testing.T, msg bus.InboundMessage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), choiceWait)
	defer cancel()
	answer, _, err := f.al.processMessage(ctx, msg)
	require.NoError(t, err, "%s inbound turn", msg.Channel)
	require.Equal(t, choiceAnswer, answer, "%s turn must complete using the provider fixture", msg.Channel)
}

func TestModelChoice2162_TelegramUsesAgentModelAfterChatOverride(t *testing.T) {
	f := newChoiceFixture(t, nil)
	f.turn(t, choiceChat(f.chatSession(t), "picked", "", choiceX))

	// Stage the bound connector's inbound message through the same admission
	// step AgentLoop.Run uses before dispatching it to processMessage.
	f.al.GetConfig().Channels = map[string]config.ChannelInstanceConfig{
		connInst: {WorkspaceID: testHarnessWorkspaceMembershipID, Identity: &config.ChannelIdentity{Kind: config.ChannelIdentityKindAgent, ID: choiceAgent}},
	}
	f.al.SetAddressDeps(&fakeAddressDeps{eligible: map[string]bool{testHarnessWorkspaceMembershipID + "/" + choiceAgent: true}})
	msg := connMsg("2162-telegram-peer", choicePrompt("telegram"))
	// The fixture starts after BaseChannel.HandleMessage marked the person's input.
	msg.UserInitiated, msg.OperatorPrompt = true, true
	refusal, err := f.al.admitBoundConnectorInputCtx(context.Background(), &msg)
	require.NoError(t, err, "bound Telegram admission")
	require.Empty(t, refusal, "bound Telegram admission must accept the message")
	wantMain, err := session.MainSessionID(testHarnessWorkspaceMembershipID, choiceAgent)
	require.NoError(t, err)
	require.Equal(t, wantMain, msg.SessionID, "bound Telegram intake reached this agent's workspace main")
	// Connector replies use an explicit answer tool. The test only expects the
	// provider call; the plain fixture reply need not be sent back to Telegram.
	ctx, cancel := context.WithTimeout(context.Background(), choiceWait)
	defer cancel()
	_, _, err = f.al.processMessage(ctx, msg)
	require.NoError(t, err)
	f.peer.requireRequests(t, map[string][]choiceRequest{
		"picked": {{choiceP1, choiceX}}, "telegram": {{choiceP1, choiceDefault}},
	})
}

func TestModelChoice2162_ScheduledRunUsesAgentModelAfterChatOverride(t *testing.T) {
	f := newChoiceFixture(t, nil)
	f.turn(t, choiceChat(f.chatSession(t), "picked", "", choiceX))
	meta, err := f.store.NewScheduledSession(choiceAgent)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), choiceWait)
	defer cancel()
	answer, err := f.al.ProcessScheduled(ctx, choiceAgent, meta.ID, choicePrompt("scheduled"), "", "")
	require.NoError(t, err, "real headless scheduled entry point")
	require.Equal(t, choiceAnswer, answer)
	f.peer.requireRequests(t, map[string][]choiceRequest{
		"picked": {{choiceP1, choiceX}}, "scheduled": {{choiceP1, choiceDefault}},
	})
}

func TestModelChoice2162_ParallelChatsKeepTheirModelsThroughToolContinuation(t *testing.T) {
	gates := map[string]choiceToolRound{
		"first":  {first: make(chan struct{}), release: make(chan struct{})},
		"second": {first: make(chan struct{}), release: make(chan struct{})},
	}
	f := newChoiceFixture(t, gates)
	sid1, sid2 := f.chatSession(t), f.chatSession(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*choiceWait)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	type result struct {
		answer string
		err    error
	}
	start := func(msg bus.InboundMessage) <-chan result {
		done := make(chan result, 1)
		workers.Add(1)
		go func() {
			defer workers.Done()
			answer, _, err := f.al.processMessage(ctx, msg)
			done <- result{answer, err}
		}()
		return done
	}
	entered := func(name string, done <-chan result) {
		select {
		case <-gates[name].first:
		case got := <-done:
			t.Fatalf("%s turn returned before its first provider call: reply=%q error=%v", name, got.answer, got.err)
		case <-ctx.Done():
			t.Fatalf("%s never reached its first provider call: %v", name, ctx.Err())
		}
	}
	finish := func(name string, done <-chan result) {
		select {
		case got := <-done:
			require.NoError(t, got.err, "%s turn after release", name)
			require.Equal(t, choiceAnswer, got.answer, "%s turn must complete its tool continuation", name)
		case <-ctx.Done():
			t.Fatalf("%s did not complete after release: %v", name, ctx.Err())
		}
	}
	first := start(choiceChat(sid1, "first", choiceP1, choiceX))
	entered("first", first)
	second := start(choiceChat(sid2, "second", choiceP2, choiceY))
	entered("second", second)
	close(gates["first"].release)
	finish("first", first) // second is still inside its first call during first's continuation
	close(gates["second"].release)
	finish("second", second)
	f.peer.requireRequests(t, map[string][]choiceRequest{
		"first":  {{choiceP1, choiceX}, {choiceP1, choiceX}},
		"second": {{choiceP2, choiceY}, {choiceP2, choiceY}},
	})
}

func TestModelChoice2162_SameChatOmissionUsesAgentModel(t *testing.T) {
	f := newChoiceFixture(t, nil)
	sid := f.chatSession(t)
	f.turn(t, choiceChat(sid, "picked", "", choiceX))
	f.turn(t, choiceChat(sid, "omitted", "", ""))
	f.peer.requireRequests(t, map[string][]choiceRequest{
		"picked": {{choiceP1, choiceX}}, "omitted": {{choiceP1, choiceDefault}},
	})
}

func TestModelChoice2162_OmissionRestoresAgentProviderForSameModel(t *testing.T) {
	f := newChoiceFixture(t, nil)
	f.turn(t, choiceChat(f.chatSession(t), "picked-p2", choiceP2, choiceDefault))
	f.turn(t, choiceChat(f.chatSession(t), "omitted", "", ""))
	f.peer.requireRequests(t, map[string][]choiceRequest{
		"picked-p2": {{choiceP2, choiceDefault}}, "omitted": {{choiceP1, choiceDefault}},
	})
}

func TestModelChoice2162_PickedModelRunsAndIsSavedOnAnswer(t *testing.T) {
	f := newChoiceFixture(t, nil)
	sid := f.chatSession(t)
	f.turn(t, choiceChat(sid, "picked", "", choiceX))
	f.peer.requireRequests(t, map[string][]choiceRequest{"picked": {{choiceP1, choiceX}}})
	entries, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	var answerModels []string
	for _, entry := range entries {
		if entry.Role == "assistant" && entry.Content == choiceAnswer {
			answerModels = append(answerModels, entry.Model)
		}
	}
	t.Logf("saved answer model: expected=[%s] observed=%q", choiceX, answerModels)
	require.Equal(t, []string{choiceX}, answerModels, "the one canonical assistant answer must record the model that answered")
}

func TestModelChoice2162_SavedAgentSettingAppliesToLaterMessages(t *testing.T) {
	f := newChoiceFixture(t, nil)
	sid := f.chatSession(t)
	f.turn(t, choiceChat(sid, "before-save", "", ""))
	_, err := f.entities.Update(choiceAgent, func(row *config.AgentConfig) error {
		row.Model = &config.AgentModelConfig{Provider: choiceP2, Primary: choiceY}
		return nil
	})
	require.NoError(t, err, "persist the deliberate agent model setting")
	saved, err := f.entities.Get(choiceAgent)
	require.NoError(t, err, "read back the saved agent entity")
	cfg, err := f.al.GetConfig().Clone()
	require.NoError(t, err)
	cfg.Agents.List = []config.AgentConfig{*saved}
	_, err = f.al.UpsertAgentFast(cfg, choiceAgent)
	require.NoError(t, err, "apply the saved entity through the real registry update used by agent settings")
	f.turn(t, choiceChat(sid, "after-save-same-chat", "", ""))
	f.turn(t, choiceChat(f.chatSession(t), "after-save-new-chat", "", ""))
	f.peer.requireRequests(t, map[string][]choiceRequest{
		"before-save": {{choiceP1, choiceDefault}}, "after-save-same-chat": {{choiceP2, choiceY}}, "after-save-new-chat": {{choiceP2, choiceY}},
	})
}
