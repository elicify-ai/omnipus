// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

const (
	firstModel      = "cold-local-model"
	firstOtherModel = "another-local-model"
	firstCustom     = "cold-window-fixture"
	firstWindow     = 96 * 1024       // Leaves room for the real tool surface; deliberately smaller than row 13's seeded history.
	firstGuard      = 5 * time.Second // Fixture failure bound, shorter than the lookup's 10 s network deadline.
	firstObserve    = time.Second     // Observe any premature terminal result while the peer is still parked.
)

type firstCompletion struct {
	call         localChatRequest
	userMessages []string
}

type firstPeer struct {
	address          string
	metadataStarted  chan localChatRequest
	metadataCanceled chan struct{}
	release          func()
	mu               sync.Mutex
	metadata         []localChatRequest
	completions      []firstCompletion
}

func newFirstPeer(t *testing.T, status, window int, blocked bool) *firstPeer {
	t.Helper()
	return newFirstPeerForModel(t, status, window, blocked, firstModel)
}

// The upstream HTTP server parks its size response until release or client
// cancellation and records all routes, including wrong ones.
func newFirstPeerForModel(t *testing.T, status, window int, blocked bool, model string) *firstPeer {
	t.Helper()
	answer := make(chan struct{})
	p := &firstPeer{
		metadataStarted: make(chan localChatRequest, 16), metadataCanceled: make(chan struct{}, 16),
		release: sync.OnceFunc(func() { close(answer) }),
	}
	if !blocked {
		p.release()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := localChatRequest{method: r.Method, host: r.Host, path: r.URL.Path}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models", "GET /api/v1/models", "GET /api/ps":
			p.mu.Lock()
			p.metadata = append(p.metadata, call)
			p.mu.Unlock()
			p.metadataStarted <- call
			select {
			case <-answer:
			case <-r.Context().Done():
				p.metadataCanceled <- struct{}{}
				return
			}
			if status != http.StatusOK {
				http.Error(w, "scripted metadata failure", status)
				return
			}
			item := map[string]any{"id": model, "name": model, "model": model}
			if window > 0 {
				item["context_length"] = window
			}
			key := "data"
			if r.URL.Path == "/api/ps" {
				key = "models"
			}
			if err := json.NewEncoder(w).Encode(map[string]any{key: []any{item}}); err != nil {
				t.Errorf("write metadata reply: %v", err)
			}
		case "POST /v1/chat/completions":
			var input struct {
				Model    string `json:"model"`
				Messages []struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			} // not-wire-format: external provider wire fixture
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode real completion request: %v", err)
				http.Error(w, "bad completion fixture request", http.StatusBadRequest)
				return
			}
			call.model = input.Model
			var users []string
			clockSeen := false
			for _, m := range input.Messages {
				if m.Role != "user" {
					continue
				}
				if clockSeen {
					t.Error("app clock must occur at most once and be the last user message")
					http.Error(w, "user message after app clock", http.StatusBadRequest)
					return
				}
				text, err := firstUserText(m.Content)
				if err != nil {
					t.Errorf("decode user text in real completion request: %v", err)
					http.Error(w, "bad user text", http.StatusBadRequest)
					return
				}
				// The app adds this clock after the person's messages.
				if strings.HasPrefix(text, "## Current Time\n") {
					clockSeen = true
					continue
				}
				users = append(users, text)
			}
			p.mu.Lock()
			p.completions = append(p.completions, firstCompletion{call, users})
			p.mu.Unlock()
			if err := json.NewEncoder(w).Encode(map[string]any{
				"id": "first-reply", "choices": []any{map[string]any{
					"message": map[string]any{"role": "assistant", "content": choiceAnswer}, "finish_reason": "stop",
				}},
				"usage": map[string]int{"prompt_tokens": 8, "completion_tokens": 2, "total_tokens": 10},
			}); err != nil {
				t.Errorf("write completion reply: %v", err)
			}
		default:
			t.Errorf("unexpected provider request: %+v", call)
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
		}
	}))
	p.address = srv.URL
	t.Cleanup(srv.Close)
	t.Cleanup(p.release)
	return p
}

