package agent

// #2181 family 3 fixtures. Only the provider HTTP boundary is scripted.
// This setup uses real route construction, provider adapters, fallback chain,
// turn stages, event bus and durable transcript store. Scratch evidence is
// deliberately retained (no t.TempDir/RemoveAll), per the task's NO-DELETE rule.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	anthropicprovider "github.com/elicify-ai/omnipus/pkg/providers/anthropic"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	issue2181F3Model  = "claude-sonnet-5-5"
	issue2181F3Backup = "claude-opus-5-5"
	// Oracle: #2181 B1, provider envelope quoted in the issue comment.
	issue2181F3SignatureError = `{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid signature in thinking block. The block is bound to a different conversation. Set thinking.block_binding.prefix_mismatch_behavior to drop_block."}}`
	issue2181F3EffortError    = `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.effort: xhigh is not supported with this model."}}`
)

type issue2181F3WireRequest struct {
	Body   map[string]any
	Header http.Header
}

type issue2181F3Peer struct {
	mu       sync.Mutex
	requests []issue2181F3WireRequest
}

// reply runs at the HTTP edge, never in the agent/provider internals.
func issue2181F3Endpoint(t *testing.T, reply func(http.ResponseWriter, *http.Request, map[string]any, int)) (*issue2181F3Peer, string) {
	t.Helper()
	peer := &issue2181F3Peer{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("HTTP fixture could not decode real provider request: %v", err)
			http.Error(w, "malformed fixture request", http.StatusBadRequest)
			return
		}
		peer.mu.Lock()
		index := len(peer.requests)
		peer.requests = append(peer.requests, issue2181F3WireRequest{Body: body, Header: r.Header.Clone()})
		peer.mu.Unlock()
		reply(w, r, body, index)
	}))
	t.Cleanup(server.Close)
	return peer, server.URL
}

func (p *issue2181F3Peer) snapshot() []issue2181F3WireRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]issue2181F3WireRequest(nil), p.requests...)
}

func issue2181F3Reject(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = fmt.Fprint(w, body)
}

