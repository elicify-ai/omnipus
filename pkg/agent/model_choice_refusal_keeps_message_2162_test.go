package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type choiceRetentionCall struct {
	pair  choiceExtCall
	texts []string
}

type choiceRetentionPeer struct {
	mu    sync.Mutex
	calls []choiceRetentionCall
}

// Record all requests, including those without a marked user message. The
// continuation or history might put its text in a different role.
func (p *choiceRetentionPeer) endpoint(t *testing.T, provider string, reply func(*http.Request, string, bool) (string, string, string)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		call := choiceRetentionCall{pair: choiceExtExpected(provider, req.Model, req.Limit)}
		lastUser, toolResult := "", false
		for _, msg := range req.Messages {
			text := string(msg.Content)
			call.texts = append(call.texts, text)
			switch msg.Role {
			case "user":
				lastUser, toolResult = text, false
			case "tool":
				toolResult = true
			}
		}
		p.mu.Lock()
		p.calls = append(p.calls, call)
		p.mu.Unlock()

		content, name, args := choiceAnswer, "", ""
		if reply != nil {
			content, name, args = reply(r, lastUser, toolResult)
		}
		if r.Context().Err() != nil {
			return
		}
		message := map[string]any{"role": "assistant", "content": content}
		finish := "stop"
		if name != "" {
			message["tool_calls"] = []any{map[string]any{
				"id": "scope-retained-tool", "type": "function",
				"function": map[string]any{"name": name, "arguments": args},
			}}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"id": "scope-retained-reply", "choices": []any{map[string]any{"message": message, "finish_reason": finish}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		}); err != nil {
			t.Errorf("write provider response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func (p *choiceRetentionPeer) snapshot() []choiceRetentionCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]choiceRetentionCall(nil), p.calls...)
}

func newChoiceRetentionFixture(t *testing.T, reply func(*http.Request, string, bool) (string, string, string)) (*choiceExtFixture, *choiceRetentionPeer) {
	t.Helper()
	f := newChoiceExtFixture(t, &choiceExtPeer{})
	p := &choiceRetentionPeer{}
	f.stopLoop()
	for _, row := range f.cfg.Providers {
		row.APIBase = p.endpoint(t, row.Provider, reply)
	}
	f.open(t)
	return f, p
}

func choiceRetentionRefusal(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer, sid string, code LLMErrorCode, stage string, run func() error) error {
	t.Helper()
	before := len(p.snapshot())
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	err := run()
	assert.Len(t, p.snapshot(), before, "refused turn must not call any configured provider")
	var visible []string
	for _, e := range drainEvents(sub.C) {
		if payload, ok := e.Payload.(ErrorPayload); ok && e.Kind == EventKindError &&
			payload.SessionID == sid && payload.Stage == stage &&
			strings.TrimSpace(payload.Message) != "" {
			visible = append(visible, payload.Code)
		}
	}
	assert.Contains(t, visible, string(code), "refusal must be visible in the affected chat at %s (turn error: %v)", stage, err)
	return err
}

func choiceRetentionNext(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer, sid, token string) {
	t.Helper()
	before := len(p.snapshot())
	f.turn(t, choiceChat(sid, "next-valid-message", choiceP1, choiceDefault))
	got := p.snapshot()[before:]
	require.Len(t, got, 1, "the next valid message must produce exactly one request")
	assert.Equal(t, choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit), got[0].pair, "next valid request: provider, model and answer limit")
	count := 0
	for _, content := range got[0].texts {
		count += strings.Count(content, token)
	}
	assert.Equal(t, 1, count, "next valid request must include the refused input %q exactly once", token)
}

func choiceRetentionSeed(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer) bus.InboundMessage {
	t.Helper()
	first := choiceChat(f.chatSession(t), "initial-pick", choiceP2, choiceX)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(first.SessionID, session.MetaPatch{WorkspaceID: &ws}))
	f.turn(t, first)
	got := p.snapshot()
	require.Len(t, got, 1, "person's initial model choice must reach the provider")
	require.Equal(t, choiceExtExpected(choiceP2, choiceX, choiceExtClamped), got[0].pair)
	return first
}