// OpenAI-compatible requests may encode the same user text as a JSON string
// or as text parts (for example OpenRouter's prompt-cache anchors).
func firstUserText(raw json.RawMessage) (string, error) {
	var text string
	if len(raw) > 0 && raw[0] == '"' {
		err := json.Unmarshal(raw, &text)
		return text, err
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", err
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("user content did not contain text parts")
	}
	var combined strings.Builder
	for _, part := range parts {
		if part.Type != "text" {
			return "", fmt.Errorf("non-text part in text-only fixture: %q", part.Type)
		}
		combined.WriteString(part.Text)
	}
	return combined.String(), nil
}

func (p *firstPeer) requests() ([]localChatRequest, []firstCompletion) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]localChatRequest(nil), p.metadata...), append([]firstCompletion(nil), p.completions...)
}

func (p *firstPeer) host() string { return strings.TrimPrefix(p.address, "http://") }

// Route catalog addresses to a loopback stand-in at the transport edge only.
// Preserve the original HTTP Host and path on the wire so we test which address
// LiveLimits selected, without contacting any real catalog endpoint.
type firstCatalogTransport struct {
	catalogPeer *url.URL
	inner       http.RoundTripper
}

func (tr firstCatalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "localhost:11434" || req.URL.Host == "openrouter.ai" {
		if tr.catalogPeer == nil {
			return nil, fmt.Errorf("unexpected metadata destination %s", req.URL.Host)
		}
		clone := req.Clone(req.Context())
		clone.Host = req.URL.Host
		clone.URL.Scheme, clone.URL.Host = tr.catalogPeer.Scheme, tr.catalogPeer.Host
		return tr.inner.RoundTrip(clone)
	}
	if req.URL.Hostname() != "127.0.0.1" {
		return nil, fmt.Errorf("unexpected metadata destination %s", req.URL.Host)
	}
	return tr.inner.RoundTrip(req)
}

func newFirstFixture(t *testing.T, target *config.ModelConfig, assigned bool, catalogPeer *firstPeer, other ...*config.ModelConfig) (*choiceExtFixture, *LiveLimits) {
	t.Helper()
	c, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err)
	catalogBefore := windowCatalog()
	t.Cleanup(func() { SetWindowCatalog(catalogBefore) })
	SetWindowCatalog(c)
	InstallLiveLimits(nil) // The gateway installs the rung after building the instances.

	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	stubMemory(t, false, true)
	own := &localChatPeer{}
	// Public (synthetic) default: it needs no window override and its endpoint
	// cannot receive real traffic. The proxy also fails the test on a silent fallback.
	defaultRow := localChatRow(choiceP1, "http://cold-default.example.test", choiceDefault, true)
	defaultRow.Proxy = own.serve(t, false)
	pair := &config.AgentModelConfig{Provider: defaultRow.Provider, Primary: defaultRow.Model}
	if assigned {
		pair = &config.AgentModelConfig{Provider: target.Provider, Primary: target.Model}
	}
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: home, DefaultModel: config.DefaultModel{Provider: defaultRow.Provider, Model: defaultRow.Model}, MaxTokens: choiceExtLimit},
			List:     []config.AgentConfig{{ID: choiceAgent, Name: "Mia", Type: config.AgentTypeCore, Home: home, Model: pair}},
		},
		Providers: append(append([]*config.ModelConfig{defaultRow}, other...), target),
	}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	f := &choiceExtFixture{cfg: cfg, home: home}
	openLocalModelFixture(t, f)
	t.Cleanup(func() { assert.Empty(t, own.requests(), "the default model must not answer instead") })

	transport := &http.Transport{}
	tr := firstCatalogTransport{inner: transport}
	if catalogPeer != nil {
		tr.catalogPeer, err = url.Parse(catalogPeer.address)
		require.NoError(t, err)
	}
	ll := NewLiveLimits(LiveLimitsOptions{CachePath: filepath.Join(t.TempDir(), "cache", "model_limits.json"), Client: &http.Client{Transport: tr}})
	t.Cleanup(transport.CloseIdleConnections)
	t.Cleanup(ll.Close)
	InstallLiveLimits(ll)
	t.Cleanup(func() { InstallLiveLimits(nil) })
	if assigned {
		// Same prime as the gateway boot path for agents built with Unknown.
		resolution := ResolveWindow(f.al.GetConfig(), target.Provider, target.Model, choiceAgent)
		require.True(t, resolution.Unknown, "fixture: assigned model is genuinely cold with no override")
	}
	return f, ll
}