func issue2181F3Answer(w http.ResponseWriter, body map[string]any) {
	model, _ := body["model"].(string)
	if body["stream"] == true {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_f3\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":%q,\"stop_reason\":null,\"usage\":{\"input_tokens\":9,\"output_tokens\":0}}}\n\n", model)
		_, _ = fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"F3 answer\"}}\n\nevent: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":3}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"id":"msg_f3","type":"message","role":"assistant","model":%q,"content":[{"type":"text","text":"F3 answer"}],"stop_reason":"end_turn","usage":{"input_tokens":9,"output_tokens":3}}`, model)
}

func issue2181F3Effort(body map[string]any) string {
	output, _ := body["output_config"].(map[string]any)
	effort, _ := output["effort"].(string)
	return effort
}

func newIssue2181F3Turn(t *testing.T, primaryURL, backupURL, effort string, timeoutSeconds int) *routing1340ReviewFixture {
	t.Helper()
	cfg := &config.Config{}
	cfg.Providers = []*config.ModelConfig{{Provider: "anthropic", Model: issue2181F3Model, APIBase: primaryURL, RequestTimeout: timeoutSeconds}}
	candidates := []providers.FallbackCandidate{{Provider: "anthropic", Model: issue2181F3Model}}
	if backupURL != "" {
		cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "anthropic", Model: issue2181F3Backup, APIBase: backupURL, RequestTimeout: timeoutSeconds})
		candidates = append(candidates, providers.FallbackCandidate{Provider: "anthropic", Model: issue2181F3Backup})
	}
	a := &AgentInstance{ID: "issue2181-f3-agent", Model: issue2181F3Model, Candidates: candidates}
	a.storeProviderPoolBuild(buildProviderPool(cfg, candidates, a.ID))
	dir, err := os.MkdirTemp("", "issue2181-f3-store-")
	if err != nil {
		t.Fatal(err)
	}
	store, err := session.NewUnifiedStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close retained transcript store: %v", closeErr)
		}
	})
	meta, err := store.NewSession(session.SessionTypeChat, "web", a.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := &routing1340ReviewFixture{store: store, sessionID: meta.ID}
	f.al = &AgentLoop{cfg: cfg, eventBus: NewEventBus(), fallback: providers.NewFallbackChain(providers.NewCooldownTracker())}
	f.al.eventBus.SetSyncTap(func(e Event) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.events = append(f.events, e)
	})
	ts := newTurnState(a, processOptions{NoHistory: true}, turnEventScope{})
	ts.al = f.al
	ts.transcriptStore, ts.transcriptSessionID = store, meta.ID
	ts.userMessage, ts.channel = "F3 request", "webchat"
	f.rt = &agentLoopRunTurn{al: f.al, ts: ts, turnCtx: context.Background(), llmOpts: map[string]any{"max_tokens": 256, "reasoning_effort": effort}}
	f.rf = &agentLoopRunTurnFallbacks{rt: f.rt, callMessages: []providers.Message{{Role: "user", Content: "F3 request"}}}
	f.ri = &agentLoopRunTurnIteration{rf: f.rf, cfg: cfg, messages: f.rf.callMessages}
	f.rq = &agentLoopRunTurnRequest{ri: f.ri}
	f.rr = &agentLoopRunTurnResponse{rq: f.rq}
	f.rc = &agentLoopRunTurnConductor{rx: &agentLoopRunTurnTools{rr: f.rr}}
	f.rp = &agentLoopRunTurnPrepare{rc: f.rc}
	f.selectProvider(t)
	t.Logf("retained transcript store: %s", dir)
	return f
}

// OAuth's real Chat entry point consumes an Anthropic stream even with no
// channel streamer. Use that production constructor, not a fake bus.Streamer
// or a fake LLMProvider, so the sole scripted boundary remains HTTP.
func issue2181F3StreamAuth(f *routing1340ReviewFixture, primaryURL, backupURL string) {
	token := func() (string, error) { return "inert-f3-test-token", nil }
	primary := anthropicprovider.NewProviderWithTokenSourceAndBaseURL("inert-f3-test-token", token, primaryURL).WithProviderID("anthropic")
	backup := anthropicprovider.NewProviderWithTokenSourceAndBaseURL("inert-f3-test-token", token, backupURL).WithProviderID("anthropic")
	pool := buildProviderPool(f.al.cfg, f.rt.activeCandidates, f.rt.ts.agent.ID)
	pool.pool = map[string]providers.LLMProvider{"anthropic": primary}
	pool.routes = map[providers.FallbackCandidate]providers.LLMProvider{
		{Provider: "anthropic", Model: issue2181F3Model}:  primary,
		{Provider: "anthropic", Model: issue2181F3Backup}: backup,
	}
	f.rt.ts.agent.storeProviderPoolBuild(pool)
	f.rt.activeProvider = primary
}

func issue2181F3Notice(t *testing.T, f *routing1340ReviewFixture) (ErrorPayload, session.TranscriptEntry) {
	t.Helper()
	if flow := f.rr.handleProviderResponse(); flow != agentLoopRunTurnResponseReturn {
		t.Fatalf("failed provider response flow=%v, want return", flow)
	}
	// Typed exits queue their saved error until runTurn's deferred flush.
	// Exercise that real stage before asserting live/saved equality.
	f.rt.ts.flushExitNotice()
	payload := f.errorPayload(t)
	entry := f.errorEntry(t)
	if payload.Message != entry.Content {
		t.Errorf("live error %q differs from persisted chat error %q", payload.Message, entry.Content)
	}
	t.Logf("actual live+persisted chat error: %s", payload.Message)
	return payload, entry
}

func issue2181F3RequireThinkingReason(t *testing.T, message string) {
	t.Helper()
	// Issue #2181 B1 proposed fix 3 gives this complete reason phrase.
	// The generic Verbose-chat hint must not satisfy the origin explanation.
	const reason = "reasoning notes from another chat were rejected"
	if !strings.Contains(strings.ToLower(message), reason) {
		t.Errorf("Q1/B1: chat reason must contain the complete issue phrase %q; got %q", reason, message)
	}
}