func choiceRetentionBackground(t *testing.T, f *choiceExtFixture, first bus.InboundMessage, token string) bus.InboundMessage {
	t.Helper()
	msg := drainNotify(t, f.al, f.bus, AsyncNotifyEvent{
		Channel: first.Channel, ChatID: first.ChatID, AgentID: choiceAgent,
		TranscriptSessionID: first.SessionID, SourceKind: "fixture_background_result", Content: "Result:\n" + token,
		Metadata: map[string]any{"workspace_id": testHarnessWorkspaceMembershipID},
	})
	require.Equal(t, first.SessionID, msg.AsyncTranscriptSessionID, "real background notifier bound the result to the original chat")
	require.Contains(t, msg.Content, token)
	return msg
}

func TestModelChoice2162Row27_UnavailablePickKeepsBackgroundResult(t *testing.T) {
	f, p := newChoiceRetentionFixture(t, nil)
	first := choiceRetentionSeed(t, f, p)
	f.stopLoop()
	f.cfg.Providers = f.cfg.Providers[:1]
	f.open(t)
	token := choicePrompt("removed-model-background-result")
	wake := choiceRetentionBackground(t, f, first, token)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	choiceRetentionRefusal(t, f, p, first.SessionID, CodeModelUnavailable, "model_switch", func() error {
		_, _, err := f.al.processMessage(ctx, wake)
		return err
	})
	choiceRetentionNext(t, f, p, first.SessionID, token)
}

func TestModelChoice2162Row27b_UnreadablePickKeepsBackgroundResult(t *testing.T) {
	f, p := newChoiceRetentionFixture(t, nil)
	first := choiceRetentionSeed(t, f, p)
	sid := first.SessionID
	path := filepath.Join(f.store.BaseDir(), sid, "meta.json")
	f.stopLoop() // A cold open must not serve a cached pick while disk is unreadable.
	valid, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	t.Cleanup(func() { assert.NoError(t, os.WriteFile(path, valid, 0o600), "restore fixture identity") })
	f.open(t)
	_, readErr := f.store.GetMeta(sid)
	require.ErrorContains(t, readErr, "meta.json", "the saved choice really cannot be read")
	token := choicePrompt("unreadable-model-background-result")
	wake := choiceRetentionBackground(t, f, first, token)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	turnErr := choiceRetentionRefusal(t, f, p, sid, CodeUnknown, "model_switch", func() error {
		_, _, err := f.al.processMessage(ctx, wake)
		return err
	})
	assert.ErrorContains(t, turnErr, "couldn't read which model was picked", "refusal must come from the saved-pick read, not an earlier gate")
	require.NoError(t, os.WriteFile(path, valid, 0o600))
	_, err = f.store.GetMeta(sid)
	require.NoError(t, err, "the original chat is readable again")
	choiceRetentionNext(t, f, p, sid, token)
}

func TestModelChoice2162Row27d_UnknownWindowKeepsBackgroundResult(t *testing.T) {
	installLiveWindowStub(t, nil) // Local endpoint reports no discovered window.
	f, p := newChoiceRetentionFixture(t, nil)
	first := choiceRetentionSeed(t, f, p)
	f.stopLoop()
	f.cfg.Context.DefaultContextWindow = nil
	// Keep the configured route usable but remove the only known window for X.
	f.cfg.Context.ModelOverrides = []config.ContextModelOverride{{Provider: choiceP1, Model: choiceDefault, ContextWindow: choiceExtLarge}}
	f.open(t)
	token := choicePrompt("unknown-window-background-result")
	wake := choiceRetentionBackground(t, f, first, token)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	turnErr := choiceRetentionRefusal(t, f, p, first.SessionID, CodeContextWindowUnknown, "context_window", func() error {
		_, _, err := f.al.processMessage(ctx, wake)
		return err
	})
	assert.ErrorIs(t, turnErr, ErrContextWindowUnknown, "the selected model exists but its context is unknown")
	choiceRetentionNext(t, f, p, first.SessionID, token)
}