func firstTarget(p *firstPeer, provider string) *config.ModelConfig {
	row := localChatRow(provider, p.address, firstModel, provider == firstCustom)
	if provider == "ollama" {
		row.Protocol = "ollama"
	}
	return row
}

func firstMessage(t *testing.T, f *choiceExtFixture, target *config.ModelConfig, assigned bool, marker string) bus.InboundMessage {
	t.Helper()
	sid := f.chatSession(t)
	if assigned {
		return choiceChat(sid, marker, "", "")
	}
	return choiceChat(sid, marker, target.Provider, target.Model)
}

type firstTurnResult struct {
	answer string
	err    error
	errors []ErrorPayload
}

type firstRunning struct {
	started <-chan struct{}
	done    <-chan firstTurnResult
}

// Invoke the same real bus-message intake used by the earlier RED fixtures.
// All goroutines are joined before cleanup restores the process-global rung.
func firstStart(t *testing.T, f *choiceExtFixture, msg bus.InboundMessage) firstRunning {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	sub := f.al.SubscribeEvents(256)
	started, folded := make(chan struct{}), make(chan []ErrorPayload, 1)
	finished, joined := make(chan struct{}), make(chan struct{})
	done := make(chan firstTurnResult, 1)
	go func() {
		var errors []ErrorPayload
		read := func(ev Event) {
			switch x := ev.Payload.(type) {
			case TurnStartPayload:
				if ev.Kind == EventKindTurnStart && x.SessionID == msg.SessionID {
					close(started)
				}
			case ErrorPayload:
				if ev.Kind == EventKindError && x.SessionID == msg.SessionID {
					errors = append(errors, x)
				}
			}
		}
		for {
			select {
			case ev := <-sub.C:
				read(ev)
			case <-finished:
				for _, ev := range drainEvents(sub.C) {
					read(ev)
				}
				folded <- errors
				return
			}
		}
	}()
	go func() {
		defer close(joined)
		answer, _, err := f.al.processMessage(ctx, msg)
		close(finished)
		done <- firstTurnResult{answer, err, <-folded}
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-joined:
		case <-time.After(2 * firstGuard):
			t.Error("real inbound turn did not join on fixture cancellation")
		}
		f.al.UnsubscribeEvents(sub.ID)
	})
	return firstRunning{started, done}
}

func firstRead[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(firstGuard):
		t.Fatalf("timed out waiting for %s", what)
		return *new(T)
	}
}

// Observe entry to the wait without replacing the real lookup channel.
func firstObserveSizingWait(t *testing.T, ll *LiveLimits, target *config.ModelConfig) <-chan struct{} {
	t.Helper()
	waiting := make(chan struct{})
	notify := sync.OnceFunc(func() { close(waiting) })
	SetLiveWindowInFlight(func(provider, address, model string) <-chan struct{} {
		done := ll.InFlight(provider, address, model)
		if done != nil && provider == target.Provider && address == target.APIBase && model == target.Model {
			notify()
		}
		return done
	})
	t.Cleanup(func() { SetLiveWindowInFlight(ll.InFlight) })
	return waiting
}

func firstPending(t *testing.T, turn firstRunning) *firstTurnResult {
	t.Helper()
	firstRead(t, turn.started, "real turn start")
	select {
	case r := <-turn.done:
		t.Errorf("turn ended before the stand-in released its context answer: answer=%q err=%v live=%+v", r.answer, r.err, r.errors)
		return &r
	case <-time.After(firstObserve):
		return nil
	}
}

func firstFinish(t *testing.T, turn firstRunning, early *firstTurnResult) firstTurnResult {
	t.Helper()
	if early != nil {
		return *early
	}
	return firstRead(t, turn.done, "turn completion")
}

func firstCheckAnswered(t *testing.T, r firstTurnResult) {
	t.Helper()
	assert.NoError(t, r.err, "the first inbound turn must accept the live context length; events=%+v", r.errors)
	assert.Empty(t, r.errors, "no refusal should be published")
	assert.Equal(t, choiceAnswer, r.answer, "answer came from the selected local model")
}

func firstCheckCalls(t *testing.T, p *firstPeer, model string, wantUsers ...[]string) {
	t.Helper()
	_, calls := p.requests()
	inputSets := make([][]string, 0, len(calls))
	for _, c := range calls {
		assert.Equal(t, localChatRequest{http.MethodPost, p.host(), "/v1/chat/completions", model}, c.call, "completion method, address, path and model")
		inputSets = append(inputSets, c.userMessages)
	}
	assert.ElementsMatch(t, wantUsers, inputSets, "exactly one completion with the right input/history per chat")
}

// Row 13 (FR-12). The model is explicitly listed, so an unavailable-model
// error cannot masquerade as an unknown context window. A newer short history
// entry must survive; simply dropping the entire history is not trimming it.
func TestLocalModelFirstMessage_Row13_WaitsAndTrims(t *testing.T) {
	for _, tc := range []struct {
		name     string
		assigned bool
	}{{"picked", false}, {"agent_model", true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFirstPeer(t, http.StatusOK, firstWindow, true)
			target := firstTarget(p, firstCustom)
			f, ll := newFirstFixture(t, target, tc.assigned, nil)
			msg := firstMessage(t, f, target, tc.assigned, "first-message")
			// About 288 KiB of plain text, beyond the synthetic server's window
			// even before the system instructions and answer reserve are added.
			old := "OLD-TURN " + strings.Repeat(" oversized context", 16_000)
			const recent = "RECENT-TURN must survive"
			for _, h := range []struct{ role, content string }{{"user", old}, {"assistant", "Old answer"}, {"user", recent}, {"assistant", "Recent answer"}} {
				require.NoError(t, f.store.AddMessage(msg.SessionID, h.role, h.content))
			}
			require.Len(t, f.store.GetHistory(msg.SessionID), 4, "fixture: both historical turns are present before admission")
			sub := f.al.SubscribeEvents(256)
			t.Cleanup(func() { f.al.UnsubscribeEvents(sub.ID) })
			turn := firstStart(t, f, msg)
			want := localChatRequest{http.MethodGet, p.host(), "/v1/models", ""}
			assert.Equal(t, want, firstRead(t, p.metadataStarted, "cold metadata request"))
			early := firstPending(t, turn)
			p.release()
			firstCheckAnswered(t, firstFinish(t, turn, early))
			ll.Wait()
			metadata, _ := p.requests()
			assert.Equal(t, []localChatRequest{want}, metadata, "one cold lookup, not a second query")
			firstCheckCalls(t, p, firstModel, []string{recent, msg.Content})
			firstProactiveTrim(t, drainEvents(sub.C), msg.SessionID)
		})
	}
	t.Run("model_changes_while_sizing", firstCheckModelChangeDuringSizing)
}

func firstProactiveTrim(t *testing.T, events []Event, sessionID string) {
	t.Helper()
	var turnID string
	var trace []any
	for _, ev := range events {
		if start, ok := ev.Payload.(TurnStartPayload); ok && ev.Kind == EventKindTurnStart && start.SessionID == sessionID {
			turnID = ev.Meta.TurnID
		}
		if turnID == "" || ev.Meta.TurnID != turnID {
			continue
		}
		switch ev.Kind {
		case EventKindContextCompress:
			trace = append(trace, ev.Payload)
		case EventKindLLMRequest:
			trace = append(trace, ev.Kind)
		}
	}
	require.NotEmpty(t, turnID, "the event subscription saw this chat's turn start")
	// The old user/assistant pair is dropped; the recent pair remains.
	assert.Equal(t, []any{
		ContextCompressPayload{Reason: ContextCompressReasonProactive, DroppedMessages: 2, RemainingMessages: 2},
		EventKindLLMRequest,
	}, trace, "one proactive trim precedes the first provider request")
}