func TestModelChoice2162Row18_RedeliveredHelperResultReachesNextTurnOnce(t *testing.T) {
	const report = "[scope2162:redelivered-helper-result]"
	release := make(chan struct{})
	open := sync.OnceFunc(func() { close(release) })
	defer open()
	f, p := newChoiceRetentionFixture(t, func(r *http.Request, lastUser string, toolResult bool) (string, string, string) {
		switch {
		case strings.Contains(lastUser, choicePrompt("launch-helper")) && !toolResult:
			return "", "delegate", `{"action":"run","agent_id":"scope-helper","task":"[scope2162:real-child]","label":"Fixture helper"}`
		case strings.Contains(lastUser, choicePrompt("real-child")):
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return report, "", ""
		default:
			return choiceAnswer, "", ""
		}
	})
	f.al.SetSteerAudienceDeps(f.al.getSteerAudienceResolver(), steer.NopBoundaryObserver{}, choiceExtLostHandoff{f.al.getUpwardDeliverer()})
	sid := f.chatSession(t)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))
	f.turn(t, choiceChat(sid, "launch-helper", choiceP2, choiceX))
	open()
	joinGoalFixtureRuns(t, f.al)
	recs, err := f.al.GetSessionLifecycleStore().List(session.LifecycleFilter{SteeringSessionID: sid})
	require.NoError(t, err)
	require.Len(t, recs, 1, "one real helper produced the retained result")
	require.Equal(t, session.LifecycleCompleted, recs[0].State)
	require.NotNil(t, recs[0].FinalDelivery)
	f.stopLoop()
	f.cfg.Providers = f.cfg.Providers[:1]
	f.open(t)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	r := SteerBootRecovery{Lifecycle: f.al.GetSessionLifecycleStore(), Sessions: f.store, Inbox: f.al.GetMessageInboxStore(), Classifier: NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.store), Deliverer: f.al.getUpwardDeliverer(), BootEpoch: f.boot, OperatorNotice: func(message string) { t.Log(message) }}
	require.NoError(t, r.Run(ctx))
	wake := choiceRetentionReceive(t, ctx, f.bus)
	require.Equal(t, sid, wake.AsyncTranscriptSessionID)
	require.Equal(t, recs[0].FinalDelivery.MessageID, wake.Metadata["steer_message_id"])
	w := &sessionWorker{parent: f.al, scope: "agent:" + choiceAgent + ":session:" + sid}
	choiceRetentionRefusal(t, f, p, sid, CodeModelUnavailable, "model_switch", func() error {
		w.processTurn(ctx, wake)
		return nil
	})

	// Exercise at-least-once delivery at the bus boundary. It is the exact
	// envelope published from the committed result, not a second fabricated final.
	beforeRetry := len(p.snapshot())
	require.NoError(t, f.bus.PublishInbound(ctx, wake))
	redelivery := choiceRetentionReceive(t, ctx, f.bus)
	require.Equal(t, wake, redelivery)
	w.processTurn(ctx, redelivery)
	assert.Len(t, p.snapshot(), beforeRetry, "redelivery cannot borrow the configured provider")
	choiceRetentionNext(t, f, p, sid, report)
}

func choiceRetentionReceive(t *testing.T, ctx context.Context, b *bus.MessageBus) bus.InboundMessage {
	t.Helper()
	select {
	case msg := <-b.InboundChan():
		return msg
	case <-ctx.Done():
		t.Fatalf("expected the producer's actual inbound message: %v", ctx.Err())
		return bus.InboundMessage{}
	}
}