func firstCheckModelChangeDuringSizing(t *testing.T) {
	original := newFirstPeer(t, http.StatusOK, firstWindow, true)
	defer original.release()
	updated := newFirstPeerForModel(t, http.StatusOK, 2*firstWindow, false, firstOtherModel)
	target := firstTarget(original, firstCustom)
	next := localChatRow(firstCustom, updated.address, firstOtherModel, true)
	f, ll := newFirstFixture(t, target, true, nil, next)

	// Only the original model is cold when the person sends their message.
	ll.LookupConnection(next.Provider, next.APIBase, next.Model, next)
	firstRead(t, updated.metadataStarted, "new model's size request")
	if ready := ll.InFlight(next.Provider, next.APIBase, next.Model); ready != nil {
		firstRead(t, ready, "new model's context length")
	}
	size, known := ll.LookupConnection(next.Provider, next.APIBase, next.Model, next)
	require.True(t, known, "the new model already has a context length")
	require.Equal(t, 2*firstWindow, size)
	waiting := firstObserveSizingWait(t, ll, target)
	one := firstMessage(t, f, target, true, "answer on the model used when I sent this")
	turn := firstStart(t, f, one)
	firstRead(t, original.metadataStarted, "original model's parked size request")
	firstRead(t, waiting, "the turn waits for the original model's size")
	old, err := f.al.ApplyAgentModelPair(choiceAgent, next.Provider, next.Model)
	require.NoError(t, err)
	require.Equal(t, target.Model, old, "the live agent's original model was changed")
	original.release()
	firstCheckAnswered(t, firstRead(t, turn.done, "first answer after the model changes"))
	firstCheckCalls(t, original, firstModel, []string{one.Content})
	firstCheckCalls(t, updated, firstOtherModel)

	two := firstMessage(t, f, next, true, "answer on the new model")
	firstCheckAnswered(t, firstRead(t, firstStart(t, f, two).done, "the next turn's answer"))
	firstCheckCalls(t, updated, firstOtherModel, []string{two.Content})
	firstCheckCalls(t, original, firstModel, []string{one.Content})
}

// Row 14 (FR-12). Separate sessions really enter turns with a shared cold key
// before the first metadata response. Both must reach separate completions.
func TestLocalModelFirstMessage_Row14_SharesOneLookup(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, firstWindow, true)
	target := firstTarget(p, firstCustom)
	f, ll := newFirstFixture(t, target, false, nil)
	one := firstMessage(t, f, target, false, "chat-one")
	two := firstMessage(t, f, target, false, "chat-two")
	a, b := firstStart(t, f, one), firstStart(t, f, two)
	want := localChatRequest{http.MethodGet, p.host(), "/v1/models", ""}
	assert.Equal(t, want, firstRead(t, p.metadataStarted, "shared metadata request"))
	earlyA, earlyB := firstPending(t, a), firstPending(t, b)
	p.release()
	firstCheckAnswered(t, firstFinish(t, a, earlyA))
	firstCheckAnswered(t, firstFinish(t, b, earlyB))
	ll.Wait()
	metadata, _ := p.requests()
	assert.Equal(t, []localChatRequest{want}, metadata, "two cold chat turns, one metadata request")
	firstCheckCalls(t, p, firstModel, []string{one.Content}, []string{two.Content})
}

func firstKeepInput(t *testing.T, f *choiceExtFixture, msg *bus.InboundMessage, id string) {
	t.Helper()
	msg.TranscriptEntryID = id
	require.NoError(t, f.store.AppendTranscriptWithProvenance(msg.SessionID, session.TranscriptEntry{ID: id, Role: "user", AgentID: choiceAgent, Content: msg.Content}, msg.GatewayUserID))
}

const firstCustomContextCopy = "cold-window-fixture didn't report how much context cold-local-model can hold. Set it under Settings → Limits → Model overrides → Context length."

func firstCheckRefused(t *testing.T, f *choiceExtFixture, msg bus.InboundMessage, r firstTurnResult, want string) {
	t.Helper()
	assert.ErrorIs(t, r.err, ErrContextWindowUnknown, "refusal is about missing size, not the pick")
	assert.Empty(t, r.answer, "there was no answer")
	assert.Len(t, r.errors, 1, "one live refusal")
	assert.Equal(t, []string{want}, localChatLiveCopy(r.errors, "context_window_unknown"))
	entries, err := f.store.ReadTranscript(msg.SessionID)
	require.NoError(t, err)
	var users, refusals []string
	for _, e := range entries {
		if e.ID == msg.TranscriptEntryID && e.Role == "user" {
			users = append(users, e.Content)
		}
		if e.ErrorCode != "" {
			refusals = append(refusals, e.ErrorCode)
		}
		assert.NotEqual(t, "assistant", e.Role, "a refusal must not save an assistant reply")
	}
	assert.Equal(t, []string{msg.Content}, users, "accepted input remains exactly once")
	assert.Equal(t, []string{"context_window_unknown"}, refusals, "one durable refusal with the same code")
}

// Row 15 (FR-12). Test a successful HTTP response with no size, a failed
// response, and the next message after each lookup has actually finished.
func TestLocalModelFirstMessage_Row15_RefusesAfterMissAndDuringBackoff(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{{"no_length", http.StatusOK}, {"failed_lookup", http.StatusServiceUnavailable}} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFirstPeer(t, tc.status, 0, true)
			target := firstTarget(p, firstCustom)
			f, ll := newFirstFixture(t, target, false, nil)
			one := firstMessage(t, f, target, false, "unknown-length")
			firstKeepInput(t, f, &one, "cold-refused-first")
			a := firstStart(t, f, one)
			want := localChatRequest{http.MethodGet, p.host(), "/v1/models", ""}
			assert.Equal(t, want, firstRead(t, p.metadataStarted, "metadata request that will miss"))
			early := firstPending(t, a)
			p.release()
			firstCheckRefused(t, f, one, firstFinish(t, a, early), firstCustomContextCopy)
			ll.Wait() // The back-off is installed, not just inferred from having written an HTTP response.
			two := firstMessage(t, f, target, false, "during-backoff")
			firstKeepInput(t, f, &two, "cold-refused-second")
			firstCheckRefused(t, f, two, firstRead(t, firstStart(t, f, two).done, "immediate back-off refusal"), firstCustomContextCopy)
			ll.Wait()
			metadata, _ := p.requests()
			assert.Equal(t, []localChatRequest{want}, metadata, "failed key must not issue another lookup during back-off")
			firstCheckCalls(t, p, firstModel)
		})
	}
}

// Row 16 (FR-12): a person's Stop does not need the answer to the shared
// lookup. On app shutdown, close the real lookup and drain a real bus worker.
func TestLocalModelFirstMessage_Row16_StopAndShutdown(t *testing.T) {
	t.Run("person_stops", func(t *testing.T) {
		p := newFirstPeer(t, http.StatusOK, firstWindow, true)
		target := firstTarget(p, firstCustom)
		f, ll := newFirstFixture(t, target, false, nil)
		waiting := firstObserveSizingWait(t, ll, target)
		msg := firstMessage(t, f, target, false, "stop-while-sizing")
		firstKeepInput(t, f, &msg, "cold-stopped-input")
		turn := firstStart(t, f, msg)
		firstRead(t, p.metadataStarted, "parked metadata request")
		firstRead(t, waiting, "the accepted turn waits for its model's size")
		early := firstPending(t, turn)
		var r firstTurnResult
		if early != nil {
			r = *early
		} else {
			// Finish before StopSession's 3-second forced-abort escalation; the
			// normal Stop must interrupt the wait without help from the peer.
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			stop, err := f.al.StopSession(ctx, StopRequest{SessionID: msg.SessionID, Channel: "web", By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: msg.GatewayUserID}})
			require.NoError(t, err)
			require.NoError(t, stop.RootErr)
			assert.True(t, stop.Root.Fired, "Stop reached a live turn, not an already-refused chat")
			select {
			case r = <-turn.done:
			case <-ctx.Done():
				t.Fatal("normal Stop did not release the parked turn before escalation")
			}
		}
		assert.Empty(t, r.answer)
		assert.NotErrorIs(t, r.err, ErrContextWindowUnknown, "Stop must end the wait, not report an unknown size")
		assert.Empty(t, localChatLiveCopy(r.errors, "context_window_unknown"))
		entries, err := f.store.ReadTranscript(msg.SessionID)
		require.NoError(t, err)
		var inputs []string
		for _, e := range entries {
			if e.Role == "user" && e.ID == msg.TranscriptEntryID {
				inputs = append(inputs, e.Content)
			}
			assert.NotEqual(t, "context_window_unknown", e.ErrorCode, "the saved outcome is not a size refusal")
		}
		assert.Equal(t, []string{msg.Content}, inputs, "the stopped turn keeps the person's original input once")
		archive, err := session.NewArchiveDayStore(f.store.BaseDir(), msg.SessionID)
		require.NoError(t, err)
		var modelInputs []string
		require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
			if record.ModelMessage != nil && record.ModelMessage.Role == "user" {
				modelInputs = append(modelInputs, record.ModelMessage.Content)
			}
			return true
		}))
		assert.Equal(t, []string{msg.Content}, modelInputs, "Stop keeps the current turn's input in the saved model history")
		firstCheckCalls(t, p, firstModel)
	})
	t.Run("app_drains_bus_worker", func(t *testing.T) {
		p := newFirstPeer(t, http.StatusOK, firstWindow, true)
		target := firstTarget(p, firstCustom)
		f, ll := newFirstFixture(t, target, false, nil)
		msg := firstMessage(t, f, target, false, "shutdown-while-sizing")
		ctx, cancel := context.WithCancel(t.Context())
		loopErr := make(chan error, 1)
		go func() { loopErr <- f.al.Run(ctx) }()
		t.Cleanup(func() {
			cancel()
			if loopErr != nil {
				assert.NoError(t, firstRead(t, loopErr, "bus loop cleanup"))
			}
		})
		sub := f.al.SubscribeEvents(256)
		defer f.al.UnsubscribeEvents(sub.ID)
		require.NoError(t, f.bus.PublishInbound(ctx, msg))
		firstRead(t, p.metadataStarted, "parked request from the bus worker")
		hold := time.NewTimer(firstObserve)
		defer hold.Stop()
	checkWhileParked:
		for {
			select {
			case ev := <-sub.C:
				if end, ok := ev.Payload.(TurnEndPayload); ok && ev.Kind == EventKindTurnEnd && end.SessionID == msg.SessionID {
					t.Errorf("bus worker already finished while metadata was parked: status=%s", end.Status)
					break checkWhileParked
				}
			case <-hold.C:
				break checkWhileParked
			}
		}
		// The gateway closes LiveLimits as a background writer before draining
		// the loop. Never release the HTTP answer to make shutdown succeed.
		closed := make(chan struct{})
		go func() { ll.Close(); close(closed) }()
		firstRead(t, closed, "LiveLimits.Close without the metadata response")
		firstRead(t, p.metadataCanceled, "upstream observed shutdown cancellation")
		f.al.Stop()
		err := firstRead(t, loopErr, "agent bus loop exit")
		loopErr = nil
		require.NoError(t, err)
		drainCtx, drainCancel := context.WithTimeout(t.Context(), firstGuard)
		defer drainCancel()
		assert.True(t, f.al.WaitForActiveRequestsContext(drainCtx), "shutdown joined active requests")
		firstCheckCalls(t, p, firstModel)
	})
	t.Run("scheduled_lane_cancels", firstCheckScheduledSizingCancel)
}

// The schedule lane must drain on cancellation without waiting for another
// service to close the shared lookup (schedules-autonomy-spec.md W-3).
func firstCheckScheduledSizingCancel(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, firstWindow, true)
	target := firstTarget(p, firstCustom)
	f, ll := newFirstFixture(t, target, true, nil)
	waiting := firstObserveSizingWait(t, ll, target)
	meta, err := f.store.NewScheduledSession(choiceAgent)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan firstTurnResult, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		answer, runErr := f.al.ProcessScheduled(ctx, choiceAgent, meta.ID, "scheduled message while sizing", "scheduled", meta.ID)
		done <- firstTurnResult{answer: answer, err: runErr}
	}()
	defer func() {
		cancel()
		p.release()
		firstRead(t, joined, "scheduled turn cleanup")
	}()
	firstRead(t, p.metadataStarted, "parked size request for the scheduled model")
	firstRead(t, waiting, "the scheduled run waits for the model's size")
	cancel()
	result := firstRead(t, done, "scheduled lane cancellation while the size response is still parked")
	require.NotNil(t, ll.InFlight(target.Provider, target.APIBase, target.Model), "the shared size question was still pending when the run ended")
	assert.Empty(t, result.answer, "the canceled scheduled run did not answer")
	assert.NotErrorIs(t, result.err, ErrContextWindowUnknown, "a lane cancellation is not a size refusal")
	firstCheckCalls(t, p, firstModel)
}

// Row 17 (FR-13). Intercept (not blackhole) the catalog address, so it is
// impossible to mistake a request sent there for zero catalog traffic.
func TestLocalModelFirstMessage_Row17_OllamaUsesSelectedAddress(t *testing.T) {
	for _, tc := range []struct {
		name            string
		assigned, twice bool
	}{
		{"picked", false, false}, {"agent_model", true, false},
		{"picked_second_connection", false, true}, {"agent_model_second_connection", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := newFirstPeer(t, http.StatusOK, firstWindow, true)
			catalogPeer := newFirstPeer(t, http.StatusOK, firstWindow, true)
			target := firstTarget(saved, "ollama")
			var extra []*config.ModelConfig
			var other *firstPeer
			if tc.twice {
				other = newFirstPeer(t, http.StatusOK, firstWindow*2, true)
				row := firstTarget(other, "ollama")
				row.Model, row.Models = firstOtherModel, []string{firstOtherModel}
				extra = append(extra, row)
			}
			f, ll := newFirstFixture(t, target, tc.assigned, catalogPeer, extra...)
			msg := firstMessage(t, f, target, tc.assigned, "ollama-saved-connection")
			turn := firstStart(t, f, msg)
			want := localChatRequest{http.MethodGet, saved.host(), "/api/ps", ""}
			var otherStarted <-chan localChatRequest
			if other != nil {
				otherStarted = other.metadataStarted
			}
			select {
			case hit := <-saved.metadataStarted:
				assert.Equal(t, want, hit)
			case hit := <-catalogPeer.metadataStarted:
				t.Errorf("looked up context length at catalog instead of saved Settings address: got %+v want %+v", hit, want)
			case hit := <-otherStarted:
				t.Errorf("looked up context length at the other Settings connection: got %+v want %+v", hit, want)
			case <-time.After(firstGuard):
				t.Fatal("no metadata request reached any monitored address")
			}
			early := firstPending(t, turn)
			saved.release()
			catalogPeer.release()
			if other != nil {
				other.release()
			}
			firstCheckAnswered(t, firstFinish(t, turn, early))
			ll.Wait()
			metadata, _ := saved.requests()
			assert.Equal(t, []localChatRequest{want}, metadata, "exactly one context query to the same saved connection as completion")
			wrongMeta, wrongChat := catalogPeer.requests()
			assert.Empty(t, wrongMeta, "no size lookup at the catalog address")
			assert.Empty(t, wrongChat, "no completion at the catalog address")
			firstCheckCalls(t, saved, firstModel, []string{msg.Content})
			if other != nil {
				wrongMeta, wrongChat = other.requests()
				assert.Empty(t, wrongMeta, "no size lookup on the other Settings connection")
				assert.Empty(t, wrongChat, "no completion on the other Settings connection")
			}
		})
	}
}

// Row 18 (FR-13). A cloud pick with a saved API base uses that connection
// for the chat request, but the live query keeps its existing catalog address.
func TestLocalModelFirstMessage_Row18_CloudLookupKeepsCatalogAddress(t *testing.T) {
	saved := newFirstPeer(t, http.StatusOK, firstWindow, false)
	catalogPeer := newFirstPeer(t, http.StatusOK, firstWindow, false)
	target := firstTarget(saved, "openrouter")
	f, ll := newFirstFixture(t, target, false, catalogPeer)
	msg := firstMessage(t, f, target, false, "cloud-address-control")
	firstCheckAnswered(t, firstRead(t, firstStart(t, f, msg).done, "cloud chat completion"))
	ll.Wait()
	metadata, chat := catalogPeer.requests()
	assert.Equal(t, []localChatRequest{{http.MethodGet, "openrouter.ai", "/api/v1/models", ""}}, metadata, "cloud lookup keeps catalog host and path despite the saved API base")
	assert.Empty(t, chat)
	wrongMeta, _ := saved.requests()
	assert.Empty(t, wrongMeta, "cloud custom base does not take over metadata lookup")
	firstCheckCalls(t, saved, firstModel, []string{msg.Content})
}
